package hooks

import (
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/contract"
	"os"
	"strings"
)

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

	if rawPre, ok := hooksMap["PreToolUse"]; ok && rawPre != nil {
		arr, isArr := rawPre.([]any)
		if !isArr {
			return nil, fmt.Errorf("%s PreToolUse: expected array of hook entries", path)
		}
		kept, _ := stripSlophoundEntries(arr)
		if len(kept) == 0 {
			delete(hooksMap, "PreToolUse")
		} else {
			hooksMap["PreToolUse"] = kept
		}
	}

	postEntries, err := upsertHookEntry(hooksMap["PostToolUse"], "Edit|Write", claudePostToolCmd)
	if err != nil {
		return nil, fmt.Errorf("%s PostToolUse: %w", path, err)
	}
	hooksMap["PostToolUse"] = postEntries

	stopEntries, err := upsertHookEntry(hooksMap["Stop"], "", claudeStopCmd)
	if err != nil {
		return nil, fmt.Errorf("%s Stop: %w", path, err)
	}
	hooksMap["Stop"] = stopEntries

	root["hooks"] = hooksMap
	return root, nil
}

func stripSlophoundEntries(arr []any) ([]any, bool) {
	var kept []any
	changed := false
	for _, item := range arr {
		cleaned, hadSlophound, keep := stripSlophoundCommandsFromEntry(item)
		if hadSlophound {
			changed = true
		}
		if keep {
			kept = append(kept, cleaned)
		}
	}
	return kept, changed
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
	for _, event := range []string{"PreToolUse", "PostToolUse", "Stop"} {
		arr, ok := hooksMap[event].([]any)
		if !ok {
			continue
		}
		kept, eventChanged := stripSlophoundEntries(arr)
		if eventChanged {
			changed = true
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
	hasPost, hasStop := false, false
	if arr, ok := hooksMap["PostToolUse"].([]any); ok {
		for _, item := range arr {
			if entryContainsSlophound(item) {
				hasPost = true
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
	return hasPost && hasStop, nil
}

func prepareMCPServerMerge(path string) (map[string]any, error) {
	return prepareMCPServerMergeKey(path, "mcpServers", false)
}

func prepareMCPServerMergeKey(path, serversKey string, includeType bool) (map[string]any, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return nil, err
	}
	return mergeMCPServerObjectKey(root, path, serversKey, includeType)
}

func mergeMCPServerObject(root map[string]any, path string) (map[string]any, error) {
	return mergeMCPServerObjectKey(root, path, "mcpServers", false)
}

func mergeMCPServerObjectKey(root map[string]any, path, serversKey string, includeType bool) (map[string]any, error) {
	var servers map[string]any
	if raw, ok := root[serversKey]; ok && raw != nil {
		m, isMap := raw.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("%s: expected '%s' to be a JSON object", path, serversKey)
		}
		servers = m
	} else {
		servers = make(map[string]any)
	}
	entry := map[string]any{
		"command": "slophound",
		"args":    []string{"mcp"},
	}
	if includeType {
		entry["type"] = "stdio"
	}
	servers["slophound"] = entry
	root[serversKey] = servers
	return root, nil
}

func prepareMCPServerRemoval(path string) (map[string]any, bool, error) {
	return prepareMCPServerRemovalKey(path, "mcpServers")
}

func prepareMCPServerRemovalKey(path, serversKey string) (map[string]any, bool, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return nil, false, err
	}
	servers, ok := root[serversKey].(map[string]any)
	if !ok {
		return root, false, nil
	}
	if _, exists := servers["slophound"]; !exists {
		return root, false, nil
	}
	delete(servers, "slophound")
	if len(servers) == 0 {
		delete(root, serversKey)
	}
	return root, true, nil
}

func hasMCPServerEntry(path string) (bool, error) {
	return hasMCPServerEntryKey(path, "mcpServers")
}

func hasMCPServerEntryKey(path, serversKey string) (bool, error) {
	root, err := readJSONObject(path)
	if err != nil {
		return false, err
	}
	servers, ok := root[serversKey].(map[string]any)
	if !ok {
		return false, nil
	}
	_, exists := servers["slophound"]
	return exists, nil
}
