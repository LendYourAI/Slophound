package memory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initGitTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-q")
	runGitTest(t, dir, "config", "user.name", "Slophound Test")
	runGitTest(t, dir, "config", "user.email", "test@slophound.local")
	writeTestFile(t, dir, "internal/db/pool.go", "package db\nfunc Connect() {}\n")
	writeTestFile(t, dir, "internal/api/handler.go", "package api\nfunc Handle() {}\n")
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-q", "-m", "chore: initial commit")
	return dir
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseFormatAndValidateCard(t *testing.T) {
	raw := `---
id: mem-pgbouncer-tx-pooling
title: Avoid named prepared statements behind PgBouncer
kind: invariant # inline comment
paths:
  - "crates/lya-kernel/src/db/**"
  - "migrations/**"
verified_commit: "24f01d7a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e"
evidence: "D-04 / PR #312"
updated_at: "2026-12-15T00:00:00Z"
---
Use transaction pooling without named prepared statements.
`
	card, err := ParseCard(raw, ".slophound/memory/mem-pgbouncer-tx-pooling.md")
	if err != nil {
		t.Fatalf("ParseCard failed: %v", err)
	}
	if issues := ValidateCard(card, raw); len(issues) != 0 {
		t.Fatalf("expected 0 validation issues, got %+v", issues)
	}
	formatted := FormatCard(card)
	reparsed, err := ParseCard(formatted, card.RelPath)
	if err != nil {
		t.Fatalf("reparse failed: %v", err)
	}
	if reparsed.Title != card.Title || len(reparsed.Paths) != 2 || reparsed.Body != card.Body {
		t.Fatalf("round-trip mismatch: %+v vs %+v", reparsed, card)
	}

	// Flow-list paths also parse cleanly.
	flowRaw := "---\nid: mem-flow\ntitle: Flow paths\nkind: gotcha\npaths: [\"internal/**\", \"cmd/**\"]\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nKeep it clean.\n"
	flowCard, err := ParseCard(flowRaw, ".slophound/memory/mem-flow.md")
	if err != nil {
		t.Fatalf("ParseCard flow failed: %v", err)
	}
	if len(flowCard.Paths) != 2 || flowCard.Paths[0] != "internal/**" {
		t.Fatalf("unexpected flow paths: %+v", flowCard.Paths)
	}
}

func TestValidateRejectsControlCharsTraversalOversizedGlobalAndSecrets(t *testing.T) {
	badSecret := "ghp_" + "ExampleTokenValue1234567890"
	cases := []struct {
		name     string
		card     Card
		wantRule string
	}{
		{
			name: "control char in body",
			card: Card{
				ID: "mem-ctrl", Title: "Ctrl", Kind: KindGotcha,
				Paths: []string{"internal/**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: "bad\x07bell",
			},
			wantRule: "memory-schema",
		},
		{
			name: "path traversal",
			card: Card{
				ID: "mem-trav", Title: "Trav", Kind: KindGotcha,
				Paths: []string{"../outside/**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: "rule",
			},
			wantRule: "memory-glob",
		},
		{
			name: "leading slash",
			card: Card{
				ID: "mem-abs", Title: "Abs", Kind: KindGotcha,
				Paths: []string{"/etc/**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: "rule",
			},
			wantRule: "memory-glob",
		},
		{
			name: "global wildcard on non-invariant",
			card: Card{
				ID: "mem-global-gotcha", Title: "Global gotcha", Kind: KindGotcha,
				Paths: []string{"**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: "rule",
			},
			wantRule: "memory-glob",
		},
		{
			name: "oversized body",
			card: Card{
				ID: "mem-big", Title: "Big", Kind: KindDecision,
				Paths: []string{"internal/**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: strings.Repeat("a", MaxBodyChars+1),
			},
			wantRule: "memory-size",
		},
		{
			name: "oversized title",
			card: Card{
				ID: "mem-big-title", Title: strings.Repeat("t", MaxTitleChars+1), Kind: KindDecision,
				Paths: []string{"internal/**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: "ok",
			},
			wantRule: "memory-size",
		},
		{
			name: "secret leak",
			card: Card{
				ID: "mem-sec", Title: "Secret", Kind: KindGotcha,
				Paths: []string{"internal/**"}, UpdatedAt: "2026-12-15T00:00:00Z",
				Body: "use token " + badSecret,
			},
			wantRule: "memory-secret",
		},
	}

	for _, tc := range cases {
		issues := ValidateCard(tc.card, "")
		found := false
		for _, iss := range issues {
			if iss.RuleID == tc.wantRule {
				found = true
			}
			if strings.Contains(iss.Message, badSecret) {
				t.Fatalf("%s: secret value leaked into validation message", tc.name)
			}
		}
		if !found {
			t.Fatalf("%s: expected rule %s, got %+v", tc.name, tc.wantRule, issues)
		}
	}
}

func TestStalenessVerifyPruneAndDuplicateRejection(t *testing.T) {
	repo := initGitTestRepo(t)
	now := func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	runner := board.ExecRunner{}

	c1, err := Propose(repo, runner, now, ProposeRequest{
		Title:    "Keep connection pool bounded",
		Kind:     KindInvariant,
		Paths:    []string{"internal/db/**"},
		Evidence: "D-04",
		Body:     "Always cap max open connections to prevent exhaustion.",
	})
	if err != nil {
		t.Fatalf("Propose c1 failed: %v", err)
	}
	if len(c1.VerifiedCommit) != 40 {
		t.Fatalf("expected 40-char verified_commit, got %q", c1.VerifiedCommit)
	}

	// Duplicate similarity rejection.
	if _, dupErr := Propose(repo, runner, now, ProposeRequest{
		ID:    "mem-pool-dup",
		Title: "Keep connection pool bounded",
		Kind:  KindInvariant,
		Paths: []string{"internal/db/**"},
		Body:  "Always cap max open connections to prevent exhaustion.",
	}); dupErr == nil {
		t.Fatalf("expected near-duplicate memory card to be rejected")
	}

	// Global invariant + API gotcha.
	if _, err := Propose(repo, runner, now, ProposeRequest{
		ID:    "mem-global-stdlib",
		Title: "Zero third-party Go dependencies",
		Kind:  KindInvariant,
		Paths: []string{"**"},
		Body:  "Keep go.mod stdlib-only.",
	}); err != nil {
		t.Fatalf("Propose global invariant failed: %v", err)
	}
	if _, err := Propose(repo, runner, now, ProposeRequest{
		ID:    "mem-api-timeout",
		Title: "Always pass request context",
		Kind:  KindGotcha,
		Paths: []string{"internal/api/**"},
		Body:  "Propagate r.Context() to downstream calls.",
	}); err != nil {
		t.Fatalf("Propose api gotcha failed: %v", err)
	}

	// Modify internal/db/pool.go and commit -> c1 becomes stale, api card stays fresh.
	writeTestFile(t, repo, "internal/db/pool.go", "package db\nfunc Connect() { /* updated */ }\n")
	runGitTest(t, repo, "add", "internal/db/pool.go")
	runGitTest(t, repo, "commit", "-q", "-m", "feat: update pool")

	cards, err := LoadAll(repo)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	cards, err = DetectStaleness(repo, runner, cards)
	if err != nil {
		t.Fatalf("DetectStaleness: %v", err)
	}

	var dbCard, apiCard Card
	for _, c := range cards {
		if c.ID == c1.ID {
			dbCard = c
		}
		if c.ID == "mem-api-timeout" {
			apiCard = c
		}
	}
	if !dbCard.Stale || len(dbCard.StaleFiles) != 1 || dbCard.StaleFiles[0] != "internal/db/pool.go" {
		t.Fatalf("expected db card stale on internal/db/pool.go, got %+v", dbCard)
	}
	if apiCard.Stale {
		t.Fatalf("expected api card fresh, got stale: %+v", apiCard)
	}

	// ForPaths returns global invariant + db card, sorted by kind then id, respecting token budget.
	res, err := ForPaths(cards, []string{"internal/db/**"}, "", 1500)
	if err != nil {
		t.Fatalf("ForPaths: %v", err)
	}
	if len(res.Cards) != 2 || res.Cards[0].ID != "mem-global-stdlib" || res.Cards[1].ID != c1.ID {
		t.Fatalf("unexpected ForPaths cards: %+v", res.Cards)
	}
	tight, err := ForPaths(cards, []string{"internal/db/**"}, "", 35)
	if err != nil {
		t.Fatalf("ForPaths tight: %v", err)
	}
	if tight.OmittedCount == 0 {
		t.Fatalf("expected omitted_count > 0 under tight token budget")
	}

	// Verify refreshes verified_commit and clears staleness.
	verified, err := Verify(repo, runner, now, c1.ID)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if verified.Stale || verified.VerifiedCommit == c1.VerifiedCommit {
		t.Fatalf("expected verified card refreshed to new HEAD, got %+v", verified)
	}

	// Make it stale again and test PruneStale dry-run + delete.
	writeTestFile(t, repo, "internal/db/pool.go", "package db\nfunc Connect() { /* v3 */ }\n")
	runGitTest(t, repo, "add", "internal/db/pool.go")
	runGitTest(t, repo, "commit", "-q", "-m", "feat: v3")

	dryStale, err := PruneStale(repo, runner, true)
	if err != nil || len(dryStale) < 1 {
		t.Fatalf("expected stale cards in dry-run prune, got %d err=%v", len(dryStale), err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".slophound/memory", c1.ID+".md")); err != nil {
		t.Fatalf("dry-run must not delete card: %v", err)
	}
	pruned, err := PruneStale(repo, runner, false)
	if err != nil || len(pruned) != len(dryStale) {
		t.Fatalf("prune failed: %d err=%v", len(pruned), err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".slophound/memory", c1.ID+".md")); !os.IsNotExist(err) {
		t.Fatalf("expected pruned card to be deleted")
	}
}

func TestSyncAgentDocsIdempotencyAndConfinement(t *testing.T) {
	repo := initGitTestRepo(t)
	runner := board.ExecRunner{}
	writeTestFile(t, repo, "AGENTS.md", "# AGENTS.md\n\nCustom rule: never skip tests.\n")
	writeTestFile(t, repo, "CLAUDE.md", "@AGENTS.md\n")

	if _, err := Propose(repo, runner, nil, ProposeRequest{
		ID:    "mem-global-rule",
		Title: "Keep deterministic builds",
		Kind:  KindInvariant,
		Paths: []string{"**"},
		Body:  "All outputs must be sorted.",
	}); err != nil {
		t.Fatal(err)
	}

	res1, err := SyncAgentDocs(repo, runner, 350)
	if err != nil {
		t.Fatalf("SyncAgentDocs 1: %v", err)
	}
	if len(res1.UpdatedFiles) != 1 || res1.UpdatedFiles[0] != "AGENTS.md" || len(res1.SkippedFiles) != 1 {
		t.Fatalf("unexpected sync result: %+v", res1)
	}

	after1, _ := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if !strings.Contains(string(after1), "Custom rule: never skip tests.") ||
		!strings.Contains(string(after1), MemoryMarkerBegin) ||
		!strings.Contains(string(after1), "mem-global-rule") {
		t.Fatalf("AGENTS.md missing custom or managed memory content:\n%s", string(after1))
	}

	if _, err := SyncAgentDocs(repo, runner, 350); err != nil {
		t.Fatalf("SyncAgentDocs 2: %v", err)
	}
	after2, _ := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if string(after1) != string(after2) {
		t.Fatalf("SyncAgentDocs not idempotent")
	}
	if strings.Count(string(after2), MemoryMarkerBegin) != 1 {
		t.Fatalf("duplicate managed markers written")
	}

	// Reject '..' in card id and enforce global invariant budget in Propose.
	if _, err := Propose(repo, runner, nil, ProposeRequest{
		ID: "mem..bad", Title: "Bad ID", Kind: KindGotcha, Paths: []string{"internal/**"}, Body: "bad id",
	}); err == nil {
		t.Fatalf("expected error for '..' inside card id")
	}
	if _, err := Propose(repo, runner, nil, ProposeRequest{
		ID: "mem-global-huge", Title: "Huge global invariant", Kind: KindInvariant,
		Paths: []string{"**"}, Body: strings.Repeat("x", MaxBodyChars),
	}); err != nil {
		t.Fatalf("first large global card unexpected error: %v", err)
	}
	if _, err := Propose(repo, runner, nil, ProposeRequest{
		ID: "mem-global-overbudget", Title: "Overflow global invariant", Kind: KindInvariant,
		Paths: []string{"**"}, Body: strings.Repeat("y", MaxBodyChars),
	}); err == nil || !strings.Contains(err.Error(), "memory-size") {
		t.Fatalf("expected memory-size global budget error from Propose, got %v", err)
	}

	// Symlink confinement tests across AGENTS.md, CLAUDE.md, .slophound/memory/<id>.md, and .slophound/memory/.
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "escape.md")
	_ = os.WriteFile(outsideFile, []byte("---\nid: escape\ntitle: Escape\nkind: gotcha\npaths:\n  - \"internal/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nhi\n"), 0o644)

	cardLink := filepath.Join(repo, ".slophound", "memory", "mem-link.md")
	if err := os.Symlink(outsideFile, cardLink); err == nil {
		if _, loadErr := LoadAll(repo); loadErr == nil {
			t.Fatalf("expected LoadAll to reject symlinked memory card")
		}
		issues, valErr := ValidateRepo(repo)
		if valErr != nil || len(issues) == 0 {
			t.Fatalf("expected ValidateRepo to report symlinked memory card, issues=%+v err=%v", issues, valErr)
		}
		_ = os.Remove(cardLink)
	}

	agentsPath := filepath.Join(repo, "AGENTS.md")
	_ = os.Remove(agentsPath)
	if err := os.Symlink(outsideFile, agentsPath); err == nil {
		if _, syncErr := SyncAgentDocs(repo, runner, 350); syncErr == nil {
			t.Fatalf("expected SyncAgentDocs to refuse symlinked AGENTS.md")
		}
		_ = os.Remove(agentsPath)
	}
	writeTestFile(t, repo, "AGENTS.md", "# AGENTS.md\n")
	claudePath := filepath.Join(repo, "CLAUDE.md")
	_ = os.Remove(claudePath)
	if err := os.Symlink(outsideFile, claudePath); err == nil {
		if _, syncErr := SyncAgentDocs(repo, runner, 350); syncErr == nil {
			t.Fatalf("expected SyncAgentDocs to refuse symlinked CLAUDE.md")
		}
		_ = os.Remove(claudePath)
	}

	memDir := filepath.Join(repo, ".slophound", "memory")
	_ = os.RemoveAll(memDir)
	if err := os.Symlink(outside, memDir); err == nil {
		if _, loadErr := LoadAll(repo); loadErr == nil {
			t.Fatalf("expected LoadAll to refuse symlinked .slophound/memory directory")
		}
		_ = os.Remove(memDir)
	}

	slopDir := filepath.Join(repo, ".slophound")
	_ = os.RemoveAll(slopDir)
	if err := os.Symlink(outside, slopDir); err == nil {
		if _, loadErr := LoadAll(repo); loadErr == nil {
			t.Fatalf("expected LoadAll to refuse symlinked .slophound directory")
		}
		_ = os.Remove(slopDir)
	}
}
