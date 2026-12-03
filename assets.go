package slophound

import "embed"

// EmbeddedAssets bundles canonical skills, personas, templates, schemas, IDE snippets, and pack skills.
//
//go:embed all:.agents/skills all:.agents/personas templates schema internal/assets/ide packs all:.claude/agents
var EmbeddedAssets embed.FS
