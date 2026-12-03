package hooks

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
)

// IDEHookStatus summarizes all Slophound IDE hook and MCP server configurations.
type IDEHookStatus struct {
	ClaudeHooks bool `json:"claude_hooks"`
	MCPJSON     bool `json:"mcp_json"`
	CursorMCP   bool `json:"cursor_mcp"`
	VSCodeMCP   bool `json:"vscode_mcp"`
	GeminiMCP   bool `json:"gemini_mcp"`
}

// InstallVSCode merges `servers.slophound` into .vscode/mcp.json without disturbing existing servers.
func InstallVSCode(repoDir string) error {
	return installMCPFile(repoDir, ".vscode", "mcp.json", "servers", true)
}

// UninstallVSCode removes `servers.slophound` from .vscode/mcp.json cleanly.
func UninstallVSCode(repoDir string) error {
	return uninstallMCPFile(repoDir, ".vscode", "mcp.json", "servers")
}

// InstallGemini merges `mcpServers.slophound` into .gemini/settings.json without disturbing existing keys.
func InstallGemini(repoDir string) error {
	return installMCPFile(repoDir, ".gemini", "settings.json", "mcpServers", false)
}

// UninstallGemini removes `mcpServers.slophound` from .gemini/settings.json cleanly.
func UninstallGemini(repoDir string) error {
	return uninstallMCPFile(repoDir, ".gemini", "settings.json", "mcpServers")
}

func installMCPFile(repoDir, subDir, fileName, serversKey string, includeType bool) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	existing, err := resolveConfinedTargetFile(repoDir, subDir, fileName, false)
	if err != nil {
		return err
	}
	var root map[string]any
	if existing != "" {
		root, err = prepareMCPServerMergeKey(existing, serversKey, includeType)
	} else {
		root, err = mergeMCPServerObjectKey(make(map[string]any), filepath.Join(repoDir, subDir, fileName), serversKey, includeType)
	}
	if err != nil {
		return err
	}
	targetPath, err := resolveConfinedTargetFile(repoDir, subDir, fileName, true)
	if err != nil {
		return err
	}
	return writeJSONObject(targetPath, root)
}

func uninstallMCPFile(repoDir, subDir, fileName, serversKey string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	targetPath, err := resolveConfinedTargetFile(repoDir, subDir, fileName, false)
	if err != nil {
		return err
	}
	if targetPath == "" {
		return nil
	}
	nextRoot, changed, err := prepareMCPServerRemovalKey(targetPath, serversKey)
	if err != nil || !changed {
		return err
	}
	return writeJSONObject(targetPath, nextRoot)
}

// InspectAllIDEHooks checks Slophound configuration across Claude, .mcp.json, Cursor, VS Code/Copilot, and Gemini.
func InspectAllIDEHooks(repoDir string) (IDEHookStatus, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	var st IDEHookStatus
	if sp, err := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", false); err != nil {
		return st, err
	} else if sp != "" {
		ok, pErr := hasClaudeManagedHooks(sp)
		if pErr != nil {
			return st, pErr
		}
		st.ClaudeHooks = ok
	}

	checks := []struct {
		subDir     string
		fileName   string
		serversKey string
		dest       *bool
	}{
		{"", ".mcp.json", "mcpServers", &st.MCPJSON},
		{".cursor", "mcp.json", "mcpServers", &st.CursorMCP},
		{".vscode", "mcp.json", "servers", &st.VSCodeMCP},
		{".gemini", "settings.json", "mcpServers", &st.GeminiMCP},
	}
	for _, c := range checks {
		p, err := resolveConfinedTargetFile(repoDir, c.subDir, c.fileName, false)
		if err != nil {
			return st, err
		}
		if p == "" {
			continue
		}
		ok, pErr := hasMCPServerEntryKey(p, c.serversKey)
		if pErr != nil {
			return st, pErr
		}
		*c.dest = ok
	}
	return st, nil
}

// UninstallGitHooks strips Slophound blocks from .git/hooks/{pre-commit,pre-push} cleanly.
// Missing .git directories are ignored so callers like deinit work on non-git folders.
func UninstallGitHooks(repoDir string, dryRun bool, stdout io.Writer) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if _, err := os.Lstat(filepath.Join(repoDir, ".git")); os.IsNotExist(err) {
		return nil
	}
	hooksDir, err := resolveConfinedHooksDir(repoDir, false)
	if err != nil {
		return err
	}
	if hooksDir == "" {
		return nil
	}
	for _, h := range managedHooks {
		hookPath := filepath.Join(hooksDir, h.name)
		if err := assertNotSymlinkFile(hookPath); err != nil {
			return err
		}
		data, err := os.ReadFile(hookPath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", hookPath, err)
		}
		cleaned, changed := removeHookBlock(string(data))
		if !changed {
			continue
		}
		rel := ".git/hooks/" + h.name
		if isEffectivelyEmptyHook(cleaned) {
			fmt.Fprintf(stdout, "REMOVE %s\n", rel)
			if !dryRun {
				if err := os.Remove(hookPath); err != nil {
					return fmt.Errorf("remove %s: %w", hookPath, err)
				}
			}
		} else {
			fmt.Fprintf(stdout, "STRIP %s\n", rel)
			if !dryRun {
				if err := contract.WriteFileAtomic(hookPath, []byte(cleaned), 0o755); err != nil {
					return fmt.Errorf("write %s: %w", hookPath, err)
				}
			}
		}
	}
	return nil
}

// DeinitIDEConfigs removes only Slophound hooks/MCP keys from all managed IDE JSON files,
// deleting a JSON file only if it becomes an empty object `{}`.
func DeinitIDEConfigs(repoDir string, dryRun bool, stdout io.Writer) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	if stdout == nil {
		stdout = io.Discard
	}
	targets := []struct {
		subDir   string
		fileName string
		rel      string
		isClaude bool
		key      string
	}{
		{".claude", "settings.json", ".claude/settings.json", true, ""},
		{"", ".mcp.json", ".mcp.json", false, "mcpServers"},
		{".cursor", "mcp.json", ".cursor/mcp.json", false, "mcpServers"},
		{".vscode", "mcp.json", ".vscode/mcp.json", false, "servers"},
		{".gemini", "settings.json", ".gemini/settings.json", false, "mcpServers"},
	}

	type pendingOp struct {
		path   string
		rel    string
		remove bool
		next   map[string]any
	}
	var ops []pendingOp
	for _, t := range targets {
		p, err := resolveConfinedTargetFile(repoDir, t.subDir, t.fileName, false)
		if err != nil {
			return err
		}
		if p == "" {
			continue
		}
		var (
			next    map[string]any
			changed bool
		)
		if t.isClaude {
			next, changed, err = prepareClaudeSettingsRemoval(p)
		} else {
			next, changed, err = prepareMCPServerRemovalKey(p, t.key)
		}
		if err != nil {
			return err
		}
		if !changed {
			continue
		}
		ops = append(ops, pendingOp{
			path:   p,
			rel:    t.rel,
			remove: len(next) == 0,
			next:   next,
		})
	}

	for _, op := range ops {
		if op.remove {
			fmt.Fprintf(stdout, "REMOVE %s\n", op.rel)
			if !dryRun {
				if err := os.Remove(op.path); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		} else {
			fmt.Fprintf(stdout, "STRIP %s\n", op.rel)
			if !dryRun {
				if err := writeJSONObject(op.path, op.next); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
