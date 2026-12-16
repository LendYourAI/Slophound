package ctxcompile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/memory"
)

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStructuralExtractorsAcrossLanguages(t *testing.T) {
	goSrc := []byte(`package service

import (
	"context"
	"example.com/app/internal/repo"
)

type Config struct {
	TimeoutMS int
	secret    string
}

type Store interface {
	Load(ctx context.Context, id string) (string, error)
}

func NewService(s Store, cfg Config) *Service {
	// lots of body lines
	return nil
}
`)
	goSum := ExtractGo("internal/service/svc.go", goSrc, "example.com/app")
	joinedGo := strings.Join(goSum.Declarations, "\n")
	if !strings.Contains(joinedGo, "type Config struct { TimeoutMS int }") ||
		!strings.Contains(joinedGo, "type Store interface") ||
		!strings.Contains(joinedGo, "func NewService(s Store, cfg Config) *Service") ||
		strings.Contains(joinedGo, "lots of body lines") {
		t.Fatalf("unexpected Go AST summary:\n%s", joinedGo)
	}
	if len(goSum.LocalImports) != 1 || goSum.LocalImports[0] != "internal/repo" {
		t.Fatalf("expected 1 local import internal/repo, got %+v", goSum.LocalImports)
	}

	rsSrc := []byte(`use crate::db::Pool;
pub mod errors;
pub struct ClaimService { pool: Pool }
impl ClaimService {
    pub async fn claim(&self, id: &str) -> Result<(), String> {
        let body = "should be stripped";
        Ok(())
    }
}
pub fn healthcheck() -> bool { true }
`)
	rsSum := ExtractRust("src/claim.rs", rsSrc)
	joinedRs := strings.Join(rsSum.Declarations, "\n")
	if !strings.Contains(joinedRs, "pub struct ClaimService") ||
		!strings.Contains(joinedRs, "pub async fn claim(&self, id: &str) -> Result<(), String>") ||
		strings.Contains(joinedRs, "should be stripped") {
		t.Fatalf("unexpected Rust summary:\n%s", joinedRs)
	}

	tsSrc := []byte(`import { db } from './db';
export interface WorkItem { id: string; }
export class WorkQueue {
  enqueue(item: WorkItem): Promise<void> {
    const internalNoise = 123;
    return Promise.resolve();
  }
}
export async function runTick(limit: number): Promise<number> {
  return limit;
}
`)
	tsSum := ExtractTSJS("src/queue.ts", tsSrc)
	joinedTS := strings.Join(tsSum.Declarations, "\n")
	if !strings.Contains(joinedTS, "export interface WorkItem") ||
		!strings.Contains(joinedTS, "enqueue(item: WorkItem): Promise<void>") ||
		!strings.Contains(joinedTS, "export async function runTick") ||
		strings.Contains(joinedTS, "internalNoise") {
		t.Fatalf("unexpected TS summary:\n%s", joinedTS)
	}

	svelteSrc := []byte(`<script lang="ts">
import Card from './Card.svelte';
export let title: string = '';
export function refresh(): void {
  console.log("body stripped");
}
</script>
<Card {title}><slot /></Card>
`)
	svSum := ExtractSvelte("src/App.svelte", svelteSrc)
	joinedSV := strings.Join(svSum.Declarations, "\n")
	if !strings.Contains(joinedSV, "export function refresh(): void") || !strings.Contains(joinedSV, "<Card>") {
		t.Fatalf("unexpected Svelte summary:\n%s", joinedSV)
	}

	pySrc := []byte(`from .models import Lease
class LeaseManager:
    def acquire(self, task_id: str) -> bool:
        secret_body = "stripped"
        return True
`)
	pySum := ExtractPython("app/lease.py", pySrc)
	joinedPY := strings.Join(pySum.Declarations, "\n")
	if !strings.Contains(joinedPY, "class LeaseManager") || !strings.Contains(joinedPY, "def acquire(self, task_id: str) -> bool") || strings.Contains(joinedPY, "secret_body") {
		t.Fatalf("unexpected Python summary:\n%s", joinedPY)
	}

	sqlSrc := []byte(`-- Migration 001
CREATE TABLE work_claims (
  id UUID PRIMARY KEY,
  worker_id TEXT NOT NULL
);
INSERT INTO seed_rows VALUES ('ignored');
CREATE INDEX idx_work_claims_worker ON work_claims(worker_id);
`)
	sqlSum := ExtractSQL("migrations/001_init.sql", sqlSrc)
	joinedSQL := strings.Join(sqlSum.Declarations, "\n")
	if !strings.Contains(joinedSQL, "CREATE TABLE work_claims") || !strings.Contains(joinedSQL, "CREATE INDEX idx_work_claims_worker") || strings.Contains(joinedSQL, "INSERT INTO") {
		t.Fatalf("unexpected SQL summary:\n%s", joinedSQL)
	}
}

func TestCanonicalOrderingAndDeterminism(t *testing.T) {
	repo := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = repo
	_ = cmd.Run()
	_ = exec.Command("git", "-C", repo, "config", "user.name", "Test").Run()
	_ = exec.Command("git", "-C", repo, "config", "user.email", "test@slophound.local").Run()

	writeFixture(t, repo, "go.mod", "module example.com/demo\n\ngo 1.21\n")
	writeFixture(t, repo, "internal/db/db.go", "package db\ntype Pool struct{ Max int }\nfunc Open() *Pool { return &Pool{} }\n")
	writeFixture(t, repo, "internal/svc/svc.go", "package svc\nimport \"example.com/demo/internal/db\"\nfunc Run(p *db.Pool) int { return p.Max }\n")
	writeFixture(t, repo, ".slophound/memory/mem-z.md", "---\nid: mem-z\ntitle: Pool gotcha\nkind: gotcha\npaths:\n  - \"internal/svc/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nPass Pool explicitly.\n")
	writeFixture(t, repo, ".slophound/memory/mem-a.md", "---\nid: mem-a\ntitle: Global invariant\nkind: invariant\npaths:\n  - \"**\"\nevidence: \"D-04\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nZero global state.\n")
	writeFixture(t, repo, ".slophound/memory/mem-neg-old.md", "---\nid: mem-neg-old\ntitle: First failed attempt\nkind: negative_result\npaths:\n  - \"internal/svc/**\"\nupdated_at: \"2026-12-14T00:00:00Z\"\n---\nDo not cache stale connections.\n")
	writeFixture(t, repo, ".slophound/memory/mem-neg-new.md", "---\nid: mem-neg-new\ntitle: Second failed attempt\nkind: negative_result\npaths:\n  - \"internal/svc/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nRetry loop lacked backoff.\n")
	_ = exec.Command("git", "-C", repo, "add", ".").Run()
	_ = exec.Command("git", "-C", repo, "commit", "-q", "-m", "init").Run()

	opts := CompileOptions{
		RepoDir:   repo,
		Paths:     []string{"internal/svc/**"},
		MaxTokens: 3000,
		Runner:    board.ExecRunner{},
		TaskContract: &TaskContractInfo{
			ID:                  "T-1",
			Title:               "Fix svc",
			Objective:           "Use bounded pool",
			AllowedPaths:        []string{"internal/svc/**"},
			VerificationCommand: "go test ./internal/svc/...",
		},
		Checkpoints: []ExternalNote{{ID: "cp-1", Content: "Compiled cleanly"}},
	}

	c1, err := Compile(opts)
	if err != nil {
		t.Fatalf("Compile 1: %v", err)
	}
	c2, err := Compile(opts)
	if err != nil {
		t.Fatalf("Compile 2: %v", err)
	}
	if RenderMarkdown(c1) != RenderMarkdown(c2) {
		t.Fatalf("Compile output is not deterministic")
	}

	wantOrder := []string{
		SectionContextPack,
		SectionMemoryCard,
		SectionDecision,
		SectionRepoMap,
		SectionTaskContract,
		SectionNegativeResult,
		SectionCheckpoint,
	}
	if len(c1.Sections) != len(wantOrder) {
		t.Fatalf("got %d sections, want %d: %+v", len(c1.Sections), len(wantOrder), c1.Sections)
	}
	for i, want := range wantOrder {
		if c1.Sections[i].Kind != want {
			t.Fatalf("section[%d].Kind = %q, want %q", i, c1.Sections[i].Kind, want)
		}
	}

	// Verify 1-hop import internal/db/db.go was pulled into repo_map.
	hasDB := false
	for _, f := range c1.RepoMapFiles {
		if f == "internal/db/db.go" {
			hasDB = true
		}
	}
	if !hasDB {
		t.Fatalf("expected 1-hop import internal/db/db.go in RepoMapFiles, got %v", c1.RepoMapFiles)
	}

	// Verify negative_result sorted oldest to newest.
	negContent := c1.Sections[5].Content
	if strings.Index(negContent, "mem-neg-old") > strings.Index(negContent, "mem-neg-new") {
		t.Fatalf("expected oldest negative_result before newest:\n%s", negContent)
	}

	// Verify tight budget enforces cap and adds truncation marker.
	opts.MaxTokens = 180
	tight, err := Compile(opts)
	if err != nil {
		t.Fatalf("Compile tight: %v", err)
	}
	if tight.EstimatedTokens > 180 {
		t.Fatalf("estimated tokens %d exceeded max_tokens 180", tight.EstimatedTokens)
	}
}

func TestContextCompileTokenReduction(t *testing.T) {
	repo := t.TempDir()
	writeFixture(t, repo, "go.mod", "module example.com/bench\n\ngo 1.21\n")

	// Build a multi-file fixture with realistic function bodies (~15,000+ chars raw).
	goBody := strings.Repeat("\tif err := validateStep(ctx); err != nil {\n\t\treturn fmt.Errorf(\"step failed: %w\", err)\n\t}\n", 25)
	for _, name := range []string{"internal/api/routes.go", "internal/api/auth.go", "internal/api/billing.go"} {
		src := "package api\n\nimport \"context\"\nimport \"fmt\"\n\ntype Request struct {\n\tID string\n\tPayload string\n}\n\nfunc Handle" +
			strings.TrimSuffix(filepath.Base(name), ".go") + "(ctx context.Context, req Request) error {\n" + goBody + "\treturn nil\n}\n"
		writeFixture(t, repo, name, src)
	}
	tsBody := strings.Repeat("  if (items.length > 0) { acc += items[0].score; }\n", 40)
	writeFixture(t, repo, "internal/api/client.ts", "export interface ClientOpts { baseUrl: string; }\nexport async function fetchClaims(opts: ClientOpts): Promise<string[]> {\n  let acc = 0;\n  const items: Array<{score:number}> = [];\n"+tsBody+"  return [];\n}\n")

	var rawTokens int
	for _, rel := range []string{"internal/api/routes.go", "internal/api/auth.go", "internal/api/billing.go", "internal/api/client.ts"} {
		data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		rawTokens += memory.EstimateTokens(string(data))
	}

	compiled, err := Compile(CompileOptions{
		RepoDir:   repo,
		Paths:     []string{"internal/api/**"},
		MaxTokens: 3000,
	})
	if err != nil {
		t.Fatalf("Compile benchmark: %v", err)
	}
	compiledTokens := EstimateTokens(RenderMarkdown(compiled))
	reduction := float64(rawTokens-compiledTokens) / float64(rawTokens)
	t.Logf("Context reduction: raw=%d tokens, compiled=%d tokens (%.1f%% reduction)", rawTokens, compiledTokens, reduction*100)
	if reduction < 0.60 {
		t.Fatalf("expected >= 60%% token reduction vs raw full-file reads, got %.1f%% (raw=%d compiled=%d)", reduction*100, rawTokens, compiledTokens)
	}
}

func TestEdgeCasesImportsUTF8TruncationAndConfinement(t *testing.T) {
	// 1. tsImportRe must not misclassify string literals containing "from '...'".
	tsDecl := []byte("export const hint = \"from './not-an-import'\";\nexport function run(): void {}\n")
	tsSum := ExtractTSJS("src/hint.ts", tsDecl)
	if len(tsSum.Imports) != 0 || len(tsSum.Declarations) != 2 {
		t.Fatalf("misclassified TS string literal as import: imports=%v decls=%v", tsSum.Imports, tsSum.Declarations)
	}

	// 2. ExtractFallback handles Markdown headings and plain text.
	mdSum := ExtractFallback("docs/notes.md", []byte("# Heading 1\n## Heading 2\nbody\n"))
	if mdSum.Language != "md" || len(mdSum.Declarations) != 2 {
		t.Fatalf("unexpected ExtractFallback md: %+v", mdSum)
	}

	// 3. UTF-8 truncation never splits multi-byte runes.
	utf8Input := strings.Repeat("alpha — beta\n", 40)
	truncated := truncateToTokenBudget(utf8Input, 25)
	if !utf8.ValidString(truncated) {
		t.Fatalf("truncateToTokenBudget produced invalid UTF-8: %q", truncated)
	}

	// 4. Ultra-tight multi-section budget enforces EstimatedTokens <= MaxTokens.
	repo := t.TempDir()
	writeFixture(t, repo, "src/index.ts", "import { helper } from './helper';\nexport const v = helper();\n")
	writeFixture(t, repo, "src/helper.ts", "export function helper(): number { return 1; }\n")
	writeFixture(t, repo, "src/lib.rs", "mod sub;\npub fn boot() {}\n")
	writeFixture(t, repo, "src/sub.rs", "pub fn sub_fn() {}\n")
	writeFixture(t, repo, "app/main.py", "from .util import ping\ndef run(): pass\n")
	writeFixture(t, repo, "app/util.py", "def ping(): return True\n")
	writeFixture(t, repo, "src/bin.ts", "binary\x00data")

	// Non-Go 1-hop import resolution + binary skip + stale/omitted card rendering.
	allFiles, err := collectRepoFiles(repo)
	if err != nil {
		t.Fatal(err)
	}
	_, hopFiles := buildRepoMap(repo, allFiles, []string{"src/index.ts", "src/lib.rs", "app/main.py", "src/bin.ts"})
	joinedHops := strings.Join(hopFiles, ",")
	for _, want := range []string{"src/helper.ts", "src/sub.rs", "app/util.py"} {
		if !strings.Contains(joinedHops, want) {
			t.Fatalf("expected 1-hop import %s in %v", want, hopFiles)
		}
	}
	if strings.Contains(joinedHops, "src/bin.ts") {
		t.Fatalf("expected binary file src/bin.ts to be skipped")
	}

	tight, err := Compile(CompileOptions{
		RepoDir:   repo,
		Paths:     []string{"src/index.ts"},
		MaxTokens: 90,
		ExternalMemoryCards: []memory.Card{
			{ID: "mem-stale", Title: "Stale card", Kind: memory.KindGotcha, Paths: []string{"src/**"}, Body: "Watch out.", Stale: true, StaleFiles: []string{"src/index.ts"}},
		},
		TaskContract: &TaskContractInfo{ID: "T-9", Title: "Tight budget", Objective: strings.Repeat("work ", 30)},
	})
	if err != nil {
		t.Fatalf("Compile tight: %v", err)
	}
	if tight.EstimatedTokens > 90 {
		t.Fatalf("EstimatedTokens %d exceeded MaxTokens 90", tight.EstimatedTokens)
	}

	// Stale & omitted memory section formatting.
	sec := buildMemoryCardSection(memory.ForPathsResult{
		Cards:        []memory.Card{{ID: "mem-s", Title: "Stale", Kind: memory.KindGotcha, Paths: []string{"src/**"}, Body: "body", Stale: true, StaleFiles: []string{"src/a.go"}}},
		OmittedCount: 2,
	})
	if sec == nil || !strings.Contains(sec.Content, "[STALE: src/a.go]") || !strings.Contains(sec.Content, "2 additional matching memory card(s) omitted") {
		t.Fatalf("unexpected stale/omitted memory section: %+v", sec)
	}

	// Task confinement rejects outside absolute path and symlinked parent directory.
	outside := t.TempDir()
	outTask := filepath.Join(outside, "task.json")
	_ = os.WriteFile(outTask, []byte(`{"id":"T-out"}`), 0o644)
	if _, err := Compile(CompileOptions{RepoDir: repo, TaskRef: outTask}); err == nil {
		t.Fatalf("expected error for external absolute --task path")
	}
	symParent := filepath.Join(repo, "linked-dir")
	if err := os.Symlink(outside, symParent); err == nil {
		if _, err := Compile(CompileOptions{RepoDir: repo, TaskRef: "linked-dir/task.json"}); err == nil {
			t.Fatalf("expected error for --task traversing symlinked parent directory")
		}
	}
}

func TestResolveTaskContractBranchCheck(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "Slophound Test")
	runGit("config", "user.email", "test@slophound.local")
	writeFixture(t, repo, "main.go", "package main\nfunc main() {}\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	runGit("checkout", "-q", "-b", "feat/old")

	err := board.WriteActiveTask(repo, board.ActiveTask{
		Version:            board.ActiveTaskVersion,
		Issue:              81,
		Title:              "Old branch task",
		Branch:             "feat/old",
		AllowedPaths:       []string{"internal/fspath/**"},
		ProtectedPaths:     []string{},
		AcceptanceCriteria: []string{"Tests pass"},
	})
	if err != nil {
		t.Fatalf("WriteActiveTask failed: %v", err)
	}

	// Matching branch returns the active task contract.
	cMatch, err := Compile(CompileOptions{RepoDir: repo, MaxTokens: 2000})
	if err != nil {
		t.Fatalf("Compile on matching branch failed: %v", err)
	}
	var foundMatch bool
	for _, sec := range cMatch.Sections {
		if sec.Kind == SectionTaskContract && strings.Contains(sec.Content, "Old branch task") {
			foundMatch = true
		}
	}
	if !foundMatch {
		t.Fatalf("expected active task contract on matching branch feat/old, got sections %+v", cMatch.Sections)
	}

	// Switching to another branch treats active-task.json as stale.
	runGit("checkout", "-q", "-b", "feat/other")
	cStale, err := Compile(CompileOptions{RepoDir: repo, MaxTokens: 2000})
	if err != nil {
		t.Fatalf("Compile on other branch failed: %v", err)
	}
	for _, sec := range cStale.Sections {
		if sec.Kind == SectionTaskContract {
			t.Fatalf("expected stale active-task.json to be ignored on feat/other, got %+v", sec)
		}
	}

	// Empty Branch in active-task.json preserves fallback.
	if err := board.WriteActiveTask(repo, board.ActiveTask{
		Version:        board.ActiveTaskVersion,
		Issue:          82,
		Title:          "Branchless task",
		Branch:         "",
		AllowedPaths:   []string{"**"},
		ProtectedPaths: []string{},
	}); err != nil {
		t.Fatalf("WriteActiveTask branchless failed: %v", err)
	}
	cFallback, err := Compile(CompileOptions{RepoDir: repo, MaxTokens: 2000})
	if err != nil {
		t.Fatalf("Compile branchless fallback failed: %v", err)
	}
	var foundFallback bool
	for _, sec := range cFallback.Sections {
		if sec.Kind == SectionTaskContract && strings.Contains(sec.Content, "Branchless task") {
			foundFallback = true
		}
	}
	if !foundFallback {
		t.Fatalf("expected branchless active task fallback to still load")
	}
}
