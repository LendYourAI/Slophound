package mcp

func workflowToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "slophound_pre_pr",
			"description": "Run shift-left pre-PR verification across slophound check, pr-meta, and diff-line coverage.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":         map[string]any{"type": "string", "description": "Base git ref (auto-detected when omitted)"},
					"head":         map[string]any{"type": "string", "description": "Head git ref (default HEAD when base detected)"},
					"title":        map[string]any{"type": "string", "description": "Pull request title for pr-meta"},
					"branch":       map[string]any{"type": "string", "description": "Source branch name (auto-detected from git when omitted)"},
					"body_file":    map[string]any{"type": "string", "description": "PR body markdown file confined within MCP workspace root"},
					"proof":        map[string]any{"type": "string", "description": "ProofOfExecution JSON file confined within MCP workspace root"},
					"coverprofile": map[string]any{"type": "string", "description": "Go coverprofile file confined within MCP workspace root"},
					"lcov":         map[string]any{"type": "string", "description": "LCOV coverage file confined within MCP workspace root"},
					"skip_paths":   map[string]any{"type": "boolean", "description": "Forward --skip-paths to slophound check"},
					"format":       map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Output format (default text)"},
					"repo_dir":     map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_pr_meta",
			"description": "Validate PR title, branch format, issue links, summary, verification block, proof binding, and CODEOWNERS/UI evidence.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"title"},
				"properties": map[string]any{
					"title":     map[string]any{"type": "string", "description": "Pull request title (required)"},
					"branch":    map[string]any{"type": "string", "description": "Source branch name (auto-detected from git when omitted)"},
					"body":      map[string]any{"type": "string", "description": "Inline PR body markdown text"},
					"body_file": map[string]any{"type": "string", "description": "PR body markdown file confined within MCP workspace root"},
					"proof":     map[string]any{"type": "string", "description": "ProofOfExecution JSON file confined within MCP workspace root"},
					"base":      map[string]any{"type": "string", "description": "Base git ref for CODEOWNERS/UI check"},
					"head":      map[string]any{"type": "string", "description": "Head git ref for CODEOWNERS/UI check"},
					"range":     map[string]any{"type": "string", "description": "Explicit git diff range for CODEOWNERS/UI check"},
					"repo_dir":  map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_review_submit",
			"description": "Validate a structured review body, post the review via gh, sync PR/issue labels, and evaluate the bounded review gate.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"pr"},
				"properties": map[string]any{
					"pr":              map[string]any{"type": "integer", "description": "Pull request number"},
					"repo":            map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"body":            map[string]any{"type": "string", "description": "Inline structured review markdown body"},
					"body_file":       map[string]any{"type": "string", "description": "Structured review markdown file confined within MCP workspace root"},
					"allow_same_user": map[string]any{"type": "boolean", "description": "Allow owner/self-review override via --comment"},
					"auto_track_nits": map[string]any{"type": "boolean", "description": "Create or update deferred NIT tracking issue automatically"},
					"max_rounds":      map[string]any{"type": "integer", "description": "Maximum REQUEST_CHANGES rounds before CIRCUIT-BREAKER (default 3)"},
					"dry_run":         map[string]any{"type": "boolean", "description": "Preview review submission and gate result without mutating GitHub"},
					"repo_dir":        map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_claim",
			"description": "Sweep stale leases, verify status:ready + unassigned, and claim an issue via CAS with branch and active-task setup.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":    map[string]any{"type": "integer", "description": "Issue number to claim"},
					"type":     map[string]any{"type": "string", "enum": []string{"feat", "fix", "refactor", "perf", "test", "docs", "build", "ci", "chore", "revert"}, "description": "Branch prefix (default feat)"},
					"slug":     map[string]any{"type": "string", "description": "Explicit kebab-case branch slug"},
					"resume":   map[string]any{"type": "boolean", "description": "Check out existing local/remote branch instead of creating a new one"},
					"local":    map[string]any{"type": "boolean", "description": "Force local .slophound/board.json mode"},
					"repo":     map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
		{
			"name":        "slophound_plan_unblock",
			"description": "Promote eligible status:blocked issues whose prerequisite tasks are all closed to status:ready.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dry_run":  map[string]any{"type": "boolean", "description": "Preview status promotions without modifying GitHub or board.json"},
					"local":    map[string]any{"type": "boolean", "description": "Force local .slophound/board.json mode"},
					"repo":     map[string]any{"type": "string", "description": "GitHub repository owner/name"},
					"repo_dir": map[string]any{"type": "string", "description": "Repository directory confined within MCP workspace root"},
				},
			},
		},
	}
}
