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

func prepareClaudeSettingsMerge(path string) (map[string]any, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return nil, err
	}
	return mergeClaudeSettingsObject(root, path)
}

func mergeClaudeSettingsObject(root map[string]any, path string) (map[string]any, error) {
	var hooksMap map[string]any
	if rawHooks, ok := root["hooks"]; ok && rawHooks != nil {
		m, isMap := rawHooks.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("%s: expected 'hooks' to be a JSON object", path)
		}
		hooksMap = m
	} else {
		hooksMap = make(map[string]any)
	}

	preEntries, err := upsertHookEntry(hooksMap["PreToolUse"], "Bash", claudePreToolCmd)
	if err != nil {
		return nil, fmt.Errorf("%s PreToolUse: %w", path, err)
	}
	hooksMap["PreToolUse"] = preEntries

	stopEntries, err := upsertHookEntry(hooksMap["Stop"], "", claudeStopCmd)
	if err != nil {
		return nil, fmt.Errorf("%s Stop: %w", path, err)
	}
	hooksMap["Stop"] = stopEntries

	root["hooks"] = hooksMap
	return root, nil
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
	inserted := false
	for _, item := range list {
		trimmedItem, hadSlophound, keep := stripSlophoundCommandsFromEntry(item)
		if hadSlophound && !inserted {
			out = append(out, desired)
			inserted = true
		}
		if keep {
			out = append(out, trimmedItem)
		}
	}
	if !inserted {
		out = append(out, desired)
	}
	return out, nil
}

func isSlophoundCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	return trimmed == "slophound" || strings.HasPrefix(trimmed, "slophound ")
}

func stripSlophoundCommandsFromEntry(item any) (cleaned any, hadSlophound bool, keep bool) {
	m, ok := item.(map[string]any)
	if !ok {
		return item, false, true
	}
	arr, ok := m["hooks"].([]any)
	if !ok {
		return item, false, true
	}
	var keptHooks []any
	for _, h := range arr {
		hm, ok := h.(map[string]any)
		if ok {
			if cmd, _ := hm["command"].(string); isSlophoundCommand(cmd) {
				hadSlophound = true
				continue
			}
		}
		keptHooks = append(keptHooks, h)
	}
	if !hadSlophound {
		return item, false, true
	}
	if len(keptHooks) == 0 {
		return nil, true, false
	}
	cloned := make(map[string]any, len(m))
	for k, v := range m {
		cloned[k] = v
	}
	cloned["hooks"] = keptHooks
	return cloned, true, true
}

func entryContainsSlophound(item any) bool {
	_, had, _ := stripSlophoundCommandsFromEntry(item)
	return had
}

func prepareClaudeSettingsRemoval(path string) (map[string]any, bool, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return nil, false, err
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok {
		return root, false, nil
	}
	changed := false
	for _, event := range []string{"PreToolUse", "Stop"} {
		arr, ok := hooksMap[event].([]any)
		if !ok {
			continue
		}
		var kept []any
		for _, item := range arr {
			cleaned, hadSlophound, keep := stripSlophoundCommandsFromEntry(item)
			if hadSlophound {
				changed = true
			}
			if keep {
				kept = append(kept, cleaned)
			}
		}
		if len(kept) == 0 {
			delete(hooksMap, event)
		} else {
			hooksMap[event] = kept
		}
	}
	if !changed {
		return root, false, nil
	}
	if len(hooksMap) == 0 {
		delete(root, "hooks")
	}
	return root, true, nil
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

func prepareMCPServerMerge(path string) (map[string]any, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return nil, err
	}
	return mergeMCPServerObject(root, path)
}

func mergeMCPServerObject(root map[string]any, path string) (map[string]any, error) {
	var servers map[string]any
	if raw, ok := root["mcpServers"]; ok && raw != nil {
		m, isMap := raw.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("%s: expected 'mcpServers' to be a JSON object", path)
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
	return root, nil
}

func prepareMCPServerRemoval(path string) (map[string]any, bool, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return nil, false, err
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return root, false, nil
	}
	if _, exists := servers["slophound"]; !exists {
		return root, false, nil
	}
	delete(servers, "slophound")
	if len(servers) == 0 {
		delete(root, "mcpServers")
	}
	return root, true, nil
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
