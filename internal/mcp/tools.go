package mcp

func toolDefinitions() []map[string]any {
	base := []map[string]any{
		{
			"name":        "slophound_check",
			"description": "Inspect staged or git-diff changes for AI slop, secrets, path violations, config weakening, and stack-specific hazards.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":       map[string]any{"type": "string", "description": "Base git ref for diff comparison"},
					"head":       map[string]any{"type": "string", "description": "Head git ref for diff comparison"},
					"staged":     map[string]any{"type": "boolean", "description": "Inspect staged index diff (--staged)"},
					"dirty":      map[string]any{"type": "boolean", "description": "Inspect staged, unstaged, and untracked changes (--dirty)"},
					"fast":       map[string]any{"type": "boolean", "description": "Fast hook mode (secrets, conflicts, stub/silence/debug, security path checks)"},
					"skip_paths": map[string]any{"type": "boolean", "description": "Skip allowed/protected/held path checks"},
					"packs":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Explicit language/surface packs"},
					"format":     map[string]any{"type": "string", "enum": []string{"text", "json", "github"}, "description": "Output format (default text)"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_context",
			"description": "Return a concise (<350-token) session-resume briefing with current branch, active task contract, git dirty/staged counts, local status, and next action.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
					"format":   map[string]any{"type": "string", "enum": []string{"text", "json", "markdown"}, "description": "Output format (default text)"},
				},
			},
		},
		{
			"name":        "slophound_status",
			"description": "Report current repository task-board issue leases, paused-quota expiries, and PR review queues.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":     map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"format":   map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_doctor",
			"description": "Audit local repository readiness: git, gh auth, .slophound.json, stack packs, git hooks, IDE rules, Claude hooks, and MCP config.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
					"format":   map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
				},
			},
		},
		{
			"name":        "slophound_review_pack",
			"description": "Build a prompt-injection-fenced PR review dossier with metadata checks and local diff summary.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pr"},
				"properties": map[string]any{
					"pr":              map[string]any{"type": "integer", "description": "Pull request number"},
					"repo":            map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"allow_same_user": map[string]any{"type": "boolean", "description": "Allow dossier generation when reviewer matches author"},
					"force":           map[string]any{"type": "boolean", "description": "Bypass CIRCUIT-BREAKER / status:blocked-human hard-stop"},
					"max_diff_chars":  map[string]any{"type": "integer", "description": "Maximum characters for diff sections before omitting files (default 60000)"},
					"max_rounds":      map[string]any{"type": "integer", "description": "Maximum review rounds before CIRCUIT-BREAKER (default from config or 3)"},
					"repo_dir":        map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_review_gate",
			"description": "Evaluate bounded 3-round convergence, checked HEAD match, defect count, NIT tracking, and circuit breaker state on a PR.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pr"},
				"properties": map[string]any{
					"pr":         map[string]any{"type": "integer", "description": "Pull request number"},
					"repo":       map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"max_rounds": map[string]any{"type": "integer", "description": "Maximum review rounds before CIRCUIT-BREAKER (default 3)"},
					"format":     map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
					"repo_dir":   map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_plan_check",
			"description": "Validate a slices.json plan manifest for contract compliance, DAG cycles, Goldilocks sizing, and parallel allowed_paths collisions.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"file"},
				"properties": map[string]any{
					"file":             map[string]any{"type": "string", "description": "Manifest file path confined within MCP workspace root"},
					"repo_dir":         map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
					"allow_collisions": map[string]any{"type": "boolean", "description": "Downgrade parallel allowed_paths collisions to warnings"},
					"format":           map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
				},
			},
		},
		{
			"name":        "slophound_plan_preview",
			"description": "Render topological wave schedule and Mermaid dependency graph for a slices.json manifest.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"file"},
				"properties": map[string]any{
					"file":             map[string]any{"type": "string", "description": "Manifest file path confined within MCP workspace root"},
					"repo_dir":         map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
					"allow_collisions": map[string]any{"type": "boolean", "description": "Downgrade parallel allowed_paths collisions to warnings"},
					"format":           map[string]any{"type": "string", "enum": []string{"text", "markdown", "json"}, "description": "Output format (default markdown)"},
				},
			},
		},
		{
			"name":        "slophound_explain",
			"description": "Return rationale, severity, pack, and Bad-vs-Good examples for a Slophound rule ID.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"rule_id"},
				"properties": map[string]any{
					"rule_id": map[string]any{"type": "string", "description": "Slophound rule ID (e.g. GO-PROD-PANIC, SLOP-STUB, path-safety)"},
					"format":  map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default text)"},
				},
			},
		},
		{
			"name":        "slophound_audit",
			"description": "Scan all tracked non-binary repository files for secrets, slop, and stack hazards and return a 0-100 health score.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"packs":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Explicit language/surface packs"},
					"baseline":    map[string]any{"type": "string", "description": "Optional baseline ratchet file path"},
					"no_baseline": map[string]any{"type": "boolean", "description": "Ignore .slophound-baseline.json"},
					"format":      map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default json)"},
					"repo_dir":    map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
	}
	tools := append(base, memoryToolDefinitions()...)
	return append(tools, workflowToolDefinitions()...)
}
