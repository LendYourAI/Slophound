package hooks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	claudePreToolCmd = "slophound check --staged --skip-paths"
	claudeStopCmd    = "slophound check --skip-paths"
)

// InstallClaude writes symlink-confined Slophound Stop/PreToolUse hooks into
// .claude/settings.json and registers the `slophound mcp` server into .mcp.json
// without overwriting existing keys or hooks. Both files are validated and merged
// in memory before any write occurs so neither is left partially updated on error.
func InstallClaude(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	// Validate paths & JSON in memory first before creating directories or writing either file.
	settingsTarget, err := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", false)
	if err != nil {
		return err
	}
	var settingsRoot map[string]any
	if settingsTarget != "" {
		settingsRoot, err = prepareClaudeSettingsMerge(settingsTarget)
	} else {
		settingsRoot, err = mergeClaudeSettingsObject(make(map[string]any), filepath.Join(repoDir, ".claude", "settings.json"))
	}
	if err != nil {
		return err
	}

	mcpTarget, err := resolveConfinedTargetFile(repoDir, "", ".mcp.json", false)
	if err != nil {
		return err
	}
	var mcpRoot map[string]any
	if mcpTarget != "" {
		mcpRoot, err = prepareMCPServerMerge(mcpTarget)
	} else {
		mcpRoot, err = mergeMCPServerObject(make(map[string]any), filepath.Join(repoDir, ".mcp.json"))
	}
	if err != nil {
		return err
	}

	settingsPath, err := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", true)
	if err != nil {
		return err
	}
	mcpPath, err := resolveConfinedTargetFile(repoDir, "", ".mcp.json", true)
	if err != nil {
		return err
	}
	if err := writeJSONObject(settingsPath, settingsRoot); err != nil {
		return err
	}
	return writeJSONObject(mcpPath, mcpRoot)
}

// InstallCursor writes a symlink-confined `slophound mcp` entry into .cursor/mcp.json
// while preserving all existing MCP servers and top-level keys.
func InstallCursor(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	existing, err := resolveConfinedTargetFile(repoDir, ".cursor", "mcp.json", false)
	if err != nil {
		return err
	}
	var mcpRoot map[string]any
	if existing != "" {
		mcpRoot, err = prepareMCPServerMerge(existing)
	} else {
		mcpRoot, err = mergeMCPServerObject(make(map[string]any), filepath.Join(repoDir, ".cursor", "mcp.json"))
	}
	if err != nil {
		return err
	}
	cursorMCPPath, err := resolveConfinedTargetFile(repoDir, ".cursor", "mcp.json", true)
	if err != nil {
		return err
	}
	return writeJSONObject(cursorMCPPath, mcpRoot)
}

// UninstallClaude removes managed Slophound hooks from .claude/settings.json and
// removes the `slophound` MCP server entry from .mcp.json cleanly.
// Both targets are validated and prepared in memory before any write executes.
func UninstallClaude(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	settingsPath, err := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", false)
	if err != nil {
		return err
	}
	var nextSettings map[string]any
	var settingsChanged bool
	if settingsPath != "" {
		nextSettings, settingsChanged, err = prepareClaudeSettingsRemoval(settingsPath)
		if err != nil {
			return err
		}
	}

	mcpPath, err := resolveConfinedTargetFile(repoDir, "", ".mcp.json", false)
	if err != nil {
		return err
	}
	var nextMCP map[string]any
	var mcpChanged bool
	if mcpPath != "" {
		nextMCP, mcpChanged, err = prepareMCPServerRemoval(mcpPath)
		if err != nil {
			return err
		}
	}

	if settingsChanged {
		if err := writeJSONObject(settingsPath, nextSettings); err != nil {
			return err
		}
	}
	if mcpChanged {
		if err := writeJSONObject(mcpPath, nextMCP); err != nil {
			return err
		}
	}
	return nil
}

// UninstallCursor removes the `slophound` entry from .cursor/mcp.json cleanly.
func UninstallCursor(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	cursorMCPPath, err := resolveConfinedTargetFile(repoDir, ".cursor", "mcp.json", false)
	if err != nil {
		return err
	}
	if cursorMCPPath == "" {
		return nil
	}
	nextMCP, changed, err := prepareMCPServerRemoval(cursorMCPPath)
	if err != nil || !changed {
		return err
	}
	return writeJSONObject(cursorMCPPath, nextMCP)
}

// InspectIDEHooks checks whether Claude hooks (.claude/settings.json), .mcp.json,
// and .cursor/mcp.json have Slophound configured cleanly inside repoDir.
func InspectIDEHooks(repoDir string) (claudeHooks, mcpJSON, cursorMCP bool, err error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	if sp, rErr := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", false); rErr != nil {
		return false, false, false, rErr
	} else if sp != "" {
		ok, pErr := hasClaudeManagedHooks(sp)
		if pErr != nil {
			return false, false, false, pErr
		}
		claudeHooks = ok
	}
	if mp, rErr := resolveConfinedTargetFile(repoDir, "", ".mcp.json", false); rErr != nil {
		return false, false, false, rErr
	} else if mp != "" {
		ok, pErr := hasMCPServerEntry(mp)
		if pErr != nil {
			return false, false, false, pErr
		}
		mcpJSON = ok
	}
	if cp, rErr := resolveConfinedTargetFile(repoDir, ".cursor", "mcp.json", false); rErr != nil {
		return false, false, false, rErr
	} else if cp != "" {
		ok, pErr := hasMCPServerEntry(cp)
		if pErr != nil {
			return false, false, false, pErr
		}
		cursorMCP = ok
	}
	return claudeHooks, mcpJSON, cursorMCP, nil
}

func resolveConfinedTargetFile(repoDir, subDir, fileName string, create bool) (string, error) {
	rootReal, err := resolveConfinedRepoRoot(repoDir)
	if err != nil {
		return "", err
	}

	parent := repoDir
	if subDir != "" {
		parent = filepath.Join(repoDir, subDir)
		pInfo, pErr := os.Lstat(parent)
		if pErr != nil {
			if os.IsNotExist(pErr) {
				if !create {
					return "", nil
				}
				if mkErr := os.MkdirAll(parent, 0o755); mkErr != nil {
					return "", fmt.Errorf("create %s: %w", parent, mkErr)
				}
			} else {
				return "", fmt.Errorf("stat %s: %w", parent, pErr)
			}
		} else {
			if pInfo.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("refusing symlink directory: %s", parent)
			}
			if !pInfo.IsDir() {
				return "", fmt.Errorf("%s is not a directory", parent)
			}
			if err := ensureInsideRoot(rootReal, parent); err != nil {
				return "", err
			}
		}
	}

	target := filepath.Join(parent, fileName)
	tInfo, tErr := os.Lstat(target)
	if tErr != nil {
		if os.IsNotExist(tErr) {
			if !create {
				return "", nil
			}
			return target, nil
		}
		return "", fmt.Errorf("stat %s: %w", target, tErr)
	}
	if tInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink config file: %s", target)
	}
	if tInfo.IsDir() {
		return "", fmt.Errorf("config target is a directory: %s", target)
	}
	if err := ensureInsideRoot(rootReal, target); err != nil {
		return "", err
	}
	return target, nil
}
