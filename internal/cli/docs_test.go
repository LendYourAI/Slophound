package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReadmeLogoAssetsAndHeader(t *testing.T) {
	root := repoRootForDistTests(t)
	readme := readRepoFileForDistTests(t, root, "README.md")

	requiredAssets := []string{
		"docs/assets/slophound-logo.svg",
		"docs/assets/slophound-logo-light.svg",
	}
	for _, rel := range requiredAssets {
		full := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil {
			t.Fatalf("missing required asset %s: %v", rel, err)
		}
		if info.Size() == 0 {
			t.Fatalf("asset %s must not be empty", rel)
		}
	}

	for _, removedRel := range []string{
		"docs/assets/banner-dark.png",
		"docs/assets/banner-light.png",
		"docs/assets/slophound-logo.png",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(removedRel))); !os.IsNotExist(err) {
			t.Fatalf("orphan asset %s should be removed", removedRel)
		}
	}

	assetsEntries, err := os.ReadDir(filepath.Join(root, "docs", "assets"))
	if err != nil {
		t.Fatalf("read docs/assets: %v", err)
	}
	for _, ent := range assetsEntries {
		if ent.IsDir() {
			continue
		}
		rel := "docs/assets/" + ent.Name()
		if !strings.Contains(readme, rel) {
			t.Errorf("orphan asset %s under docs/assets is not referenced in README.md", rel)
		}
	}

	if !strings.Contains(readme, "<picture>") || !strings.Contains(readme, "</picture>") {
		t.Fatalf("README.md must include a <picture> logo element")
	}
	for _, want := range []string{
		`media="(prefers-color-scheme: dark)"`,
		`srcset="docs/assets/slophound-logo.svg"`,
		`media="(prefers-color-scheme: light)"`,
		`srcset="docs/assets/slophound-logo-light.svg"`,
		`<h1>Slophound</h1>`,
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README.md header missing %s", want)
		}
	}
}

func TestReadmeStructureCopyBansAndMermaid(t *testing.T) {
	root := repoRootForDistTests(t)
	readme := readRepoFileForDistTests(t, root, "README.md")

	detailsIdx := strings.Index(readme, "<details>")
	if detailsIdx < 0 {
		t.Fatalf("README.md missing <details> accordions")
	}
	aboveDetails := strings.ReplaceAll(readme[:detailsIdx], "\r\n", "\n")
	aboveLines := strings.Count(aboveDetails, "\n")
	if aboveLines > 140 {
		t.Fatalf("README.md has %d lines above first <details> (limit 140)", aboveLines)
	}

	requiredSnippets := []string{
		"## Try It in 30 Seconds",
		"## Why Slophound",
		"Without Slophound",
		"With Slophound",
		"### Model & Harness Agnostic (Zero Commands Required)",
		"### Scale From 1 Dev to 500 Concurrent Agents",
		"### Instant Legacy Adoption & Code Scanning",
		"### Built-In Visual Dashboard",
		"## How It Works",
		"## Reference",
		"<details>",
		"GitHub Action &amp; SARIF 2.1.0 Code Scanning",
		"Supported IDEs, Agent Harnesses &amp; Models",
		"Built-In Language, Surface &amp; Supply-Chain Packs",
		"Multi-Agent Task Board Lifecycle &amp; .slophound.json Reference",
		"Full CLI Reference",
		"LendYourAI",
		"MIT License",
	}
	for _, snippet := range requiredSnippets {
		if !strings.Contains(readme, snippet) {
			t.Fatalf("README.md missing required section/element %q", snippet)
		}
	}

	readmeWithoutActionRef := strings.ReplaceAll(readme, "LendYourAI/slophound@v0", "")
	if m := regexp.MustCompile(`v0\.[0-9]+`).FindString(readmeWithoutActionRef); m != "" {
		t.Fatalf("README.md must remain timeless (found version tag %q outside LendYourAI/slophound@v0)", m)
	}
	if m := regexp.MustCompile(`(?:^|[^0-9.])(0\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?)\b`).FindStringSubmatch(readme); len(m) > 1 {
		t.Fatalf("README.md must not hardcode release version %q", m[1])
	}
	for _, changelogPhrase := range []string{
		"Single-line regexes miss",
		"Dropped [MINOR]",
		"With Slophound v0.",
		"Slophound v0.",
	} {
		if strings.Contains(readme, changelogPhrase) {
			t.Fatalf("README.md must not contain changelog narration %q", changelogPhrase)
		}
	}

	jargonRe := regexp.MustCompile(`(?i)\b(4-lane|NUL-safe|call-window|dual-signal)\b`)
	if m := jargonRe.FindString(readme); m != "" {
		t.Fatalf("README.md must not contain internal jargon nickname %q", m)
	}

	if strings.Contains(readme, "↗") {
		t.Fatalf("README.md must not contain ↗ arrow characters")
	}

	clicheRe := regexp.MustCompile(`(?i)\b(unlock|unleash|supercharge|seamless|elevate|game-changer|next-gen)\b`)
	if m := clicheRe.FindString(readme); m != "" {
		t.Fatalf("README.md contains banned AI cliché %q", m)
	}

	prose := stripFencedCodeAndComments(readme)
	if strings.Contains(prose, "!") {
		t.Fatalf("README.md prose outside fenced code blocks and HTML comments must not contain exclamation marks")
	}

	mermaidBlocks := extractMermaidBlocks(readme)
	if len(mermaidBlocks) < 2 {
		t.Fatalf("expected at least 2 mermaid blocks in README.md, got %d", len(mermaidBlocks))
	}

	var sawFlowchart, sawStateDiagram bool
	unquotedBracketRe := regexp.MustCompile(`\[[^"\]]*[()<>][^"\]]*\]`)
	for _, block := range mermaidBlocks {
		trimmed := strings.TrimSpace(block)
		if strings.HasPrefix(trimmed, "flowchart LR") || strings.HasPrefix(trimmed, "flowchart TD") {
			if strings.HasPrefix(trimmed, "flowchart LR") {
				sawFlowchart = true
			}
			if m := unquotedBracketRe.FindString(trimmed); m != "" {
				t.Fatalf("flowchart node label with special characters must be double-quoted: %s", m)
			}
		}
		if strings.HasPrefix(trimmed, "stateDiagram-v2") {
			sawStateDiagram = true
			for _, line := range strings.Split(trimmed, "\n") {
				ln := strings.TrimSpace(line)
				if strings.Contains(ln, "-->") {
					edgePart := strings.SplitN(ln, ":", 2)[0]
					if strings.Contains(edgePart, "status:") {
						t.Fatalf("stateDiagram-v2 transition must use clean state IDs rather than status:* with colons: %s", ln)
					}
				}
			}
		}
	}
	if !sawFlowchart {
		t.Fatalf("README.md missing mermaid flowchart LR block")
	}
	if !sawStateDiagram {
		t.Fatalf("README.md missing mermaid stateDiagram-v2 block")
	}

	// Regression: ensure README sample CLI output uses authentic rule IDs and summary footer.
	checkSectionStart := strings.Index(readme, "## Why Slophound")
	if checkSectionStart < 0 {
		t.Fatalf("missing Why Slophound section in README.md")
	}
	checkSectionEnd := strings.Index(readme[checkSectionStart:], "### Model & Harness Agnostic")
	if checkSectionEnd < 0 {
		t.Fatalf("missing Model & Harness Agnostic section after sample output")
	}
	sample := readme[checkSectionStart : checkSectionStart+checkSectionEnd]
	if !strings.Contains(sample, "slophound check --dirty") {
		t.Fatalf("README sample output must demonstrate slophound check --dirty")
	}
	ruleIDRe := regexp.MustCompile(`(?m)^\[([A-Za-z0-9-]+)\]`)
	matches := ruleIDRe.FindAllStringSubmatch(sample, -1)
	if len(matches) == 0 {
		t.Fatalf("expected sample findings in README check snippet")
	}
	for _, m := range matches {
		if !isKnownRuleID(m[1]) {
			t.Fatalf("README sample output uses unknown/stale rule ID [%s]", m[1])
		}
	}
	if !strings.Contains(sample, "slophound check: FAIL |") {
		t.Fatalf("README sample output must use exact `slophound check: FAIL | ...` summary format")
	}
}

func TestV05DocsConsistency(t *testing.T) {
	root := repoRootForDistTests(t)
	docFiles := []string{
		"AGENTS.md",
		"docs/architecture.md",
		"docs/security.md",
		"docs/testing.md",
		"docs/workflow.md",
	}

	stalePatterns := []string{
		"lib/*.sh",
		"tests/php-vanilla/run.php",
		"tests/cli/test_",
		"json.sh",
		"board.sh",
	}

	for _, rel := range docFiles {
		content := readRepoFileForDistTests(t, root, rel)
		for _, stale := range stalePatterns {
			if strings.Contains(content, stale) {
				t.Fatalf("%s still contains stale v0.1 reference %q", rel, stale)
			}
		}
		if !strings.Contains(content, "1.21") {
			t.Fatalf("%s must document Go 1.21+ core", rel)
		}
		if rel != "docs/security.md" && !strings.Contains(content, "go test") {
			t.Fatalf("%s must document go test verification", rel)
		}
	}

	agents := readRepoFileForDistTests(t, root, "AGENTS.md")
	agentsLines := strings.Count(agents, "\n")
	if len(agents) > 0 && !strings.HasSuffix(agents, "\n") {
		agentsLines++
	}
	if agentsLines > 85 || len(agents) > 3600 {
		t.Fatalf("AGENTS.md exceeds cap: %d lines / %d bytes (limit 85 lines / 3600 bytes)", agentsLines, len(agents))
	}

	arch := readRepoFileForDistTests(t, root, "docs/architecture.md")
	for _, want := range []string{
		"plan", "PLAN-WAVE-COLLISION", "ConfineFile", "review-pack", "review-gate",
		"mcp", "sqlmigrations", "githubactions", "doctor", "hook", "status", "action.yml",
		"internal/upgrade/", "min_version", "context", "review submit", "slophound.rb",
		"slophound.json", "internal/rules/", "internal/audit/", "internal/webui/",
		"CAS", "sarif", "SLOP-DUP-BLOCK", "SLOP-MEGA-FUNC", "DEP-LOCKFILE-DRIFT",
		"DEP-UNTRUSTED-SOURCE", "--pre", "windows/arm64", "max_function_lines",
		"audit", "baseline", "ui", "rules", "explain", "cleanup-worktrees",
		"--next", "--worktree", "--claim",
	} {
		if !strings.Contains(arch, want) {
			t.Fatalf("docs/architecture.md missing v0.6.1-alpha component %q", want)
		}
	}
	archRuleRe := regexp.MustCompile("`((?:SLOP|DEP|TS|PY|GO|RS|SQL|GHA|PLAN)-[A-Z0-9-]+)`")
	for _, m := range archRuleRe.FindAllStringSubmatch(arch, -1) {
		if !isKnownRuleID(m[1]) {
			t.Fatalf("docs/architecture.md references unknown/stale rule ID [%s]", m[1])
		}
	}

	readme := readRepoFileForDistTests(t, root, "README.md")
	for _, want := range []string{
		"slophound mcp", "slophound plan", "shape-plan", "create-tasks",
		"PLAN-WAVE-COLLISION", "slophound_plan_check", "slophound_plan_preview",
		"review-gate", "slophound review submit", "slophound context",
		"slophound board export-github", "min_version", "slophound update",
		"slophound deinit", "slophound uninstall", "slophound quick",
		"slophound check --dirty", "slophound.rb", "slophound.json",
		"sql-migrations", "github-actions", "SLOP-CONFIG-WEAKEN", "custom_rules",
		"ui_paths", "blocked_human", "LendYourAI/slophound@v0",
		"slophound audit", "slophound baseline", "slophound ui",
		"slophound rules", "slophound explain", "upload-sarif", "sarif-file",
		"max_function_lines", "SLOP-DUP-BLOCK", "SLOP-MEGA-FUNC",
		"DEP-LOCKFILE-DRIFT", "DEP-UNTRUSTED-SOURCE", "cleanup-worktrees",
		"review-pack", "--claim", "--next", "--worktree", "--pre",
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README.md missing timeless feature reference %q", want)
		}
	}
	if Version != "0.6.1-alpha" {
		t.Fatalf("cli.Version = %q, want 0.6.1-alpha", Version)
	}
	for _, verFile := range []string{"internal/syncer/types.go", "internal/mcp/server.go", "action.yml", "install.sh", "install.ps1", "AGENTS.md", "docs/architecture.md", "docs/testing.md"} {
		body := readRepoFileForDistTests(t, root, verFile)
		if !strings.Contains(body, Version) {
			t.Fatalf("%s missing version %s", verFile, Version)
		}
	}
}

func isKnownRuleID(id string) bool {
	known := map[string]bool{
		"no-node": true, "git-symlink": true, "git-submodule": true, "path-safety": true,
		"protected-path": true, "held-path": true, "allowed-path": true, "max-files": true, "max-changed-lines": true,
		"min-version": true,
		"memory-schema": true, "memory-glob": true, "memory-size": true, "memory-secret": true,
		"SECRET-PATTERN": true, "SENSITIVE-FILE": true,
		"SLOP-CONFLICT": true, "SLOP-STUB": true, "SLOP-SILENCE": true, "SLOP-TEST-SKIP": true, "SLOP-TEST-EMPTY": true,
		"SLOP-SWALLOW": true, "SLOP-DEBUG": true, "SLOP-NARRATION": true, "SLOP-CONFIG-WEAKEN": true,
		"SLOP-DUP-BLOCK": true, "SLOP-MEGA-FUNC": true,
		"DEP-LOCKFILE-DRIFT": true, "DEP-UNTRUSTED-SOURCE": true,
		"TS-UNPINNED-DEP": true, "TS-PUBLIC-SECRET": true, "TS-ANY": true, "TS-EVAL": true, "TS-DANGEROUS-HTML": true,
		"PY-SHELL-INJECT": true, "PY-UNSAFE-EVAL": true, "PY-MUTABLE-DEFAULT": true, "PY-WILDCARD-IMPORT": true, "PY-FSTRING-SQL": true,
		"GO-SQL-SPRINTF": true, "GO-PROD-PANIC": true, "GO-TODO-CONTEXT": true, "GO-DEFAULT-HTTP": true,
		"RS-UNWRAP": true, "RS-PLACEHOLDER": true, "RS-UNSAFE-SAFETY": true,
		"SQL-MIGRATION-IMMUTABLE": true, "SQL-DESTRUCTIVE-DDL": true, "SQL-SELECT-STAR": true, "SQL-OFFSET-PAGINATION": true,
		"GHA-SCRIPT-INJECT": true, "GHA-PR-TARGET": true, "GHA-UNPINNED-ACTION": true,
		"PLAN-WAVE-COLLISION": true,
	}
	return known[id]
}

func stripFencedCodeAndComments(md string) string {
	noComments := regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(md, "")
	lines := strings.Split(strings.ReplaceAll(noComments, "\r\n", "\n"), "\n")
	var out strings.Builder
	inFence := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if !inFence {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func extractMermaidBlocks(md string) []string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var blocks []string
	inMermaid := false
	var cur strings.Builder
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inMermaid {
			if trimmed == "```mermaid" {
				inMermaid = true
				cur.Reset()
			}
			continue
		}
		if trimmed == "```" {
			inMermaid = false
			blocks = append(blocks, cur.String())
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
	}
	return blocks
}

func TestGoSourceFileCaps(t *testing.T) {
	root := repoRootForDistTests(t)
	const maxLines = 500
	const maxBytes = 18000

	for _, dir := range []string{"cmd", "internal"} {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			lines := bytes.Count(raw, []byte("\n"))
			if len(raw) > 0 && raw[len(raw)-1] != '\n' {
				lines++
			}
			if lines > maxLines || len(raw) > maxBytes {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s exceeds production Go source cap: %d lines / %d bytes (limit %d lines / %d bytes)",
					filepath.ToSlash(rel), lines, len(raw), maxLines, maxBytes)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("WalkDir %s: %v", dir, err)
		}
	}
}

func TestDocCommandAndMCPRegistryParity(t *testing.T) {
	root := repoRootForDistTests(t)

	// 1. Parse registered CLI subcommands from internal/cli/cli.go.
	cliSrc := readRepoFileForDistTests(t, root, "internal/cli/cli.go")
	swStart := strings.Index(cliSrc, "switch cmd {")
	swEnd := strings.Index(cliSrc, "default:")
	if swStart < 0 || swEnd <= swStart {
		t.Fatalf("unable to locate switch cmd block in internal/cli/cli.go")
	}
	switchBody := cliSrc[swStart:swEnd]
	caseRe := regexp.MustCompile(`(?m)^\s*case\s+([^:]+):`)
	strLitRe := regexp.MustCompile(`"([^"]+)"`)
	registeredCmds := make(map[string]bool)
	for _, m := range caseRe.FindAllStringSubmatch(switchBody, -1) {
		for _, sm := range strLitRe.FindAllStringSubmatch(m[1], -1) {
			registeredCmds[sm[1]] = true
		}
	}
	if len(registeredCmds) < 20 {
		t.Fatalf("parsed unexpectedly few CLI commands (%d)", len(registeredCmds))
	}

	// 2. Parse registered MCP tool names from internal/mcp/tools*.go.
	mcpFiles, err := filepath.Glob(filepath.Join(root, "internal", "mcp", "tools*.go"))
	if err != nil || len(mcpFiles) == 0 {
		t.Fatalf("glob internal/mcp/tools*.go: %v (count=%d)", err, len(mcpFiles))
	}
	mcpNameRe := regexp.MustCompile(`"name"\s*:\s*"([^"]+)"`)
	registeredMCP := make(map[string]bool)
	for _, f := range mcpFiles {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, rErr := os.ReadFile(f)
		if rErr != nil {
			t.Fatalf("read %s: %v", f, rErr)
		}
		for _, m := range mcpNameRe.FindAllStringSubmatch(string(raw), -1) {
			registeredMCP[m[1]] = true
		}
	}
	if len(registeredMCP) < 15 {
		t.Fatalf("parsed unexpectedly few MCP tools (%d)", len(registeredMCP))
	}

	// 3. Scan README.md, AGENTS.md, and .agents/skills/*/SKILL.md.
	docPaths := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "AGENTS.md"),
	}
	skillFiles, err := filepath.Glob(filepath.Join(root, ".agents", "skills", "*", "SKILL.md"))
	if err != nil || len(skillFiles) == 0 {
		t.Fatalf("glob .agents/skills/*/SKILL.md: %v", err)
	}
	docPaths = append(docPaths, skillFiles...)

	placeholderToks := map[string]bool{
		"<cmd>": true, "<command>": true, "<subcommand>": true,
		"<pr>": true, "<pr-ref>": true, "<path>": true, "<id>": true,
	}
	cmdInvokeRe := regexp.MustCompile(`\bslophound\s+([^\s` + "`" + `",;|)]+)`)
	mcpInvokeRe := regexp.MustCompile("`((?:slophound_|memory_)[a-z0-9_]+|context_compile|run_compressed)`")

	for _, full := range docPaths {
		raw, rErr := os.ReadFile(full)
		if rErr != nil {
			t.Fatalf("read %s: %v", full, rErr)
		}
		rel, _ := filepath.Rel(root, full)
		rel = filepath.ToSlash(rel)
		text := string(raw)

		for _, m := range cmdInvokeRe.FindAllStringSubmatch(text, -1) {
			tok := strings.TrimSuffix(m[1], ":")
			if tok == "" || strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "[") || placeholderToks[tok] {
				continue
			}
			if strings.HasPrefix(tok, "<") && strings.HasSuffix(tok, ">") {
				continue
			}
			if !registeredCmds[tok] {
				t.Errorf("%s documents unknown CLI subcommand `slophound %s`", rel, tok)
			}
		}

		for _, m := range mcpInvokeRe.FindAllStringSubmatch(text, -1) {
			tool := m[1]
			if !registeredMCP[tool] {
				t.Errorf("%s documents unknown MCP tool `%s`", rel, tool)
			}
		}
	}
}
