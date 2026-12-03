package board

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseIssueContractFormats(t *testing.T) {
	t.Run("task contract bullet yaml and numbered criteria", func(t *testing.T) {
		body := `## Objective
Bind claimed issue task contracts locally.

` + "```yaml" + `
allowed_paths:
  - evil/should/be/ignored/**
` + "```" + `

## Task Contract
- allowed_paths:
  - internal/board/**
  - internal/cli/**
  - tests/**
- protected_paths:
  - .github/workflows/**
  - go.mod

## Acceptance Criteria
1. **Active-Task Contract File:**
   - ` + "`slophound claim <issue>`" + ` parses contract.
2. Automatic fence enforcement.
`
		allowed, protected, criteria := ParseIssueContract(body)
		wantAllowed := []string{"internal/board/**", "internal/cli/**", "tests/**"}
		wantProtected := []string{".github/workflows/**", "go.mod"}
		if !reflect.DeepEqual(allowed, wantAllowed) {
			t.Fatalf("allowed = %v, want %v", allowed, wantAllowed)
		}
		if !reflect.DeepEqual(protected, wantProtected) {
			t.Fatalf("protected = %v, want %v", protected, wantProtected)
		}
		if len(criteria) != 3 {
			t.Fatalf("criteria len = %d, want 3: %v", len(criteria), criteria)
		}
	})

	t.Run("github issue form headings and inline lists", func(t *testing.T) {
		body := `### Allowed Paths
` + "`src/**`" + `
- tests/**
_No response_

### Protected Paths
none

### Acceptance Criteria
- [ ] First check
- [x] Second check
`
		allowed, protected, criteria := ParseIssueContract(body)
		if !reflect.DeepEqual(allowed, []string{"src/**", "tests/**"}) {
			t.Fatalf("allowed = %v", allowed)
		}
		if len(protected) != 0 {
			t.Fatalf("protected = %v, want empty", protected)
		}
		if !reflect.DeepEqual(criteria, []string{"First check", "Second check"}) {
			t.Fatalf("criteria = %v", criteria)
		}

		inlineBody := `allowed_paths: ["cmd/**", "internal/**"]
protected_paths: go.mod, .github/workflows/**`
		a2, p2, _ := ParseIssueContract(inlineBody)
		if !reflect.DeepEqual(a2, []string{"cmd/**", "internal/**"}) {
			t.Fatalf("inline allowed = %v", a2)
		}
		if !reflect.DeepEqual(p2, []string{"go.mod", ".github/workflows/**"}) {
			t.Fatalf("inline protected = %v", p2)
		}

		boldColonBody := `- **allowed_paths:**
  - internal/cli/**
- **protected_paths:**
  - go.mod`
		a3, p3, _ := ParseIssueContract(boldColonBody)
		if !reflect.DeepEqual(a3, []string{"internal/cli/**"}) {
			t.Fatalf("bold-colon allowed = %v", a3)
		}
		if !reflect.DeepEqual(p3, []string{"go.mod"}) {
			t.Fatalf("bold-colon protected = %v", p3)
		}
	})
}

func TestWriteAndLoadActiveTaskConfinement(t *testing.T) {
	repo := t.TempDir()
	if _, found, err := LoadActiveTask(repo); err != nil || found {
		t.Fatalf("expected missing active task (false, nil), got found=%v err=%v", found, err)
	}

	want := ActiveTask{
		Issue:              43,
		Title:              "feat: active task binding",
		Repo:               "LendYourAI/slophound",
		Branch:             "feat/43-active-task",
		AllowedPaths:       []string{"internal/board/**", "internal/cli/**"},
		ProtectedPaths:     []string{"go.mod"},
		AcceptanceCriteria: []string{"Enforce allowed_paths"},
		ClaimedAt:          "2026-12-03T12:00:00Z",
		UpdatedAt:          "2026-12-03T12:00:00Z",
	}
	if err := WriteActiveTask(repo, want); err != nil {
		t.Fatalf("WriteActiveTask: %v", err)
	}

	got, found, err := LoadActiveTask(repo)
	if err != nil || !found {
		t.Fatalf("LoadActiveTask = (%+v, %v, %v)", got, found, err)
	}
	if got.Version != ActiveTaskVersion || got.Issue != want.Issue || got.Branch != want.Branch || !reflect.DeepEqual(got.AllowedPaths, want.AllowedPaths) {
		t.Fatalf("round-trip mismatch: got=%+v want=%+v", got, want)
	}

	bad := want
	bad.AllowedPaths = []string{"../escape/**"}
	if err := WriteActiveTask(repo, bad); err == nil {
		t.Fatalf("expected traversal rejection in WriteActiveTask")
	}

	// Symlink confinement on .slophound/active-task.json and .slophound/.
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "evil.json")
	if err := os.WriteFile(outsideFile, []byte(`{"issue":99,"branch":"main","allowed_paths":["**"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	linkRepo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(linkRepo, ".slophound"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(linkRepo, ".slophound", "active-task.json")); err == nil {
		if _, _, err := LoadActiveTask(linkRepo); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink rejection on active-task.json, got %v", err)
		}
		if err := WriteActiveTask(linkRepo, want); err == nil {
			t.Fatalf("expected WriteActiveTask to refuse symlinked active-task.json")
		}
	}

	linkDirRepo := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(linkDirRepo, ".slophound")); err == nil {
		if _, _, err := LoadActiveTask(linkDirRepo); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink rejection on .slophound dir, got %v", err)
		}
	}
}

func TestClaimWritesActiveTaskContract(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{}},
		issues: []Issue{
			{
				Number: 43,
				Title:  "feat: Active Task Binding",
				Labels: []Label{{Name: "status:ready"}},
				Body: "## Task Contract\n- allowed_paths:\n  - internal/board/**\n- protected_paths:\n  - go.mod\n\n## Acceptance Criteria\n- [ ] Works end-to-end\n",
			},
		},
	}

	deps, _, errBuf := makeDeps(work, m)
	if rc := RunClaim([]string{"43", "--repo", "LendYourAI/slophound", "--no-sweep", "--now", "2026-12-03T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("RunClaim rc=%d err=%s", rc, errBuf.String())
	}

	task, found, err := LoadActiveTask(work)
	if err != nil || !found {
		t.Fatalf("LoadActiveTask after claim = (%+v, %v, %v)", task, found, err)
	}
	if task.Issue != 43 || task.Repo != "LendYourAI/slophound" || task.Branch != "feat/43-active-task-binding" {
		t.Fatalf("unexpected claimed active task: %+v", task)
	}
	if !reflect.DeepEqual(task.AllowedPaths, []string{"internal/board/**"}) {
		t.Fatalf("AllowedPaths = %v", task.AllowedPaths)
	}
	if !reflect.DeepEqual(task.ProtectedPaths, []string{"go.mod"}) {
		t.Fatalf("ProtectedPaths = %v", task.ProtectedPaths)
	}
	if !reflect.DeepEqual(task.AcceptanceCriteria, []string{"Works end-to-end"}) {
		t.Fatalf("AcceptanceCriteria = %v", task.AcceptanceCriteria)
	}
}
