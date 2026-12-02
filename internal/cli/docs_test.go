package cli

import (
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReadmeBannerAssetsAndPicture(t *testing.T) {
	root := repoRootForDistTests(t)
	readme := readRepoFileForDistTests(t, root, "README.md")

	requiredAssets := []string{
		"docs/assets/banner-dark.png",
		"docs/assets/banner-light.png",
		"docs/assets/slophound-logo.svg",
		"docs/assets/slophound-logo.png",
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

	for _, bannerRel := range []string{"docs/assets/banner-dark.png", "docs/assets/banner-light.png"} {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(bannerRel)))
		if err != nil {
			t.Fatalf("open %s: %v", bannerRel, err)
		}
		cfg, err := png.DecodeConfig(f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("decode PNG %s: %v", bannerRel, err)
		}
		if cfg.Width != 1600 || cfg.Height != 440 {
			t.Fatalf("%s dimensions = %dx%d, want 1600x440", bannerRel, cfg.Width, cfg.Height)
		}
	}

	if !strings.Contains(readme, "<picture>") || !strings.Contains(readme, "</picture>") {
		t.Fatalf("README.md must include a <picture> banner element")
	}
	for _, want := range []string{
		`media="(prefers-color-scheme: dark)"`,
		`srcset="docs/assets/banner-dark.png"`,
		`media="(prefers-color-scheme: light)"`,
		`srcset="docs/assets/banner-light.png"`,
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README.md <picture> block missing %s", want)
		}
	}
}

func TestReadmeStructureCopyBansAndMermaid(t *testing.T) {
	root := repoRootForDistTests(t)
	readme := readRepoFileForDistTests(t, root, "README.md")

	requiredSnippets := []string{
		"Without Slophound",
		"With Slophound",
		"## How It Works",
		"## What `slophound check` Catches in `<50ms`",
		"## Adopt in 60 Seconds",
		"Option A: GitHub Action Only",
		"Option B: Local CLI + Git Hooks",
		"Option C: Paste One Prompt Into Your Coding Agent",
		"## Built-In Language Packs",
		"## Multi-Agent Task Board & Self-Healing Leases",
		"## CLI and Configuration Reference",
		"<details>",
		"LendYourAI",
		"MIT License",
	}
	for _, snippet := range requiredSnippets {
		if !strings.Contains(readme, snippet) {
			t.Fatalf("README.md missing required section/element %q", snippet)
		}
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
		if strings.HasPrefix(trimmed, "flowchart LR") {
			sawFlowchart = true
			if m := unquotedBracketRe.FindString(trimmed); m != "" {
				t.Fatalf("flowchart LR node label with special characters must be double-quoted: %s", m)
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
}

func TestV02DocsConsistency(t *testing.T) {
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

	arch := readRepoFileForDistTests(t, root, "docs/architecture.md")
	for _, want := range []string{"review-pack", "doctor", "hook", "status", "action.yml"} {
		if !strings.Contains(arch, want) {
			t.Fatalf("docs/architecture.md missing v0.2 component %q", want)
		}
	}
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
