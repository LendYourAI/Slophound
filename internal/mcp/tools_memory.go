package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func memoryToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "memory_for_paths",
			"description": "Return global invariants plus path-overlapping memory cards from .slophound/memory/ sorted deterministically within max_tokens.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"paths"},
				"properties": map[string]any{
					"paths":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Target file paths or globs"},
					"max_tokens": map[string]any{"type": "integer", "description": "Maximum token budget (default 1500)"},
					"kind":       map[string]any{"type": "string", "enum": []string{"invariant", "decision", "gotcha", "negative_result"}, "description": "Optional card kind filter"},
					"format":     map[string]any{"type": "string", "enum": []string{"markdown", "json"}, "description": "Output format (default markdown)"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "memory_propose",
			"description": "Validate, secret-scan, duplicate-check, and write a git-pinned shared memory card under .slophound/memory/.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"title", "kind", "paths", "body"},
				"properties": map[string]any{
					"id":       map[string]any{"type": "string", "description": "Optional card slug ID (auto-generated from title if omitted)"},
					"title":    map[string]any{"type": "string", "description": "Concise rule title (1..120 chars)"},
					"kind":     map[string]any{"type": "string", "enum": []string{"invariant", "decision", "gotcha", "negative_result"}, "description": "Card kind"},
					"paths":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "1..15 repo-relative path globs"},
					"evidence": map[string]any{"type": "string", "description": "Optional short ref (decision, PR, task, test)"},
					"body":     map[string]any{"type": "string", "description": "Concise actionable guidance (<= 1500 chars)"},
					"force":    map[string]any{"type": "boolean", "description": "Overwrite existing or near-duplicate card"},
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "memory_stale",
			"description": "List memory cards whose scoped paths changed between verified_commit and HEAD.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":     map[string]any{"type": "string", "enum": []string{"invariant", "decision", "gotcha", "negative_result"}, "description": "Optional card kind filter"},
					"format":   map[string]any{"type": "string", "enum": []string{"json", "text"}, "description": "Output format (default json)"},
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "context_compile",
			"description": "Compile deterministic prompt-cache-ordered context (memory cards, decisions, structural repo_map, task contract) instead of crawling files.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"paths":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Target file paths or globs"},
					"task":       map[string]any{"type": "string", "description": "Optional confined task contract JSON or Markdown file"},
					"max_tokens": map[string]any{"type": "integer", "description": "Maximum token budget (default 3000)"},
					"format":     map[string]any{"type": "string", "enum": []string{"markdown", "json"}, "description": "Output format (default markdown)"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "run_compressed",
			"description": "Run a build/test command, store the redacted raw log in .slophound/logs/, and return a token-bounded failure digest.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"command"},
				"properties": map[string]any{
					"command":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Command argv array (no shell interpolation)"},
					"max_tokens": map[string]any{"type": "integer", "description": "Maximum failure digest token budget (default 1200)"},
					"proof_out":  map[string]any{"type": "string", "description": "Optional confined path to write ProofOfExecution JSON"},
					"scrub_env":  map[string]any{"type": "boolean", "description": "Strip sensitive environment variables before execution"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
	}
}

// ConfineOutFile verifies that candidate is a non-empty output file path within rootDir without symlink escape.
func ConfineOutFile(rootDir, candidate string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "."
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("resolve root dir: %w", err)
	}
	rootReal, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("eval root symlinks: %w", err)
	}

	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" || trimmed == "." {
		return "", fmt.Errorf("proof_out is required")
	}
	for _, seg := range strings.Split(strings.ReplaceAll(trimmed, "\\", "/"), "/") {
		if seg == ".." {
			return "", fmt.Errorf("proof_out %q resolves outside MCP workspace root", candidate)
		}
	}

	target := trimmed
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootReal, target)
	}
	cleaned := filepath.Clean(target)
	rel, err := filepath.Rel(rootReal, cleaned)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("proof_out %q resolves outside MCP workspace root", candidate)
	}

	cur := rootReal
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, lErr := os.Lstat(cur)
		if os.IsNotExist(lErr) {
			break
		}
		if lErr != nil {
			return "", fmt.Errorf("proof_out %q is not accessible: %w", candidate, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("proof_out %q traverses or targets a symlink", candidate)
		}
		if i == len(parts)-1 && info.IsDir() {
			return "", fmt.Errorf("proof_out %q is a directory", candidate)
		}
	}
	return cleaned, nil
}
