package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
)

const (
	claudePreToolCmd = "slophound check --staged --skip-paths"
	claudeStopCmd    = "slophound check --skip-paths"
)

// InstallClaude writes symlink-confined Slophound Stop/PreToolUse hooks into
// .claude/settings.json and registers the `slophound mcp` server into .mcp.json
// without overwriting existing keys or hooks.
func InstallClaude(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	settingsPath, err := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", true)
	if err != nil {
		return err
	}
	if err := mergeClaudeSettingsFile(settingsPath); err != nil {
		return err
	}
	mcpPath, err := resolveConfinedTargetFile(repoDir, "", ".mcp.json", true)
	if err != nil {
		return err
	}
	return mergeMCPServerFile(mcpPath)
}

// InstallCursor writes a symlink-confined `slophound mcp` entry into .cursor/mcp.json
// while preserving all existing MCP servers and top-level keys.
func InstallCursor(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	cursorMCPPath, err := resolveConfinedTargetFile(repoDir, ".cursor", "mcp.json", true)
	if err != nil {
		return err
	}
	return mergeMCPServerFile(cursorMCPPath)
}

// UninstallClaude removes managed Slophound hooks from .claude/settings.json and
// removes the `slophound` MCP server entry from .mcp.json cleanly.
func UninstallClaude(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	settingsPath, err := resolveConfinedTargetFile(repoDir, ".claude", "settings.json", false)
	if err != nil {
		return err
	}
	if settingsPath != "" {
		if err := removeClaudeSettingsHooks(settingsPath); err != nil {
			return err
		}
	}
	mcpPath, err := resolveConfinedTargetFile(repoDir, "", ".mcp.json", false)
	if err != nil {
		return err
	}
	if mcpPath != "" {
		return removeMCPServerEntry(mcpPath)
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
	if cursorMCPPath != "" {
		return removeMCPServerEntry(cursorMCPPath)
	}
	return nil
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
		if ok, _ := hasClaudeManagedHooks(sp); ok {
			claudeHooks = true
		}
	}
	if mp, rErr := resolveConfinedTargetFile(repoDir, "", ".mcp.json", false); rErr != nil {
		return false, false, false, rErr
	} else if mp != "" {
		if ok, _ := hasMCPServerEntry(mp); ok {
			mcpJSON = true
		}
	}
	if cp, rErr := resolveConfinedTargetFile(repoDir, ".cursor", "mcp.json", false); rErr != nil {
		return false, false, false, rErr
	} else if cp != "" {
		if ok, _ := hasMCPServerEntry(cp); ok {
			cursorMCP = true
		}
	}
	return claudeHooks, mcpJSON, cursorMCP, nil
}

func resolveConfinedTargetFile(repoDir, subDir, fileName string, create bool) (string, error) {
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
		}
		if err := ensureInsideRoot(rootReal, parent); err != nil {
			return "", err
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

func readJSONObject(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) || (err == nil && strings.TrimSpace(string(data)) == "") {
		return make(map[string]any), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if root == nil {
		return nil, fmt.Errorf("parse %s: expected JSON object", path)
	}
	return root, nil
}

func writeJSONObject(path string, root map[string]any) error {
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return contract.WriteFileAtomic(path, encoded, 0o644)
}

func mergeClaudeSettingsFile(path string) error {
	root, err := readJSONObject(path)
	if err != nil {
		return err
	}
	var hooksMap map[string]any
	if rawHooks, ok := root["hooks"]; ok && rawHooks != nil {
		m, isMap := rawHooks.(map[string]any)
		if !isMap {
			return fmt.Errorf("%s: expected 'hooks' to be a JSON object", path)
		}
		hooksMap = m
	} else {
		hooksMap = make(map[string]any)
	}

	preEntries, err := upsertHookEntry(hooksMap["PreToolUse"], "Bash", claudePreToolCmd)
	if err != nil {
		return fmt.Errorf("%s PreToolUse: %w", path, err)
	}
	hooksMap["PreToolUse"] = preEntries

	stopEntries, err := upsertHookEntry(hooksMap["Stop"], "", claudeStopCmd)
	if err != nil {
		return fmt.Errorf("%s Stop: %w", path, err)
	}
	hooksMap["Stop"] = stopEntries

	root["hooks"] = hooksMap
	return writeJSONObject(path, root)
}

func upsertHookEntry(rawList any, matcher, command string) ([]any, error) {
	var list []any
	if rawList != nil {
		arr, ok := rawList.([]any)
		if !ok {
			return nil, fmt.Errorf("expected array of hook entries")
		}
		list = arr
	}

	desired := map[string]any{
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": command,
			},
		},
	}
	if matcher != "" {
		desired["matcher"] = matcher
	}

	out := make([]any, 0, len(list)+1)
	replaced := false
	for _, item := range list {
		if entryContainsSlophound(item) {
			if !replaced {
				out = append(out, desired)
				replaced = true
			}
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, desired)
	}
	return out, nil
}

func entryContainsSlophound(item any) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	arr, ok := m["hooks"].([]any)
	if !ok {
		return false
	}
	for _, h := range arr {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := hm["command"].(string)
		if strings.HasPrefix(strings.TrimSpace(cmd), "slophound ") {
			return true
		}
	}
	return false
}

func removeClaudeSettingsHooks(path string) error {
	root, err := readJSONObject(path)
	if err != nil {
		return err
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return nil
	}
	for _, event := range []string{"PreToolUse", "Stop"} {
		arr, ok := hooksMap[event].([]any)
		if !ok {
			continue
		}
		var kept []any
		for _, item := range arr {
			if !entryContainsSlophound(item) {
				kept = append(kept, item)
			}
		}
		if len(kept) == 0 {
			delete(hooksMap, event)
		} else {
			hooksMap[event] = kept
		}
	}
	if len(hooksMap) == 0 {
		delete(root, "hooks")
	}
	return writeJSONObject(path, root)
}

func hasClaudeManagedHooks(path string) (bool, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return false, err
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return false, nil
	}
	hasPre, hasStop := false, false
	if arr, ok := hooksMap["PreToolUse"].([]any); ok {
		for _, item := range arr {
			if entryContainsSlophound(item) {
				hasPre = true
				break
			}
		}
	}
	if arr, ok := hooksMap["Stop"].([]any); ok {
		for _, item := range arr {
			if entryContainsSlophound(item) {
				hasStop = true
				break
			}
		}
	}
	return hasPre && hasStop, nil
}

func mergeMCPServerFile(path string) error {
	root, err := readJSONObject(path)
	if err != nil {
		return err
	}
	var servers map[string]any
	if raw, ok := root["mcpServers"]; ok && raw != nil {
		m, isMap := raw.(map[string]any)
		if !isMap {
			return fmt.Errorf("%s: expected 'mcpServers' to be a JSON object", path)
		}
		servers = m
	} else {
		servers = make(map[string]any)
	}
	servers["slophound"] = map[string]any{
		"command": "slophound",
		"args":    []string{"mcp"},
	}
	root["mcpServers"] = servers
	return writeJSONObject(path, root)
}

func removeMCPServerEntry(path string) error {
	root, err := readJSONObject(path)
	if err != nil {
		return err
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return nil
	}
	if _, exists := servers["slophound"]; !exists {
		return nil
	}
	delete(servers, "slophound")
	return writeJSONObject(path, root)
}

func hasMCPServerEntry(path string) (bool, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return false, err
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return false, nil
	}
	_, exists := servers["slophound"]
	return exists, nil
}
