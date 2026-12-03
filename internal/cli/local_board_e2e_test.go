package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

type gitOnlyRunner struct {
	real board.ExecRunner
}

func (g gitOnlyRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		return g.real.Run(dir, stdin, name, args...)
	}
	return nil, []byte("gh disabled in offline test"), errors.New("gh not available")
}

func writeTestPlanManifest(t *testing.T, dir string) string {
	t.Helper()
	manifest := `{
  "plan_version": 1,
  "plan_title": "Offline Local Plan",
  "slices": [
    {
      "id": "S1",
      "title": "feat(core): spine store",
      "type": "feat",
      "work_category": "backend",
      "objective": "Create local store",
      "expected_outcome": "Local store works offline",
      "acceptance_criteria": ["Store saves atomically"],
      "invariants": ["I1: Atomic rename"],
      "allowed_paths": ["internal/core/**", "internal/core/core_test.go"],
      "required_checks": ["go test ./..."],
      "estimated_files": 2,
      "estimated_loc": 120
    },
    {
      "id": "S2",
      "title": "feat(api): wire commands",
      "type": "feat",
      "work_category": "cli",
      "objective": "Wire local commands",
      "expected_outcome": "Commands work offline",
      "acceptance_criteria": ["CLI works without gh"],
      "invariants": ["I1: No network calls"],
      "allowed_paths": ["internal/cli/**", "internal/cli/cli_test.go"],
      "required_checks": ["go test ./..."],
      "dependencies": ["S1"],
      "estimated_files": 2,
      "estimated_loc": 100
    }
  ]
}`
	path := filepath.Join(dir, "slices.json")
	if err := os.WriteFile(path, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOfflineLocalBoardLifecycleWithoutGHOnPath(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)

	repoDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, ".slophound.json"), []byte(`{"version":1,"packs":["go"],"board_mode":"auto"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestPath := writeTestPlanManifest(t, repoDir)

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	runApp := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Stdin:   strings.NewReader(""),
			Stdout:  &out,
			Stderr:  &errBuf,
			Runner:  board.ExecRunner{},
			WorkDir: repoDir,
			Now:     func() time.Time { return now },
		}
		rc := app.Run(args)
		return rc, out.String(), errBuf.String()
	}

	// 1. plan apply --local initializes .slophound/board.json.
	rc, out, errOut := runApp("plan", "apply", "--local", manifestPath)
	if rc != 0 {
		t.Fatalf("plan apply --local rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "S1") || !strings.Contains(out, "[status:ready]") || !strings.Contains(out, "[status:blocked]") {
		t.Fatalf("unexpected plan apply output:\n%s", out)
	}

	// 2. status (auto mode detects .slophound/board.json + absent gh).
	rc, out, errOut = runApp("status", "--format", "json")
	if rc != 0 {
		t.Fatalf("status rc=%d err=%s", rc, errOut)
	}
	var stRep board.StatusReport
	if err := json.Unmarshal([]byte(out), &stRep); err != nil {
		t.Fatalf("parse status JSON: %v\n%s", err, out)
	}
	if len(stRep.Issues) != 2 || stRep.Issues[0].Status != "status:blocked" && stRep.Issues[1].Status != "status:blocked" {
		t.Fatalf("expected 2 issues (ready + blocked), got %+v", stRep.Issues)
	}

	// 3. claim 1 writes active-task.json and marks #1 in-progress.
	rc, out, errOut = runApp("claim", "1")
	if rc != 0 {
		t.Fatalf("claim 1 rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "claimed #1") {
		t.Fatalf("unexpected claim output: %q", out)
	}
	task, found, err := board.LoadActiveTask(repoDir)
	if err != nil || !found || task.Issue != 1 || len(task.AllowedPaths) != 2 {
		t.Fatalf("expected active-task.json for #1, got found=%v err=%v task=%+v", found, err, task)
	}

	// Blocked #2 cannot be claimed yet.
	if rc, _, _ := runApp("claim", "2"); rc == 0 {
		t.Fatalf("expected claim 2 while blocked to fail")
	}

	// 4. ping 1 extends lease.
	now = now.Add(2 * time.Hour)
	rc, out, errOut = runApp("ping", "1", "halfway", "done")
	if rc != 0 {
		t.Fatalf("ping 1 rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "renewed lease on #1") {
		t.Fatalf("unexpected ping output: %q", out)
	}

	// 5. pause 1 records WIP checkpoint under paused-quota.
	rc, out, errOut = runApp("pause", "1", "--completed", "store", "--next", "tests", "--verification", "go vet ok")
	if rc != 0 {
		t.Fatalf("pause 1 rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "paused #1") {
		t.Fatalf("unexpected pause output: %q", out)
	}
	lb, found, err := board.LoadLocalBoard(repoDir)
	if err != nil || !found {
		t.Fatalf("LoadLocalBoard: %v", err)
	}
	_, it1 := lb.FindItem(1)
	if it1.Status != board.LocalStatusPausedQuota || it1.WIPCheckpoint == nil || it1.WIPCheckpoint.Completed != "store" {
		t.Fatalf("expected paused-quota with WIPCheckpoint, got %+v", it1)
	}

	// 6. sweep after 7h expires paused-quota hold back to ready.
	now = now.Add(7 * time.Hour)
	rc, out, errOut = runApp("sweep")
	if rc != 0 {
		t.Fatalf("sweep rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "expired #1 -> status:ready") {
		t.Fatalf("unexpected sweep output: %q", out)
	}

	// 7. Re-claim #1 and mark done via board done 1.
	if rc, _, errOut = runApp("claim", "1"); rc != 0 {
		t.Fatalf("re-claim 1 rc=%d err=%s", rc, errOut)
	}
	rc, out, errOut = runApp("board", "done", "1")
	if rc != 0 {
		t.Fatalf("board done 1 rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "marked #1 as done") {
		t.Fatalf("unexpected board done output: %q", out)
	}

	// 8. plan unblock promotes #2 to ready.
	rc, out, errOut = runApp("plan", "unblock")
	if rc != 0 {
		t.Fatalf("plan unblock rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "#2 -> status:ready") {
		t.Fatalf("unexpected unblock output: %q", out)
	}

	// 9. board export-github --dry-run previews offline with remapped deps.
	rc, out, errOut = runApp("board", "export-github", "--dry-run", "--repo", "acme/demo")
	if rc != 0 {
		t.Fatalf("board export-github --dry-run rc=%d err=%s", rc, errOut)
	}
	if !strings.Contains(out, "local #1 -> #1001 [status:done]") || !strings.Contains(out, "local #2 -> #1002 [status:ready]") {
		t.Fatalf("unexpected export-github --dry-run output:\n%s", out)
	}
}

func TestOfflineLocalClaimCreatesGitBranchAndContext(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("git not available: %v", err)
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "Local Agent")
	runGit("config", "user.email", "agent@local.test")
	runGit("checkout", "-B", "main", "-q")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-q", "-m", "chore: init")

	manifestPath := writeTestPlanManifest(t, repoDir)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	runApp := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Stdin:   strings.NewReader(""),
			Stdout:  &out,
			Stderr:  &errBuf,
			Runner:  gitOnlyRunner{},
			WorkDir: repoDir,
			Now:     func() time.Time { return now },
		}
		rc := app.Run(args)
		return rc, out.String(), errBuf.String()
	}

	if rc, _, errOut := runApp("plan", "apply", "--local", manifestPath); rc != 0 {
		t.Fatalf("plan apply --local failed: %s", errOut)
	}
	if rc, _, errOut := runApp("claim", "--base", "bad ref", "1"); rc != 2 {
		t.Fatalf("expected invalid --base to exit 2, got %d (%s)", rc, errOut)
	}
	if rc, _, errOut := runApp("claim", "1"); rc != 0 {
		t.Fatalf("claim 1 failed: %s", errOut)
	}

	rc, out, errOut := runApp("context", "--format", "json")
	if rc != 0 {
		t.Fatalf("context failed: %s", errOut)
	}
	var ctxRep ContextReport
	if err := json.Unmarshal([]byte(out), &ctxRep); err != nil {
		t.Fatalf("parse context JSON: %v\n%s", err, out)
	}
	if ctxRep.TaskStatus != "active" || ctxRep.ActiveTask == nil || ctxRep.ActiveTask.Issue != 1 {
		t.Fatalf("expected active task #1 in context, got %+v", ctxRep)
	}
	if !strings.HasPrefix(ctxRep.Branch, "feat/1-") {
		t.Fatalf("expected checked-out branch feat/1-..., got %q", ctxRep.Branch)
	}

	// Switch back to main, expire the claim, and verify `claim 1 --resume` checks out the existing branch.
	runGit("checkout", "main", "-q")
	now = now.Add(4 * time.Hour)
	if rc, _, errOut := runApp("sweep"); rc != 0 {
		t.Fatalf("sweep failed: %s", errOut)
	}
	if rc, _, errOut := runApp("claim", "1", "--resume"); rc != 0 {
		t.Fatalf("claim 1 --resume failed: %s", errOut)
	}
	rc, out, errOut = runApp("context", "--format", "json")
	if rc != 0 {
		t.Fatalf("context after resume failed: %s", errOut)
	}
	var resumedCtx ContextReport
	if err := json.Unmarshal([]byte(out), &resumedCtx); err != nil {
		t.Fatalf("parse resumed context JSON: %v\n%s", err, out)
	}
	if resumedCtx.TaskStatus != "active" || resumedCtx.Branch != ctxRep.Branch {
		t.Fatalf("expected resumed active task on %q, got %+v", ctxRep.Branch, resumedCtx)
	}
}
