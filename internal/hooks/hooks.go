package hooks

import (
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/contract"
	"io"
	"os"
	"path/filepath"
	"strings"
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
	VSCodeMCP   bool        `json:"vscode_mcp,omitempty"`
	GeminiMCP   bool        `json:"gemini_mcp,omitempty"`
}

type hookTargetFlags struct {
	repoDir string
	useGit  bool
	claude  bool
	cursor  bool
	vscode  bool
	gemini  bool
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
	tf, code := parseHookFlags("install", args, stdout, stderr)
	if code != -1 {
		return code
	}

	if tf.useGit {
		hooksDir, err := resolveConfinedHooksDir(tf.repoDir, true)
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

	if tf.claude {
		if err := InstallClaude(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook install --claude: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: installed Claude Code hooks (.claude/settings.json) and MCP config (.mcp.json)")
	}
	if tf.cursor {
		if err := InstallCursor(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook install --cursor: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: installed Cursor MCP config (.cursor/mcp.json)")
	}
	if tf.vscode {
		if err := InstallVSCode(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook install --vscode: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: installed VS Code / Copilot MCP config (.vscode/mcp.json)")
	}
	if tf.gemini {
		if err := InstallGemini(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook install --gemini: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: installed Gemini MCP config (.gemini/settings.json)")
	}
	return 0
}

func runUninstall(args []string, stdout, stderr io.Writer) int {
	tf, code := parseHookFlags("uninstall", args, stdout, stderr)
	if code != -1 {
		return code
	}

	if tf.useGit {
		hooksDir, err := resolveConfinedHooksDir(tf.repoDir, false)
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

	if tf.claude {
		if err := UninstallClaude(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall --claude: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: removed managed Claude Code hooks and .mcp.json entry")
	}
	if tf.cursor {
		if err := UninstallCursor(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall --cursor: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: removed .cursor/mcp.json slophound entry")
	}
	if tf.vscode {
		if err := UninstallVSCode(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall --vscode: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: removed .vscode/mcp.json slophound entry")
	}
	if tf.gemini {
		if err := UninstallGemini(tf.repoDir); err != nil {
			fmt.Fprintf(stderr, "slophound hook uninstall --gemini: %v\n", err)
			return 2
		}
		fmt.Fprintln(stdout, "slophound hook: removed .gemini/settings.json slophound entry")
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
		if rep.VSCodeMCP {
			fmt.Fprintln(stdout, "vscode-mcp: configured (.vscode/mcp.json)")
		}
		if rep.GeminiMCP {
			fmt.Fprintln(stdout, "gemini-mcp: configured (.gemini/settings.json)")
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
	ideSt, ideErr := InspectAllIDEHooks(repoDir)
	if ideErr != nil {
		return StatusReport{}, ideErr
	}
	rep.ClaudeHooks = ideSt.ClaudeHooks
	rep.MCPJSON = ideSt.MCPJSON
	rep.CursorMCP = ideSt.CursorMCP
	rep.VSCodeMCP = ideSt.VSCodeMCP
	rep.GeminiMCP = ideSt.GeminiMCP
	return rep, nil
}

func parseHookFlags(sub string, args []string, stdout, stderr io.Writer) (hookTargetFlags, int) {
	tf := hookTargetFlags{repoDir: "."}
	var sawGit bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printUsage(stdout)
			return hookTargetFlags{}, 0
		case arg == "--claude":
			tf.claude = true
		case arg == "--cursor":
			tf.cursor = true
		case arg == "--vscode" || arg == "--copilot":
			tf.vscode = true
		case arg == "--gemini":
			tf.gemini = true
		case arg == "--all":
			sawGit = true
			tf.claude = true
			tf.cursor = true
			tf.vscode = true
			tf.gemini = true
		case arg == "--git":
			sawGit = true
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "slophound hook %s: --repo-dir requires a value\n", sub)
				return hookTargetFlags{}, 2
			}
			tf.repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			tf.repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		default:
			fmt.Fprintf(stderr, "slophound hook %s: unknown option: %s\n", sub, arg)
			return hookTargetFlags{}, 2
		}
	}
	tf.useGit = sawGit || (!tf.claude && !tf.cursor && !tf.vscode && !tf.gemini)
	return tf, -1
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound hook <install|uninstall|status> [options]

Subcommands:
  install [--repo-dir <dir>] [--git] [--claude] [--cursor] [--vscode|--copilot] [--gemini] [--all]
                                 Install git hooks (default) and/or IDE hooks + MCP configs
  uninstall [--repo-dir <dir>] [--git] [--claude] [--cursor] [--vscode|--copilot] [--gemini] [--all]
                                 Remove managed Slophound hooks cleanly
  status [--repo-dir <dir>] [--format text|json]
                                 Report installation status for managed hooks
`)
}
