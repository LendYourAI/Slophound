package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
)

const (
	markerBegin = "# >>> slophound-hook >>>"
	markerEnd   = "# <<< slophound-hook <<<"
)

// HookState describes the installation status of a single git hook.
type HookState struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	Installed bool   `json:"installed"`
}

// StatusReport summarizes Slophound git and IDE hook status for a repository.
type StatusReport struct {
	RepoDir     string      `json:"repo_dir"`
	AllActive   bool        `json:"all_active"`
	Hooks       []HookState `json:"hooks"`
	ClaudeHooks bool        `json:"claude_hooks,omitempty"`
	MCPJSON     bool        `json:"mcp_json,omitempty"`
	CursorMCP   bool        `json:"cursor_mcp,omitempty"`
}

var managedHooks = []struct {
	name string
	cmd  string
}{
	{name: "pre-commit", cmd: "check --staged"},
	{name: "pre-push", cmd: "check"},
}

// RunCLI dispatches `slophound hook <install|uninstall|status>` and returns exit code 0, 1, or 2.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "install":
		return runInstall(args[1:], stdout, stderr)
	case "uninstall":
		return runUninstall(args[1:], stdout, stderr)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "slophound hook: unknown subcommand: %s\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runInstall(args []string, stdout, stderr io.Writer) int {
	repoDir, claude, cursor, useGit, code := parseHookFlags("install", args, stdout, stderr)
	if code != -1 {
		return code
	}

	if useGit {
		hooksDir, err := resolveConfinedHooksDir(repoDir, true)
		if err != nil {
			fmt.Fprintf(stderr, "slophound hook install: %v\n", err)
			return 2
		}

		for _, h := range managedHooks {
			hookPath := filepath.Join(hooksDir, h.name)
			if err := assertNotSymlinkFile(hookPath); err != nil {
				fmt.Fprintf(stderr, "slophound hook install: %v\n", err)
				return 2
			}

			existing := ""
			if data, err := os.ReadFile(hookPath); err == nil {
				existing = string(data)
			} else if !os.IsNotExist(err) {
				fmt.Fprintf(stderr, "slophound hook install: read %s: %v\n", hookPath, err)
				return 2
			}

			block := buildHookBlock(h.cmd)
			updated := upsertHookBlock(existing, block)
			if err := contract.WriteFileAtomic(hookPath, []byte(updated), 0o755); err != nil {
				fmt.Fprintf(stderr, "slophound hook install: write %s: %v\n", hookPath, err)
				return 2
			}
			fmt.Fprintf(stdout, "slophound hook: installed %s (%s)\n", h.name, hookPath)
		}
	}

	if claude {
		if err := InstallClaude(repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook install --claude: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: installed Claude Code hooks (.claude/settings.json) and MCP config (.mcp.json)")
	}
	if cursor {
		if err := InstallCursor(repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook install --cursor: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: installed Cursor MCP config (.cursor/mcp.json)")
	}
	return 0
}

func runUninstall(args []string, stdout, stderr io.Writer) int {
	repoDir, claude, cursor, useGit, code := parseHookFlags("uninstall", args, stdout, stderr)
	if code != -1 {
		return code
	}

	if useGit {
		hooksDir, err := resolveConfinedHooksDir(repoDir, false)
		if err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall: %v\n", err)
			return 2
		}
		if hooksDir == "" {
			fmt.Fprintln(stdout, "slophound hook: no .git/hooks directory present")
		} else {
			for _, h := range managedHooks {
				hookPath := filepath.Join(hooksDir, h.name)
				if err := assertNotSymlinkFile(hookPath); err != nil {
					fmt.Fprintf(stderr, "slophound hook uninstall: %v\n", err)
					return 2
				}
				data, err := os.ReadFile(hookPath)
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					fmt.Fprintf(stderr, "slophound hook uninstall: read %s: %v\n", hookPath, err)
					return 2
				}

				cleaned, changed := removeHookBlock(string(data))
				if !changed {
					continue
				}
				if isEffectivelyEmptyHook(cleaned) {
					if err := os.Remove(hookPath); err != nil {
						fmt.Fprintf(stderr, "slophound hook uninstall: remove %s: %v\n", hookPath, err)
						return 2
					}
					fmt.Fprintf(stdout, "slophound hook: removed %s\n", h.name)
				} else {
					if err := contract.WriteFileAtomic(hookPath, []byte(cleaned), 0o755); err != nil {
						fmt.Fprintf(stderr, "slophound hook uninstall: write %s: %v\n", hookPath, err)
						return 2
					}
					fmt.Fprintf(stdout, "slophound hook: removed managed block from %s (preserved user hook)\n", h.name)
				}
			}
		}
	}

	if claude {
		if err := UninstallClaude(repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall --claude: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: removed managed Claude Code hooks and .mcp.json entry")
	}
	if cursor {
		if err := UninstallCursor(repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall --cursor: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: removed .cursor/mcp.json slophound entry")
	}
	return 0
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	repoDir := "."
	format := "text"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printUsage(stdout)
			return 0
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound hook status: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound hook status: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		default:
			fmt.Fprintf(stderr, "slophound hook status: unknown option: %s\n", arg)
			return 2
		}
	}

	if format != "text" && format != "json" {
		fmt.Fprintf(stderr, "slophound hook status: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	rep, err := InspectStatus(repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "slophound hook status: %v\n", err)
		return 2
	}

	if format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(stderr, "slophound hook status: %v\n", err)
			return 2
		}
	} else {
		for _, h := range rep.Hooks {
			state := "missing"
			if h.Installed {
				state = "installed"
			} else if h.Exists {
				state = "present (unmanaged)"
			}
			fmt.Fprintf(stdout, "%s: %s (%s)\n", h.Name, state, h.Path)
		}
		if rep.ClaudeHooks {
			fmt.Fprintln(stdout, "claude-hooks: installed (.claude/settings.json)")
		}
		if rep.MCPJSON {
			fmt.Fprintln(stdout, "mcp-json: configured (.mcp.json)")
		}
		if rep.CursorMCP {
			fmt.Fprintln(stdout, "cursor-mcp: configured (.cursor/mcp.json)")
		}
	}

	if !rep.AllActive {
		return 1
	}
	return 0
}

// InspectStatus checks whether managed Slophound blocks are installed in pre-commit and pre-push hooks.
func InspectStatus(repoDir string) (StatusReport, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	hooksDir, err := resolveConfinedHooksDir(repoDir, false)
	if err != nil {
		return StatusReport{}, err
	}

	rep := StatusReport{
		RepoDir:   repoDir,
		AllActive: true,
		Hooks:     make([]HookState, 0, len(managedHooks)),
	}
	for _, h := range managedHooks {
		var hookPath string
		if hooksDir != "" {
			hookPath = filepath.Join(hooksDir, h.name)
		} else {
			hookPath = filepath.Join(repoDir, ".git", "hooks", h.name)
		}

		st := HookState{
			Name: h.name,
			Path: hookPath,
		}
		if hooksDir != "" {
			if err := assertNotSymlinkFile(hookPath); err != nil {
				return StatusReport{}, err
			}
			if data, err := os.ReadFile(hookPath); err == nil {
				st.Exists = true
				st.Installed = hasManagedBlock(string(data))
			} else if !os.IsNotExist(err) {
				return StatusReport{}, err
			}
		}
		if !st.Installed {
			rep.AllActive = false
		}
		rep.Hooks = append(rep.Hooks, st)
	}
	claudeOK, mcpOK, cursorOK, ideErr := InspectIDEHooks(repoDir)
	if ideErr != nil {
		return StatusReport{}, ideErr
	}
	rep.ClaudeHooks = claudeOK
	rep.MCPJSON = mcpOK
	rep.CursorMCP = cursorOK
	return rep, nil
}

func parseHookFlags(sub string, args []string, stdout, stderr io.Writer) (repoDir string, claude, cursor, useGit bool, code int) {
	repoDir = "."
	var sawGit bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printUsage(stdout)
			return "", false, false, false, 0
		case arg == "--claude":
			claude = true
		case arg == "--cursor":
			cursor = true
		case arg == "--git":
			sawGit = true
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "slophound hook %s: --repo-dir requires a value\n", sub)
				return "", false, false, false, 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		default:
			fmt.Fprintf(stderr, "slophound hook %s: unknown option: %s\n", sub, arg)
			return "", false, false, false, 2
		}
	}
	useGit = sawGit || (!claude && !cursor)
	return repoDir, claude, cursor, useGit, -1
}

func resolveConfinedRepoRoot(repoDir string) (string, error) {
	info, err := os.Lstat(repoDir)
	if err != nil {
		return "", fmt.Errorf("stat repo dir %s: %w", repoDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink repo directory: %s", repoDir)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", repoDir)
	}
	rootReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve repo dir %s: %w", repoDir, err)
	}
	return rootReal, nil
}

func resolveConfinedHooksDir(repoDir string, create bool) (string, error) {
	rootReal, err := resolveConfinedRepoRoot(repoDir)
	if err != nil {
		return "", err
	}

	gitPath := filepath.Join(repoDir, ".git")
	gitInfo, err := os.Lstat(gitPath)
	if err != nil {
		return "", fmt.Errorf("not a git repository (missing .git in %s)", repoDir)
	}
	if gitInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink .git directory: %s", gitPath)
	}
	if !gitInfo.IsDir() {
		return "", fmt.Errorf(".git in %s is not a directory", repoDir)
	}
	if err := ensureInsideRoot(rootReal, gitPath); err != nil {
		return "", err
	}

	hooksDir := filepath.Join(gitPath, "hooks")
	hooksInfo, err := os.Lstat(hooksDir)
	if err != nil {
		if os.IsNotExist(err) {
			if !create {
				return "", nil
			}
			if mkErr := os.MkdirAll(hooksDir, 0o755); mkErr != nil {
				return "", fmt.Errorf("create %s: %w", hooksDir, mkErr)
			}
			return hooksDir, nil
		}
		return "", fmt.Errorf("stat %s: %w", hooksDir, err)
	}
	if hooksInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink hooks directory: %s", hooksDir)
	}
	if !hooksInfo.IsDir() {
		return "", fmt.Errorf("%s is not a directory", hooksDir)
	}
	if err := ensureInsideRoot(rootReal, hooksDir); err != nil {
		return "", err
	}
	return hooksDir, nil
}

func ensureInsideRoot(rootReal, targetPath string) error {
	targetReal, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", targetPath, err)
	}
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return fmt.Errorf("confine %s: %w", targetPath, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("path resolves outside repository root: %s", targetPath)
	}
	return nil
}

func assertNotSymlinkFile(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink hook file: %s", path)
	}
	if info.IsDir() {
		return fmt.Errorf("hook path is a directory: %s", path)
	}
	return nil
}

func buildHookBlock(subCmd string) string {
	return fmt.Sprintf(`%s
if command -v slophound >/dev/null 2>&1; then
  slophound %s || exit $?
elif [ -x "./bin/slophound" ]; then
  ./bin/slophound %s || exit $?
else
  printf 'slophound: binary not found on PATH; run slophound %s manually\n' >&2
  exit 1
fi
%s`, markerBegin, subCmd, subCmd, subCmd, markerEnd)
}

func upsertHookBlock(existing, block string) string {
	norm := strings.ReplaceAll(existing, "\r\n", "\n")
	if strings.TrimSpace(norm) == "" {
		return "#!/bin/sh\n\n" + block + "\n"
	}
	if beginIdx, endIdx, ok := findMarkerSpan(norm); ok {
		before := strings.TrimRight(norm[:beginIdx], "\n")
		after := strings.TrimLeft(norm[endIdx:], "\n")
		var parts []string
		if before != "" {
			parts = append(parts, before)
		}
		parts = append(parts, block)
		if after != "" {
			parts = append(parts, strings.TrimRight(after, "\n"))
		}
		return strings.Join(parts, "\n\n") + "\n"
	}
	trimmed := strings.TrimRight(norm, "\n")
	return trimmed + "\n\n" + block + "\n"
}

func removeHookBlock(existing string) (string, bool) {
	norm := strings.ReplaceAll(existing, "\r\n", "\n")
	beginIdx, endIdx, ok := findMarkerSpan(norm)
	if !ok {
		return existing, false
	}
	before := strings.TrimRight(norm[:beginIdx], "\n")
	after := strings.TrimLeft(norm[endIdx:], "\n")
	switch {
	case before == "" && after == "":
		return "", true
	case before == "":
		return strings.TrimRight(after, "\n") + "\n", true
	case after == "":
		return before + "\n", true
	default:
		return before + "\n\n" + strings.TrimRight(after, "\n") + "\n", true
	}
}

func findMarkerSpan(content string) (int, int, bool) {
	beginIdx := strings.Index(content, markerBegin)
	if beginIdx < 0 {
		return 0, 0, false
	}
	rest := content[beginIdx+len(markerBegin):]
	endRel := strings.Index(rest, markerEnd)
	if endRel < 0 {
		return 0, 0, false
	}
	endIdx := beginIdx + len(markerBegin) + endRel + len(markerEnd)
	return beginIdx, endIdx, true
}

func hasManagedBlock(content string) bool {
	_, _, ok := findMarkerSpan(strings.ReplaceAll(content, "\r\n", "\n"))
	return ok
}

func isEffectivelyEmptyHook(content string) bool {
	for _, ln := range strings.Split(content, "\n") {
		tr := strings.TrimSpace(ln)
		if tr == "" || tr == "#!/bin/sh" || tr == "#!/usr/bin/env sh" {
			continue
		}
		return false
	}
	return true
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound hook <install|uninstall|status> [options]

Subcommands:
  install [--repo-dir <dir>] [--claude] [--cursor] [--git]
                                 Install git hooks (default) and/or Claude Code / Cursor MCP hooks
  uninstall [--repo-dir <dir>] [--claude] [--cursor] [--git]
                                 Remove managed Slophound hooks cleanly
  status [--repo-dir <dir>] [--format text|json]
                                 Report installation status for managed hooks
`)
}
