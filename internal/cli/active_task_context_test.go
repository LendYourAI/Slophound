package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
)

func TestCheckActiveTaskBindingAndFlags(t *testing.T) {
	repo := initCLIRepo(t)
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/43-active-fence")
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n")
	writeFileCLI(t, repo, ".slophound.json", `{
  "version": 1,
  "allowed_paths": ["internal/**"],
  "protected_paths": [".slophound.json"],
  "held_paths": []
}`)
	runGitCLI(t, repo, "add", ".gitignore", ".slophound.json")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: config")

	if err := board.WriteActiveTask(repo, board.ActiveTask{
		Issue:          43,
		Title:          "feat: active fence",
		Branch:         "feat/43-active-fence",
		AllowedPaths:   []string{"internal/cli/**"},
		ProtectedPaths: []string{"internal/cli/locked.go"},
	}); err != nil {
		t.Fatalf("WriteActiveTask: %v", err)
	}

	// File inside repo-wide allowed_paths (internal/other/a.go) is blocked by active task's narrowed allowed_paths.
	writeFileCLI(t, repo, "internal/other/a.go", "package other\n")
	runGitCLI(t, repo, "add", "internal/other/a.go")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "json"})
	if code != 1 {
		t.Fatalf("expected check to fail (code 1) outside task allowed_paths, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	var rep Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json report: %v\n%s", err, out.String())
	}
	if rep.ActiveTask == nil || rep.ActiveTask.Issue != 43 || rep.ActiveTask.Branch != "feat/43-active-fence" {
		t.Fatalf("expected active_task in json report, got %+v", rep.ActiveTask)
	}
	if len(rep.Findings) == 0 || rep.Findings[0].RuleID != "allowed-path" {
		t.Fatalf("expected allowed-path finding, got %+v", rep.Findings)
	}

	// --ignore-active-task restores repo config allowed_paths and passes.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--ignore-active-task"}); code != 0 {
		t.Fatalf("expected --ignore-active-task to pass, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// Explicit --allowed overrides active task binding and passes.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--allowed", "internal/**"}); code != 0 {
		t.Fatalf("expected explicit --allowed to override active task, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// Task protected_paths blocks internal/cli/locked.go even though internal/cli/** is in task allowed_paths.
	runGitCLI(t, repo, "reset", "-q", "HEAD", "--", "internal/other/a.go")
	_ = os.RemoveAll(filepath.Join(repo, "internal", "other"))
	writeFileCLI(t, repo, "internal/cli/locked.go", "package cli\n")
	runGitCLI(t, repo, "add", "internal/cli/locked.go")
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "text"}); code != 1 {
		t.Fatalf("expected protected-path failure on internal/cli/locked.go, got %d", code)
	}
	if !strings.Contains(out.String(), "active-task=#43") || !strings.Contains(out.String(), "[protected-path]") {
		t.Fatalf("expected active-task header and protected-path finding in text output:\n%s", out.String())
	}

	// Clean valid file inside task allowed_paths passes and shows active-task binding.
	runGitCLI(t, repo, "reset", "-q", "HEAD", "--", "internal/cli/locked.go")
	_ = os.Remove(filepath.Join(repo, "internal", "cli", "locked.go"))
	writeFileCLI(t, repo, "internal/cli/ok.go", "package cli\n")
	runGitCLI(t, repo, "add", "internal/cli/ok.go")
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "text"}); code != 0 {
		t.Fatalf("expected allowed task change to pass, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "active-task=#43") {
		t.Fatalf("expected active-task=#43 in text output:\n%s", out.String())
	}

	// Mismatched branch ignores stale active-task.json without failing.
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/99-other")
	writeFileCLI(t, repo, "internal/other/b.go", "package other\n")
	runGitCLI(t, repo, "add", "internal/other/b.go")
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "json"}); code != 0 {
		t.Fatalf("expected mismatched branch to use repo config and pass, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	var repMismatch Report
	if err := json.Unmarshal(out.Bytes(), &repMismatch); err != nil {
		t.Fatalf("unmarshal mismatch report: %v", err)
	}
	if repMismatch.ActiveTask != nil {
		t.Fatalf("expected nil active_task on mismatched branch, got %+v", repMismatch.ActiveTask)
	}

	// Symlinked active-task.json fails cleanly with exit 2.
	outside := filepath.Join(t.TempDir(), "evil-task.json")
	_ = os.WriteFile(outside, []byte(`{"issue":1,"branch":"feat/99-other","allowed_paths":["**"]}`), 0o644)
	activePath := filepath.Join(repo, ".slophound", "active-task.json")
	_ = os.Remove(activePath)
	if err := os.Symlink(outside, activePath); err == nil {
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"check", "--repo-dir", repo, "--staged"}); code != 2 {
			t.Fatalf("expected exit 2 on symlinked active-task.json, got %d", code)
		}
	}
}

func TestContextFormatsAndTokenBudget(t *testing.T) {
	repo := initCLIRepo(t)
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/43-context-check")
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n")
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"packs":["go"]}`)
	runGitCLI(t, repo, "add", ".gitignore", ".slophound.json")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: setup")

	manyAllowed := []string{
		"internal/board/**", "internal/cli/**", "internal/mcp/**", "internal/syncer/**",
		"internal/config/**", "internal/contract/**", "internal/plan/**", "tests/**", "docs/**",
	}
	if err := board.WriteActiveTask(repo, board.ActiveTask{
		Issue:        43,
		Title:        "feat: Very Long Title With Control\nNext: evil\rInjection And Extra Words That Must Stay Compact And Sanitized",
		Branch:       "feat/43-context-check",
		AllowedPaths: manyAllowed,
	}); err != nil {
		t.Fatalf("WriteActiveTask: %v", err)
	}

	// Stage one file, modify one tracked file in working tree, and add one untracked file.
	writeFileCLI(t, repo, "staged.go", "package main\n")
	runGitCLI(t, repo, "add", "staged.go")
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"packs":["go"],"max_files":10}`)
	writeFileCLI(t, repo, "untracked.txt", "temp\n")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	for _, format := range []string{"text", "markdown"} {
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"context", "--repo-dir", repo, "--format", format}); code != 0 {
			t.Fatalf("context %s rc=%d err=%s", format, code, errBuf.String())
		}
		rendered := out.String()
		if !strings.Contains(rendered, "feat/43-context-check") || !strings.Contains(rendered, "#43") {
			t.Fatalf("context %s missing branch or task:\n%s", format, rendered)
		}
		if strings.Contains(rendered, "\nNext: evil") {
			t.Fatalf("control/newline injection leaked into %s output:\n%s", format, rendered)
		}
		words := len(strings.Fields(rendered))
		charTokens := (len(rendered) + 3) / 4
		if words >= 350 || charTokens >= 350 {
			t.Fatalf("context %s exceeded 350-token budget: words=%d charTokens=%d\n%s", format, words, charTokens, rendered)
		}
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--format", "json"}); code != 0 {
		t.Fatalf("context json rc=%d err=%s", code, errBuf.String())
	}
	var rep ContextReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid context JSON: %v\n%s", err, out.String())
	}
	if rep.Branch != "feat/43-context-check" || rep.TaskStatus != "active" || rep.ActiveTask == nil || rep.ActiveTask.Issue != 43 {
		t.Fatalf("unexpected context JSON task: %+v", rep)
	}
	if !rep.Git.Available || rep.Git.Staged != 1 || rep.Git.Dirty != 2 || rep.Git.Untracked != 1 {
		t.Fatalf("unexpected git counts: %+v", rep.Git)
	}
	if rep.NextAction == "" {
		t.Fatalf("expected non-empty next_action")
	}

	// Branch mismatch reports branch-mismatch concisely without failing.
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/77-other")
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--format", "json"}); code != 0 {
		t.Fatalf("context mismatch rc=%d err=%s", code, errBuf.String())
	}
	var mismatch ContextReport
	_ = json.Unmarshal(out.Bytes(), &mismatch)
	if mismatch.TaskStatus != "branch-mismatch" || mismatch.ActiveTask != nil {
		t.Fatalf("expected branch-mismatch, got %+v", mismatch)
	}

	// Invalid format returns exit 2.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--format", "xml"}); code != 2 {
		t.Fatalf("expected exit 2 for invalid format, got %d", code)
	}
}

func TestCLIMCPContextToolBridge(t *testing.T) {
	repo := initCLIRepo(t)
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/43-mcp-ctx")
	if err := board.WriteActiveTask(repo, board.ActiveTask{
		Issue:        43,
		Title:        "feat: mcp context",
		Branch:       "feat/43-mcp-ctx",
		AllowedPaths: []string{"internal/mcp/**"},
	}); err != nil {
		t.Fatal(err)
	}

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_context","arguments":{"format":"json"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_context","arguments":{"repo_dir":"../outside"}}}`,
	}, "\n") + "\n"

	var out, errBuf bytes.Buffer
	app := &App{
		Stdin:   strings.NewReader(reqs),
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: repo,
	}
	if code := app.Run([]string{"mcp", "--repo-dir", repo}); code != 0 {
		t.Fatalf("mcp exited %d: %s", code, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 MCP responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], "slophound_context") {
		t.Fatalf("tools/list missing slophound_context: %s", lines[0])
	}
	if !strings.Contains(lines[1], "feat/43-mcp-ctx") || !strings.Contains(lines[1], `"isError":false`) {
		t.Fatalf("tools/call slophound_context failed: %s", lines[1])
	}
	if !strings.Contains(lines[2], "outside MCP workspace root") {
		t.Fatalf("expected confinement error on ../outside, got %s", lines[2])
	}
}

func TestCheckAndContextRelativeRepoDir(t *testing.T) {
	parentDir := t.TempDir()
	repo := filepath.Join(parentDir, "myrepo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, repo, "init", "-q")
	runGitCLI(t, repo, "config", "user.name", "Slophound Test")
	runGitCLI(t, repo, "config", "user.email", "test@slophound.local")
	writeFileCLI(t, repo, "README.md", "# Demo\n")
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n")
	writeFileCLI(t, repo, ".slophound.json", `{
  "version": 1,
  "allowed_paths": ["internal/**"],
  "protected_paths": [".slophound.json"],
  "held_paths": []
}`)
	runGitCLI(t, repo, "add", "README.md", ".gitignore", ".slophound.json")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: init")
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/43-relative")

	if err := board.WriteActiveTask(repo, board.ActiveTask{
		Issue:        43,
		Title:        "feat: relative repo dir",
		Branch:       "feat/43-relative",
		AllowedPaths: []string{"internal/cli/**"},
	}); err != nil {
		t.Fatalf("WriteActiveTask: %v", err)
	}

	writeFileCLI(t, repo, "internal/other/bad.go", "package other\n")
	runGitCLI(t, repo, "add", "internal/other/bad.go")

	// Case 1: app.WorkDir = parentDir with relative --repo-dir myrepo.
	var out, errBuf bytes.Buffer
	appWithWD := NewApp(&out, &errBuf)
	appWithWD.WorkDir = parentDir
	if code := appWithWD.Run([]string{"check", "--repo-dir", "myrepo", "--staged", "--format", "json"}); code != 1 {
		t.Fatalf("expected active-task check failure with WorkDir+relative --repo-dir, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	var repWD Report
	if err := json.Unmarshal(out.Bytes(), &repWD); err != nil {
		t.Fatalf("unmarshal check json: %v\n%s", err, out.String())
	}
	if repWD.ActiveTask == nil || repWD.ActiveTask.Issue != 43 || len(repWD.Findings) == 0 || repWD.Findings[0].RuleID != "allowed-path" {
		t.Fatalf("expected active-task allowed-path finding, got %+v", repWD)
	}

	out.Reset()
	errBuf.Reset()
	if code := appWithWD.Run([]string{"context", "--repo-dir", "myrepo", "--format", "json"}); code != 0 {
		t.Fatalf("context with WorkDir+relative --repo-dir rc=%d err=%s", code, errBuf.String())
	}
	var ctxWD ContextReport
	if err := json.Unmarshal(out.Bytes(), &ctxWD); err != nil {
		t.Fatalf("unmarshal context json: %v\n%s", err, out.String())
	}
	if ctxWD.Branch != "feat/43-relative" || ctxWD.TaskStatus != "active" || !ctxWD.Git.Available || ctxWD.Git.Staged != 1 {
		t.Fatalf("unexpected context with WorkDir+relative --repo-dir: %+v", ctxWD)
	}

	// Case 2: real process cwd = parentDir with relative --repo-dir myrepo (tests relative cmd.Dir without double -C).
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(parentDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	out.Reset()
	errBuf.Reset()
	appCWD := NewApp(&out, &errBuf)
	if code := appCWD.Run([]string{"check", "--repo-dir", "myrepo", "--staged", "--format", "json"}); code != 1 {
		t.Fatalf("expected active-task check failure from parent cwd, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := appCWD.Run([]string{"context", "--repo-dir", "myrepo", "--format", "json"}); code != 0 {
		t.Fatalf("context from parent cwd rc=%d err=%s", code, errBuf.String())
	}
	var ctxCWD ContextReport
	if err := json.Unmarshal(out.Bytes(), &ctxCWD); err != nil {
		t.Fatalf("unmarshal cwd context json: %v\n%s", err, out.String())
	}
	if ctxCWD.Branch != "feat/43-relative" || ctxCWD.TaskStatus != "active" || !ctxCWD.Git.Available || ctxCWD.Git.Staged != 1 {
		t.Fatalf("unexpected cwd context: %+v", ctxCWD)
	}
}
