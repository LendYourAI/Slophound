package syncer

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/hooks"
)

func TestAutoInitSmartDetectionAndMarkers(t *testing.T) {
	// 1. Clean repo installs Universal Core ONLY (zero unwanted IDE dotfiles).
	clean := filepath.Join(t.TempDir(), "clean")
	_ = os.MkdirAll(clean, 0o755)
	var out, errBuf bytes.Buffer
	if rc := RunInit([]string{"--no-labels", clean}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init clean rc=%d err=%s", rc, errBuf.String())
	}
	for _, want := range []string{"AGENTS.md", ".agents/skills/task-board-claim/SKILL.md", ".agents/personas/spec-architect.md", ".slophound.json"} {
		if _, err := os.Stat(filepath.Join(clean, filepath.FromSlash(want))); err != nil {
			t.Fatalf("clean repo missing %s: %v", want, err)
		}
	}
	for _, unwanted := range []string{".claude", "CLAUDE.md", ".cursor", ".windsurf", ".clinerules", ".roo", ".kilocode", ".continue", ".junie", ".aider.conf.yml", "GEMINI.md", ".vscode", ".gemini"} {
		if _, err := os.Stat(filepath.Join(clean, filepath.FromSlash(unwanted))); !os.IsNotExist(err) {
			t.Fatalf("clean repo should not have %s under --agents auto", unwanted)
		}
	}

	// 2. Repo with .windsurf/, .gemini/, .vscode/, .roo/, .continue/, .idea/, and .aider.conf.yml
	// auto-detects ONLY matching adapters and merges configs non-destructively.
	mixed := filepath.Join(t.TempDir(), "mixed")
	for _, dir := range []string{".windsurf", ".gemini", ".vscode", ".roo", ".continue", ".idea"} {
		_ = os.MkdirAll(filepath.Join(mixed, dir), 0o755)
	}
	_ = os.WriteFile(filepath.Join(mixed, ".vscode", "mcp.json"), []byte(`{"servers":{"other":{"command":"other"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(mixed, ".gemini", "settings.json"), []byte(`{"theme":"dark","mcpServers":{"other":{"command":"g"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(mixed, ".aider.conf.yml"), []byte("model: sonnet\nread:\n  - CONVENTIONS.md\n"), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunInit([]string{"--no-labels", mixed}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init mixed rc=%d err=%s", rc, errBuf.String())
	}

	for _, want := range []string{
		"AGENTS.md",
		".windsurf/rules/slophound.md",
		".github/copilot-instructions.md",
		".vscode/mcp.json",
		"GEMINI.md",
		".gemini/settings.json",
		".roo/rules/slophound.md",
		".continue/rules/slophound.md",
		".junie/guidelines.md",
		".aider.conf.yml",
	} {
		if _, err := os.Stat(filepath.Join(mixed, filepath.FromSlash(want))); err != nil {
			t.Fatalf("mixed repo missing %s: %v", want, err)
		}
	}
	for _, absent := range []string{".claude", "CLAUDE.md", ".cursor", ".clinerules", ".kilocode"} {
		if _, err := os.Stat(filepath.Join(mixed, filepath.FromSlash(absent))); !os.IsNotExist(err) {
			t.Fatalf("mixed repo should not create %s when its marker was absent", absent)
		}
	}

	vscodeRaw, _ := os.ReadFile(filepath.Join(mixed, ".vscode", "mcp.json"))
	if !strings.Contains(string(vscodeRaw), `"other"`) || !strings.Contains(string(vscodeRaw), `"slophound"`) {
		t.Fatalf("unexpected .vscode/mcp.json:\n%s", string(vscodeRaw))
	}
	geminiRaw, _ := os.ReadFile(filepath.Join(mixed, ".gemini", "settings.json"))
	if !strings.Contains(string(geminiRaw), `"dark"`) || !strings.Contains(string(geminiRaw), `"other"`) || !strings.Contains(string(geminiRaw), `"slophound"`) {
		t.Fatalf("unexpected .gemini/settings.json:\n%s", string(geminiRaw))
	}
	aiderRaw, _ := os.ReadFile(filepath.Join(mixed, ".aider.conf.yml"))
	if !strings.Contains(string(aiderRaw), "model: sonnet") || !strings.Contains(string(aiderRaw), "CONVENTIONS.md") || !strings.Contains(string(aiderRaw), "AGENTS.md") {
		t.Fatalf("unexpected .aider.conf.yml:\n%s", string(aiderRaw))
	}

	// 3. AGENTS.md supports both <!-- slophound:begin --> and <!-- slophound:start -->.
	startRepo := filepath.Join(t.TempDir(), "start-marker")
	_ = os.MkdirAll(startRepo, 0o755)
	_ = os.WriteFile(filepath.Join(startRepo, "AGENTS.md"), []byte("# Repo\nUser rule.\n\n<!-- slophound:start -->\nold block\n<!-- slophound:end -->\n"), 0o644)
	if rc := RunInit([]string{"--no-labels", "--force", startRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init --force start marker rc=%d err=%s", rc, errBuf.String())
	}
	updatedAgents, _ := os.ReadFile(filepath.Join(startRepo, "AGENTS.md"))
	if !strings.Contains(string(updatedAgents), "User rule.") || strings.Contains(string(updatedAgents), "old block") || strings.Contains(string(updatedAgents), "<!-- slophound:start -->") {
		t.Fatalf("expected <!-- slophound:start --> block replaced cleanly:\n%s", string(updatedAgents))
	}
}

func TestDeinitAndPurgeRoundTrip(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "roundtrip")
	_ = os.MkdirAll(filepath.Join(repo, "src"), 0o755)
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}

	// Pre-existing user files, git hook, AGENTS.md prose, custom skill, custom claude agent,
	// .aider.conf.yml, and pre-existing JSON configs.
	_ = os.WriteFile(filepath.Join(repo, "src", "app.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# Team Rules\nKeep tests fast.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".git", "hooks", "pre-commit"), []byte("#!/bin/sh\necho user-pre-commit\n"), 0o755)
	_ = os.MkdirAll(filepath.Join(repo, ".agents", "skills", "my-custom"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".agents", "skills", "my-custom", "SKILL.md"), []byte("# my custom skill\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repo, ".claude", "agents"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".claude", "agents", "my-agent.md"), []byte("# custom claude agent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".claude", "settings.json"), []byte(`{"permissions":{"allow":["Read"]},"hooks":{"Notification":[{"hooks":[{"type":"command","command":"echo notify"}]}]}}`), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(`{"mcpServers":{"other":{"command":"other-mcp"}}}`), 0o644)
	_ = os.MkdirAll(filepath.Join(repo, ".vscode"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".vscode", "mcp.json"), []byte(`{"servers":{"other-vs":{"command":"vs"}}}`), 0o644)
	_ = os.MkdirAll(filepath.Join(repo, ".gemini"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".gemini", "settings.json"), []byte(`{"theme":"dark","mcpServers":{"other-gem":{"command":"gem"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".aider.conf.yml"), []byte("model: opus\nread: [CONVENTIONS.md]\n"), 0o644)

	var out, errBuf bytes.Buffer
	if rc := RunInit([]string{"--no-labels", "--agents", "all", repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init --agents all rc=%d err=%s", rc, errBuf.String())
	}
	if rc := RunSync([]string{repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("sync rc=%d err=%s", rc, errBuf.String())
	}
	if rc := hooks.RunCLI([]string{"hook-ignored-subcmd"}, &out, &errBuf); rc != 2 {
		t.Fatalf("expected rc=2")
	}
	if rc := hooks.RunCLI([]string{"install", "--all", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("hook install --all rc=%d err=%s", rc, errBuf.String())
	}

	// Simulate runtime board/task state and modified CODEOWNERS.
	_ = os.MkdirAll(filepath.Join(repo, ".slophound"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".slophound", "board.json"), []byte(`{"version":1,"items":[]}`), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".slophound", "active-task.json"), []byte(`{"issue":51}`), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".github", "CODEOWNERS"), []byte("* @alice\n"), 0o644)

	// Dry-run deinit modifies nothing.
	out.Reset()
	errBuf.Reset()
	if rc := RunDeinit([]string{"--dry-run", repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("deinit --dry-run rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".agents", ".slophound-manifest.json")); err != nil {
		t.Fatalf("deinit --dry-run deleted manifest: %v", err)
	}

	// Default deinit removes Slophound artifacts while preserving .slophound.json, board.json, modified CODEOWNERS, and user content.
	out.Reset()
	errBuf.Reset()
	if rc := RunDeinit([]string{repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("deinit rc=%d err=%s", rc, errBuf.String())
	}

	for _, removed := range []string{
		".cursor/rules/slophound.mdc",
		".cursor/mcp.json",
		".windsurf/rules/slophound.md",
		".clinerules/slophound.md",
		".continue/rules/slophound.md",
		".junie/guidelines.md",
		".claude/settings.slophound.json",
		".claude/agents/spec-architect.md",
		".github/copilot-instructions.md",
		"CLAUDE.md",
		"GEMINI.md",
		".slophound/active-task.json",
		".agents/.slophound-manifest.json",
		".agents/skills/task-board-claim/SKILL.md",
		".agents/personas/spec-architect.md",
		".git/hooks/pre-push",
	} {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(removed))); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed after deinit", removed)
		}
	}

	for _, preserved := range []string{
		"src/app.go",
		".slophound.json",
		".slophound/board.json",
		".github/CODEOWNERS",
		".agents/skills/my-custom/SKILL.md",
		".claude/agents/my-agent.md",
	} {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(preserved))); err != nil {
			t.Fatalf("expected %s preserved after deinit: %v", preserved, err)
		}
	}

	agentsAfter, _ := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if !strings.Contains(string(agentsAfter), "Keep tests fast.") || strings.Contains(string(agentsAfter), "slophound:") {
		t.Fatalf("unexpected AGENTS.md after deinit:\n%s", string(agentsAfter))
	}
	pcAfter, _ := os.ReadFile(filepath.Join(repo, ".git", "hooks", "pre-commit"))
	if !strings.Contains(string(pcAfter), "user-pre-commit") || strings.Contains(string(pcAfter), "slophound") {
		t.Fatalf("unexpected pre-commit after deinit:\n%s", string(pcAfter))
	}
	aiderAfter, _ := os.ReadFile(filepath.Join(repo, ".aider.conf.yml"))
	if !strings.Contains(string(aiderAfter), "model: opus") || !strings.Contains(string(aiderAfter), "CONVENTIONS.md") || strings.Contains(string(aiderAfter), "AGENTS.md") {
		t.Fatalf("unexpected .aider.conf.yml after deinit:\n%s", string(aiderAfter))
	}

	for _, jsonCheck := range []struct {
		rel  string
		want string
	}{
		{".mcp.json", "other-mcp"},
		{".claude/settings.json", "echo notify"},
		{".vscode/mcp.json", "other-vs"},
		{".gemini/settings.json", "other-gem"},
	} {
		raw, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(jsonCheck.rel)))
		if err != nil {
			t.Fatalf("read %s: %v", jsonCheck.rel, err)
		}
		if !strings.Contains(string(raw), jsonCheck.want) || strings.Contains(string(raw), "slophound") {
			t.Fatalf("unexpected %s after deinit:\n%s", jsonCheck.rel, string(raw))
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("%s invalid JSON: %v", jsonCheck.rel, err)
		}
	}

	// Purge removes .slophound.json, board.json, and modified CODEOWNERS while keeping 100% of user content.
	out.Reset()
	errBuf.Reset()
	if rc := RunDeinit([]string{"--purge", repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("deinit --purge rc=%d err=%s", rc, errBuf.String())
	}
	for _, purged := range []string{".slophound.json", ".slophound/board.json", ".slophound", ".github/CODEOWNERS", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(purged))); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed after deinit --purge", purged)
		}
	}
	for _, userKept := range []string{
		"src/app.go",
		"AGENTS.md",
		".agents/skills/my-custom/SKILL.md",
		".claude/agents/my-agent.md",
		".aider.conf.yml",
		".mcp.json",
		".claude/settings.json",
		".vscode/mcp.json",
		".gemini/settings.json",
	} {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(userKept))); err != nil {
			t.Fatalf("user file %s lost on deinit --purge: %v", userKept, err)
		}
	}
}

func TestSyncPreservesSharedUserRuleFilesAndDeinitRegularClinerules(t *testing.T) {
	// 1. Sync preserves user-customized .github/copilot-instructions.md and .junie/guidelines.md unless --force.
	repo := filepath.Join(t.TempDir(), "shared-rules")
	_ = os.MkdirAll(filepath.Join(repo, ".github"), 0o755)
	_ = os.MkdirAll(filepath.Join(repo, ".junie"), 0o755)
	_ = os.MkdirAll(filepath.Join(repo, ".cursor", "rules"), 0o755)
	customCopilot := "# Custom Copilot Rules\nAlways write docstrings.\n"
	customJunie := "# Custom Junie Guidelines\nKeep modules small.\n"
	_ = os.WriteFile(filepath.Join(repo, ".github", "copilot-instructions.md"), []byte(customCopilot), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".junie", "guidelines.md"), []byte(customJunie), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".cursor", "rules", "slophound.mdc"), []byte("# stale\n"), 0o644)

	var out, errBuf bytes.Buffer
	if rc := RunSync([]string{repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("sync rc=%d err=%s", rc, errBuf.String())
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".github", "copilot-instructions.md")); string(b) != customCopilot {
		t.Fatalf("sync overwrote user .github/copilot-instructions.md without --force:\n%s", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".junie", "guidelines.md")); string(b) != customJunie {
		t.Fatalf("sync overwrote user .junie/guidelines.md without --force:\n%s", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".cursor", "rules", "slophound.mdc")); string(b) == "# stale\n" {
		t.Fatalf("sync did not update dedicated .cursor/rules/slophound.mdc")
	}

	// --force updates shared-name files when requested.
	if rc := RunSync([]string{"--force", repo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("sync --force rc=%d err=%s", rc, errBuf.String())
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".github", "copilot-instructions.md")); string(b) == customCopilot {
		t.Fatalf("sync --force did not update .github/copilot-instructions.md")
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".junie", "guidelines.md")); string(b) == customJunie {
		t.Fatalf("sync --force did not update .junie/guidelines.md")
	}

	// 2. Legacy regular-file .clinerules + .aider.conf.yml `read: # comment` survive init and deinit cleanly.
	clineRepo := filepath.Join(t.TempDir(), "legacy-clinerules")
	_ = os.MkdirAll(clineRepo, 0o755)
	legacyCline := "Always follow local style.\n"
	_ = os.WriteFile(filepath.Join(clineRepo, ".clinerules"), []byte(legacyCline), 0o644)
	_ = os.WriteFile(filepath.Join(clineRepo, ".aider.conf.yml"), []byte("read: # user comment\n  - CONVENTIONS.md\n"), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunInit([]string{"--no-labels", clineRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init with regular .clinerules rc=%d err=%s", rc, errBuf.String())
	}
	aiderAfterInit, _ := os.ReadFile(filepath.Join(clineRepo, ".aider.conf.yml"))
	if !strings.Contains(string(aiderAfterInit), "read: # user comment") ||
		!strings.Contains(string(aiderAfterInit), "- CONVENTIONS.md") ||
		!strings.Contains(string(aiderAfterInit), "- AGENTS.md") {
		t.Fatalf("unexpected .aider.conf.yml with inline comment after init:\n%s", string(aiderAfterInit))
	}

	out.Reset()
	errBuf.Reset()
	if rc := RunDeinit([]string{clineRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("deinit with regular .clinerules rc=%d err=%s", rc, errBuf.String())
	}
	if b, err := os.ReadFile(filepath.Join(clineRepo, ".clinerules")); err != nil || string(b) != legacyCline {
		t.Fatalf("regular .clinerules modified or missing (err=%v):\n%s", err, string(b))
	}
	aiderAfterDeinit, _ := os.ReadFile(filepath.Join(clineRepo, ".aider.conf.yml"))
	if !strings.Contains(string(aiderAfterDeinit), "- CONVENTIONS.md") || strings.Contains(string(aiderAfterDeinit), "AGENTS.md") {
		t.Fatalf("unexpected .aider.conf.yml after deinit:\n%s", string(aiderAfterDeinit))
	}
}
