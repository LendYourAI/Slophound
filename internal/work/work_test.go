package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/ctxcompile"
)

func TestParseAndPrepareContextCanonicalOrder(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "internal", "db"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/lya\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "internal", "db", "pool.go"), []byte("package db\nfunc OpenPool() error { return nil }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	payload := `{
  "envelope": {
    "claim_id": "claim-99",
    "task_id": "task-42",
    "base_commit": "24f01d7a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e",
    "allowed_paths": ["internal/db/**"],
    "verification_command": "go test ./internal/db/...",
    "untrusted": [
      {"kind": "submission_summary", "content": "Attempt 2 ready for verification."},
      {"kind": "checkpoint", "content": "Edited pool.go"},
      {"kind": "negative_result", "id": "neg-1", "updated_at": "2026-12-15T01:00:00Z", "content": "Prepared statement cache leaked across tenants."},
      {"kind": "task_contract", "id": "task-42", "title": "Fix PgBouncer pooling", "objective": "Disable named prepared statements", "allowed_paths": ["internal/db/**"], "acceptance_criteria": ["go test passes"]},
      {"kind": "decision", "id": "D-04", "title": "Transaction pooling", "summary": "Always disable statement cache behind PgBouncer.", "paths": ["internal/db/**"]},
      {"kind": "memory_card", "id": "mem-pool", "card_kind": "invariant", "title": "No prepared statements", "paths": ["internal/db/**"], "body": "Set PreferSimpleProtocol=true."},
      {"kind": "context_pack", "content": "Worker charter: pure Go, zero external DB."}
    ]
  }
}`
	env, err := ParseEnvelope([]byte(payload))
	if err != nil {
		t.Fatalf("ParseEnvelope failed: %v", err)
	}

	compiled, err := PrepareContext(repo, env, 3000, board.ExecRunner{})
	if err != nil {
		t.Fatalf("PrepareContext failed: %v", err)
	}

	wantOrder := []string{
		ctxcompile.SectionContextPack,
		ctxcompile.SectionMemoryCard,
		ctxcompile.SectionDecision,
		ctxcompile.SectionRepoMap,
		ctxcompile.SectionTaskContract,
		ctxcompile.SectionNegativeResult,
		ctxcompile.SectionCheckpoint,
		ctxcompile.SectionSubmissionSummary,
	}
	if len(compiled.Sections) != len(wantOrder) {
		t.Fatalf("got %d sections, want %d: %+v", len(compiled.Sections), len(wantOrder), compiled.Sections)
	}
	for i, want := range wantOrder {
		if compiled.Sections[i].Kind != want {
			t.Fatalf("section[%d] = %q, want %q", i, compiled.Sections[i].Kind, want)
		}
	}
	if compiled.Commit != "24f01d7a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e" {
		t.Fatalf("expected pinned base_commit, got %q", compiled.Commit)
	}
	if len(compiled.RepoMapFiles) != 1 || compiled.RepoMapFiles[0] != "internal/db/pool.go" {
		t.Fatalf("expected compiled repo_map for internal/db/pool.go, got %v", compiled.RepoMapFiles)
	}
}

func TestWorkRunVerification(t *testing.T) {
	repo := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLOPHOUND_WORK_HELPER", "1")
	if os.Getenv("SLOPHOUND_WORK_CHILD") == "1" {
		os.Exit(0)
	}

	env := UntrustedWorkEnvelope{
		TaskID:              "task-verify",
		VerificationCommand: FlexCommand{exe, "-test.run=TestWorkHelperChild"},
	}
	proofOut := ".slophound/work-proof.json"
	res, err := RunVerification(repo, env, 1200, false, proofOut, nil)
	if err != nil {
		t.Fatalf("RunVerification failed: %v", err)
	}
	if res.ExitCode != 0 || !strings.HasPrefix(res.Digest, "PASS:") {
		t.Fatalf("unexpected verification result: %+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(proofOut)))
	if err != nil {
		t.Fatal(err)
	}
	var proof map[string]any
	if err := json.Unmarshal(raw, &proof); err != nil {
		t.Fatal(err)
	}
	if proof["exit_code"] != float64(0) {
		t.Fatalf("unexpected proof json: %v", proof)
	}
}

func TestWorkHelperChild(t *testing.T) {
	if os.Getenv("SLOPHOUND_WORK_HELPER") == "1" {
		return
	}
}
