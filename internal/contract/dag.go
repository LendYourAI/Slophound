package contract

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type DAGNode struct {
	Source   string
	Contract map[string]any
}

// LoadDAGContracts loads a directory of .json/.md contracts or a JSON/MD DAG file.
func LoadDAGContracts(dagPath, titleOverride, idOverride string) ([]DAGNode, error) {
	info, err := os.Stat(dagPath)
	if err != nil {
		return nil, fmt.Errorf("--dag path not found: %s", dagPath)
	}

	if info.IsDir() {
		entries, err := os.ReadDir(dagPath)
		if err != nil {
			return nil, err
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext == ".json" || ext == ".md" {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		nodes := make([]DAGNode, 0, len(names))
		for _, fname := range names {
			fpath := filepath.Join(dagPath, fname)
			b, err := os.ReadFile(fpath)
			if err != nil {
				return nil, err
			}
			c, err := ParseText(string(b), "", "", fname)
			if err != nil {
				return nil, err
			}
			if _, ok := c["id"]; !ok {
				c["id"] = strings.TrimSuffix(fname, filepath.Ext(fname))
			}
			nodes = append(nodes, DAGNode{Source: fpath, Contract: c})
		}
		return nodes, nil
	}

	b, err := os.ReadFile(dagPath)
	if err != nil {
		return nil, err
	}
	raw := string(b)
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "{") {
		c, err := ParseText(raw, titleOverride, idOverride, dagPath)
		if err != nil {
			return nil, err
		}
		if _, ok := c["id"]; !ok {
			base := filepath.Base(dagPath)
			c["id"] = strings.TrimSuffix(base, filepath.Ext(base))
		}
		return []DAGNode{{Source: dagPath, Contract: c}}, nil
	}

	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON: %w", dagPath, err)
	}

	switch v := root.(type) {
	case []any:
		nodes := make([]DAGNode, 0, len(v))
		for idx, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s[%d]: DAG entry must be a JSON object", dagPath, idx)
			}
			c := cloneWithDefaults(m)
			if _, ok := c["id"]; !ok {
				c["id"] = strconv.Itoa(idx + 1)
			}
			nodes = append(nodes, DAGNode{Source: fmt.Sprintf("%s[%d]", dagPath, idx), Contract: c})
		}
		return nodes, nil
	case map[string]any:
		if tasksRaw, hasTasks := v["tasks"]; hasTasks {
			if tasksArr, ok := tasksRaw.([]any); ok {
				nodes := make([]DAGNode, 0, len(tasksArr))
				for idx, item := range tasksArr {
					m, ok := item.(map[string]any)
					if !ok {
						return nil, fmt.Errorf("%s.tasks[%d]: DAG entry must be a JSON object", dagPath, idx)
					}
					c := cloneWithDefaults(m)
					if _, ok := c["id"]; !ok {
						c["id"] = strconv.Itoa(idx + 1)
					}
					nodes = append(nodes, DAGNode{Source: fmt.Sprintf("%s.tasks[%d]", dagPath, idx), Contract: c})
				}
				return nodes, nil
			}
		}
		if _, hasTitle := v["title"]; hasTitle {
			if _, hasObj := v["objective"]; hasObj {
				c := cloneWithDefaults(v)
				if _, ok := c["id"]; !ok {
					base := filepath.Base(dagPath)
					c["id"] = strings.TrimSuffix(base, filepath.Ext(base))
				}
				return []DAGNode{{Source: dagPath, Contract: c}}, nil
			}
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		nodes := make([]DAGNode, 0, len(keys))
		for _, k := range keys {
			m, ok := v[k].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s.%s: DAG entry must be an object", dagPath, k)
			}
			c := cloneWithDefaults(m)
			if _, ok := c["id"]; !ok {
				c["id"] = k
			}
			nodes = append(nodes, DAGNode{Source: fmt.Sprintf("%s.%s", dagPath, k), Contract: c})
		}
		return nodes, nil
	default:
		return nil, fmt.Errorf("%s: unsupported DAG JSON root type", dagPath)
	}
}

// DetectDAGCycle checks task_dependencies for cycles using 3-color DFS (allowing diamond DAGs)
// and returns the exact cycle path if found.
func DetectDAGCycle(contracts []map[string]any) []string {
	graph := make(map[string][]string)
	display := make(map[string]string)

	for _, c := range contracts {
		rawIDVal, ok := c["id"]
		if !ok {
			continue
		}
		rawID := strings.TrimSpace(fmt.Sprint(rawIDVal))
		nid := normNodeID(rawID)
		if _, exists := display[nid]; !exists {
			display[nid] = rawID
		}
		var deps []string
		if depsRaw, ok := c["task_dependencies"].([]any); ok {
			for _, d := range depsRaw {
				dn := normNodeID(fmt.Sprint(d))
				if dn != "" {
					deps = append(deps, dn)
				}
			}
		} else if depsStr, ok := c["task_dependencies"].([]string); ok {
			for _, d := range depsStr {
				dn := normNodeID(d)
				if dn != "" {
					deps = append(deps, dn)
				}
			}
		}
		graph[nid] = deps
	}

	keys := make([]string, 0, len(graph))
	for k := range graph {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, nid := range keys {
		for _, dep := range graph[nid] {
			if dep == nid {
				lbl := display[nid]
				return []string{lbl, lbl}
			}
		}
	}

	state := make(map[string]int, len(graph)) // 0=unvisited, 1=visiting, 2=visited
	var stack []string

	var dfs func(u string) []string
	dfs = func(u string) []string {
		state[u] = 1
		stack = append(stack, u)
		for _, v := range graph[u] {
			if _, exists := graph[v]; !exists {
				continue
			}
			switch state[v] {
			case 1:
				idx := 0
				for i, x := range stack {
					if x == v {
						idx = i
						break
					}
				}
				cyc := make([]string, 0, len(stack)-idx+1)
				for _, x := range stack[idx:] {
					cyc = append(cyc, display[x])
				}
				cyc = append(cyc, display[v])
				return cyc
			case 0:
				if res := dfs(v); len(res) > 0 {
					return res
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[u] = 2
		return nil
	}

	for _, nid := range keys {
		if state[nid] == 0 {
			if res := dfs(nid); len(res) > 0 {
				return res
			}
		}
	}
	return nil
}

// InvKey extracts the canonical invariant ID prefix (e.g. "I1") or full string.
