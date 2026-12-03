package slophound

import "embed"

// EmbeddedAssets bundles canonical skills, personas, templates, schemas, IDE snippets, and pack skills.
//
//go:embed all:.agents/skills all:.agents/personas .github/pull_request_template.md .github/ISSUE_TEMPLATE templates/github/CODEOWNERS.example schema internal/assets/ide packs all:.claude/agents
var EmbeddedAssets embed.FS
