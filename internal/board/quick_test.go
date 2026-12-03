package board

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRunQuickLocalModeAndActiveTask(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)

	deps, out, errBuf := makeDeps(work, ExecRunner{})
	deps.Now = func() time.Time { return now }

	rc := RunQuick([]string{
		"--local",
		"--type", "fix",
		"--allow", "internal/cli/**",
		"--allow", "tests/**",
		"Fix dirty worktree glob check",
	}, deps)
	if rc != 0 {
		t.Fatalf("RunQuick --local rc=%d err=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "created & claimed #1 on branch fix/1-fix-dirty-worktree-glob-check") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}

	curBranch := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD")
	if curBranch != "fix/1-fix-dirty-worktree-glob-check" {
		t.Fatalf("checked out branch = %q, want fix/1-fix-dirty-worktree-glob-check", curBranch)
	}

	lb, found, err := LoadLocalBoard(work)
	if err != nil || !found {
		t.Fatalf("LoadLocalBoard: found=%v err=%v", found, err)
	}
	if len(lb.Items) != 1 || lb.Items[0].Status != LocalStatusInProgress || lb.Items[0].Number != 1 {
		t.Fatalf("unexpected local board items: %+v", lb.Items)
	}
	if lb.Items[0].Contract == nil || !reflect.DeepEqual(lb.Items[0].Contract.AllowedPaths, []string{"internal/cli/**", "tests/**"}) {
		t.Fatalf("unexpected contract allowed_paths: %+v", lb.Items[0].Contract)
	}

	task, taskFound, err := LoadActiveTask(work)
	if err != nil || !taskFound {
		t.Fatalf("LoadActiveTask: found=%v err=%v", taskFound, err)
	}
	if task.Issue != 1 || task.Branch != curBranch || !reflect.DeepEqual(task.AllowedPaths, []string{"internal/cli/**", "tests/**"}) {
		t.Fatalf("unexpected active task: %+v", task)
	}

	// Second quick task increments ID to #2 from base main.
	runGitTest(t, work, "checkout", "-q", "main")
	out.Reset()
	errBuf.Reset()
	rc = RunQuick([]string{"--local", "--type", "chore", "Bump cache"}, deps)
	if rc != 0 {
		t.Fatalf("second RunQuick rc=%d err=%s", rc, errBuf.String())
	}
	lb2, _, _ := LoadLocalBoard(work)
	if len(lb2.Items) != 2 || lb2.Items[1].Number != 2 || lb2.NextID != 3 {
		t.Fatalf("unexpected second board state: %+v", lb2)
	}
}

type quickGHMockRunner struct {
	realGit ExecRunner
	calls   []ghCall
}

func (m *quickGHMockRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		return m.realGit.Run(dir, stdin, name, args...)
	}
	m.calls = append(m.calls, ghCall{Args: append([]string(nil), args...), Stdin: string(stdin)})
	joined := strings.Join(args, " ")
	switch {
	case strings.HasPrefix(joined, "issue create "):
		return []byte("https://github.com/acme/demo/issues/42\n"), nil, nil
	case strings.HasPrefix(joined, "issue edit 42 "), strings.HasPrefix(joined, "issue comment 42 "):
		return nil, nil, nil
	case strings.HasPrefix(joined, "api user"):
		return []byte("dev-agent\n"), nil, nil
	default:
		return nil, []byte("unexpected gh call: " + joined), os.ErrInvalid
	}
}

func TestRunQuickGitHubModeAndValidation(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &quickGHMockRunner{}
	now := time.Date(2026, 12, 3, 15, 30, 0, 0, time.UTC)

	deps, out, errBuf := makeDeps(work, m)
	deps.Now = func() time.Time { return now }

	rc := RunQuick([]string{
		"--repo", "acme/demo",
		"--type", "feat",
		"--allow", "app/**",
		"Add dark mode toggle",
	}, deps)
	if rc != 0 {
		t.Fatalf("RunQuick GitHub rc=%d err=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "created & claimed #42 on branch feat/42-add-dark-mode-toggle") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
	if cur := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD"); cur != "feat/42-add-dark-mode-toggle" {
		t.Fatalf("branch = %q, want feat/42-add-dark-mode-toggle", cur)
	}
	task, ok, err := LoadActiveTask(work)
	if err != nil || !ok {
		t.Fatalf("LoadActiveTask: ok=%v err=%v", ok, err)
	}
	if task.Issue != 42 || task.Repo != "acme/demo" || !reflect.DeepEqual(task.AllowedPaths, []string{"app/**"}) {
		t.Fatalf("unexpected active task: %+v", task)
	}
	if len(m.calls) != 4 || !strings.Contains(m.calls[0].Stdin, "app/**") {
		t.Fatalf("unexpected gh calls: %+v", m.calls)
	}

	// Validation errors return exit 2 without touching board or git.
	for _, bad := range [][]string{
		{},
		{"--type", "invalid", "Some title"},
		{"--allow", "../escape", "Some title"},
		{"--allow", "", "Some title"},
		{"--unknown", "Some title"},
	} {
		out.Reset()
		errBuf.Reset()
		if got := RunQuick(bad, deps); got != 2 {
			t.Fatalf("RunQuick(%v) = %d, want 2 (err=%s)", bad, got, errBuf.String())
		}
	}

	// Verify active-task file path exists cleanly inside work.
	if _, err := os.Stat(filepath.Join(work, ".slophound", "active-task.json")); err != nil {
		t.Fatalf("missing active-task.json: %v", err)
	}
}
