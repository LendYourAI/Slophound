package slophound

import "embed"

// EmbeddedAssets bundles canonical skills, personas, templates, schemas, IDE snippets, and pack skills.
//
//go:embed skills personas templates schema internal/assets/ide packs/php-vanilla/skills all:.claude/agents
var EmbeddedAssets embed.FS
