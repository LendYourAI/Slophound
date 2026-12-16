package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/hooks"
)

// DoctorCheck represents one diagnostic check performed by `slophound doctor`.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

// DoctorReport is the structured diagnostic output of `slophound doctor`.
type DoctorReport struct {
	OK         bool          `json:"ok"`
	RepoDir    string        `json:"repo_dir"`
	DurationMS int64         `json:"duration_ms"`
	Checks     []DoctorCheck `json:"checks"`
	Next       string        `json:"next,omitempty"`
}

func (a *App) runDoctor(args []string) int {
	repoDir := "."
	format := "text"

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			a.printDoctorUsage(a.Stdout)
			return 0
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound doctor: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound doctor: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		default:
			fmt.Fprintf(a.Stderr, "slophound doctor: unknown option: %s\n", arg)
			return 2
		}
	}

	if format != "text" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound doctor: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	start := time.Now()
	runner := a.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}

	var checks []DoctorCheck
	hasFailure := false

	// 1. git check.
	if gitOut, _, gitErr := runner.Run(repoDir, nil, "git", "--version"); gitErr != nil {
		hasFailure = true
		checks = append(checks, DoctorCheck{
			Name:   "git",
			Status: "fail",
			Detail: "git executable not available",
			Hint:   "Install git and ensure it is on PATH",
		})
	} else {
		checks = append(checks, DoctorCheck{
			Name:   "git",
			Status: "ok",
			Detail: strings.TrimSpace(string(gitOut)),
		})
	}

	// 2. gh CLI & auth check.
	if ghOut, ghErrOut, ghErr := runner.Run(repoDir, nil, "gh", "auth", "status"); ghErr != nil {
		detail := strings.TrimSpace(string(ghErrOut))
		if detail == "" {
			detail = strings.TrimSpace(string(ghOut))
		}
		if detail == "" {
			detail = ghErr.Error()
		}
		// Keep single-line summary for crisp terminal table.
		detail = strings.Split(detail, "\n")[0]
		checks = append(checks, DoctorCheck{
			Name:   "gh_auth",
			Status: "warn",
			Detail: detail,
			Hint:   "Run `gh auth login` to enable task-board and review-pack commands",
		})
	} else {
		checks = append(checks, DoctorCheck{
			Name:   "gh_auth",
			Status: "ok",
			Detail: "authenticated",
		})
	}

	// 3. .slophound.json config check.
	cfgPath := filepath.Join(repoDir, ".slophound.json")
	cfg, cfgErr := config.Load(repoDir)
	if cfgErr != nil {
		hasFailure = true
		checks = append(checks, DoctorCheck{
			Name:   "config",
			Status: "fail",
			Detail: cfgErr.Error(),
			Hint:   "Fix .slophound.json or re-generate with `slophound init --force`",
		})
	} else if _, statErr := os.Stat(cfgPath); os.IsNotExist(statErr) {
		checks = append(checks, DoctorCheck{
			Name:   "config",
			Status: "warn",
			Detail: ".slophound.json missing (using built-in defaults)",
			Hint:   "Run `slophound init` to generate .slophound.json",
		})
	} else {
		checks = append(checks, DoctorCheck{
			Name:   "config",
			Status: "ok",
			Detail: fmt.Sprintf("valid (.slophound.json: max_files=%d, max_changed_lines=%d)", cfg.MaxFiles, cfg.MaxChangedLines),
		})
	}
	if cfgErr == nil {
		if mvCheck, ok, mvFail := evaluateDoctorMinVersion(Version, cfg); ok {
			if mvFail {
				hasFailure = true
			}
			checks = append(checks, mvCheck)
		}
	}
	if driftCheck, ok := evaluateDoctorManifestDrift(repoDir, Version); ok {
		checks = append(checks, driftCheck)
	}

	// 4. Detected & configured stack packs.
	detected := config.DetectStacks(repoDir)
	detStr := "none"
	if len(detected) > 0 {
		detStr = strings.Join(detected, ",")
	}
	cfgStr := "auto"
	if cfgErr == nil && cfg.Packs != nil {
		if len(cfg.Packs) == 0 {
			cfgStr = "none"
		} else {
			cfgStr = strings.Join(cfg.Packs, ",")
		}
	}
	checks = append(checks, DoctorCheck{
		Name:   "packs",
		Status: "ok",
		Detail: fmt.Sprintf("detected=[%s] configured=[%s]", detStr, cfgStr),
	})

	// 5. Git hooks check.
	hookRep, hookErr := hooks.InspectStatus(repoDir)
	if hookErr != nil {
		checks = append(checks, DoctorCheck{
			Name:   "git_hooks",
			Status: "warn",
			Detail: hookErr.Error(),
			Hint:   "Run `slophound hook install` inside a git repository",
		})
	} else if hookRep.AllActive {
		checks = append(checks, DoctorCheck{
			Name:   "git_hooks",
			Status: "ok",
			Detail: "pre-commit and pre-push managed blocks installed",
		})
	} else {
		var missing []string
		for _, h := range hookRep.Hooks {
			if !h.Installed {
				missing = append(missing, h.Name)
			}
		}
		checks = append(checks, DoctorCheck{
			Name:   "git_hooks",
			Status: "warn",
			Detail: "missing managed hook(s): " + strings.Join(missing, ", "),
			Hint:   "Run `slophound hook install`",
		})
	}

	// 6. IDE rule files check.
	ideCandidates := []string{
		"AGENTS.md",
		"CLAUDE.md",
		".claude/settings.slophound.json",
		".cursor/rules/slophound.mdc",
		".windsurf/rules/slophound.md",
		".github/copilot-instructions.md",
		"GEMINI.md",
		".clinerules/slophound.md",
		".roo/rules/slophound.md",
		".kilocode/rules/slophound.md",
		".continue/rules/slophound.md",
		".junie/guidelines.md",
		".aider.conf.yml",
	}
	var presentIDE []string
	for _, rel := range ideCandidates {
		if info, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			presentIDE = append(presentIDE, rel)
		}
	}
	if len(presentIDE) > 0 {
		checks = append(checks, DoctorCheck{
			Name:   "ide_rules",
			Status: "ok",
			Detail: strings.Join(presentIDE, ", "),
		})
	} else {
		checks = append(checks, DoctorCheck{
			Name:   "ide_rules",
			Status: "warn",
			Detail: "no IDE rule files detected",
			Hint:   "Run `slophound init` to install AGENTS.md and IDE adapters",
		})
	}

	// 7 & 8. Claude Code hooks & MCP config readiness checks.
	ideSt, ideErr := hooks.InspectAllIDEHooks(repoDir)
	if ideErr != nil {
		checks = append(checks,
			DoctorCheck{Name: "claude_hooks", Status: "warn", Detail: ideErr.Error(), Hint: "Ensure .claude and .mcp.json are not symlinks"},
			DoctorCheck{Name: "mcp_config", Status: "warn", Detail: ideErr.Error(), Hint: "Ensure IDE MCP directories and files are not symlinks"},
		)
	} else {
		if ideSt.ClaudeHooks {
			checks = append(checks, DoctorCheck{
				Name:   "claude_hooks",
				Status: "ok",
				Detail: "Claude PostToolUse and Stop hooks configured in .claude/settings.json",
			})
			if driftCheck, ok := evaluateDoctorClaudeHookDrift(repoDir); ok {
				checks = append(checks, driftCheck)
			}
		} else {
			checks = append(checks, DoctorCheck{
				Name:   "claude_hooks",
				Status: "warn",
				Detail: "no managed Claude Code PostToolUse/Stop hooks in .claude/settings.json",
				Hint:   "Run `slophound hook install --claude`",
			})
		}
		var mcpFiles []string
		if ideSt.MCPJSON {
			mcpFiles = append(mcpFiles, ".mcp.json")
		}
		if ideSt.CursorMCP {
			mcpFiles = append(mcpFiles, ".cursor/mcp.json")
		}
		if ideSt.VSCodeMCP {
			mcpFiles = append(mcpFiles, ".vscode/mcp.json")
		}
		if ideSt.GeminiMCP {
			mcpFiles = append(mcpFiles, ".gemini/settings.json")
		}
		if len(mcpFiles) > 0 {
			checks = append(checks, DoctorCheck{
				Name:   "mcp_config",
				Status: "ok",
				Detail: "slophound mcp configured in " + strings.Join(mcpFiles, ", "),
			})
		} else {
			checks = append(checks, DoctorCheck{
				Name:   "mcp_config",
				Status: "warn",
				Detail: "no slophound MCP server config in .mcp.json, .cursor/mcp.json, .vscode/mcp.json, or .gemini/settings.json",
				Hint:   "Run `slophound hook install --all` (or --claude / --cursor / --vscode / --gemini)",
			})
		}
	}

	rep := DoctorReport{
		OK:         !hasFailure,
		RepoDir:    repoDir,
		DurationMS: time.Since(start).Milliseconds(),
		Checks:     checks,
		Next:       ComputeNextHint(repoDir, runner, nil),
	}

	if format == "json" {
		enc := json.NewEncoder(a.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(a.Stderr, "slophound doctor: %v\n", err)
			return 2
		}
	} else {
		for _, c := range rep.Checks {
			label := strings.ToUpper(c.Status)
			fmt.Fprintf(a.Stdout, "[%-4s] %-10s %s\n", label, c.Name, c.Detail)
			if c.Hint != "" && c.Status != "ok" {
				fmt.Fprintf(a.Stdout, "       hint: %s\n", c.Hint)
			}
		}
		summary := "HEALTHY"
		if !rep.OK {
			summary = "UNHEALTHY"
		}
		fmt.Fprintf(a.Stdout, "slophound doctor: %s (%dms)\n", summary, rep.DurationMS)
		if strings.TrimSpace(rep.Next) != "" {
			fmt.Fprintf(a.Stdout, "Next: %s\n", rep.Next)
		}
	}

	if hasFailure {
		return 1
	}
	return 0
}

func (a *App) printDoctorUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound doctor [--repo-dir <dir>] [--format text|json]

Options:
  --repo-dir <dir>       Target repository directory (default '.')
  --format <text|json>   Output format (default 'text')
  -h, --help             Show doctor usage
`)
}

func evaluateDoctorClaudeHookDrift(repoDir string) (DoctorCheck, bool) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	absRoot, err := filepath.Abs(repoDir)
	if err != nil {
		return DoctorCheck{}, false
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return DoctorCheck{}, false
	}
	claudeDir := filepath.Join(repoDir, ".claude")
	cInfo, err := os.Lstat(claudeDir)
	if err != nil || cInfo.Mode()&os.ModeSymlink != 0 || !cInfo.IsDir() {
		return DoctorCheck{}, false
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	sInfo, err := os.Lstat(settingsPath)
	if err != nil || sInfo.Mode()&os.ModeSymlink != 0 || !sInfo.Mode().IsRegular() {
		return DoctorCheck{}, false
	}
	realSettings, err := filepath.EvalSymlinks(settingsPath)
	if err != nil {
		return DoctorCheck{}, false
	}
	rel, err := filepath.Rel(realRoot, realSettings)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return DoctorCheck{}, false
	}

	raw, err := os.ReadFile(realSettings)
	if err != nil {
		return DoctorCheck{}, false
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return DoctorCheck{}, false
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return DoctorCheck{}, false
	}
	postEntries, ok := hooksMap["PostToolUse"].([]any)
	if !ok {
		return DoctorCheck{}, false
	}
	for _, entry := range postEntries {
		entryMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		innerHooks, ok := entryMap["hooks"].([]any)
		if !ok {
			continue
		}
		for _, h := range innerHooks {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			cmd, _ := hm["command"].(string)
			if isOutdatedClaudePostToolCmd(cmd) {
				return DoctorCheck{
					Name:   "claude_hook_drift",
					Status: "warn",
					Detail: ".claude/settings.json PostToolUse runs \"slophound check --dirty\" without --fast",
					Hint:   "Update PostToolUse to \"slophound check --dirty --fast\" or run `slophound hook install --claude`",
				}, true
			}
		}
	}
	return DoctorCheck{}, false
}

func isOutdatedClaudePostToolCmd(cmd string) bool {
	fields := strings.Fields(cmd)
	if len(fields) < 3 || fields[0] != "slophound" || fields[1] != "check" {
		return false
	}
	hasDirty := false
	hasFast := false
	for _, f := range fields[2:] {
		if f == "--dirty" || f == "--worktree" {
			hasDirty = true
		} else if f == "--fast" {
			hasFast = true
		}
	}
	return hasDirty && !hasFast
}
