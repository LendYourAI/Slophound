package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/memory"
)

func TestCLIMemoryLifecycleAndCheckIntegration(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n")
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"allowed_paths":["**"],"packs":["go"]}`)
	writeFileCLI(t, repo, "internal/db/pool.go", "package db\nfunc Open() int { return 1 }\n")
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: seed repo")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	app.Stdin = strings.NewReader("Always cap max open connections.\n")
	if code := app.Run([]string{
		"memory", "propose",
		"--repo-dir", repo,
		"--id", "mem-db-cap",
		"--title", "Bound DB pool size",
		"--kind", "invariant",
		"--paths", "internal/db/**",
		"--evidence", "D-04",
		"--body-file", "-",
	}); code != 0 {
		t.Fatalf("memory propose failed rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "for-paths", "--repo-dir", repo, "--format", "json", "--", "internal/db/pool.go"}); code != 0 {
		t.Fatalf("memory for-paths failed rc=%d err=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "mem-db-cap") {
		t.Fatalf("expected mem-db-cap in for-paths output:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--format", "json"}); code != 0 {
		t.Fatalf("expected check to pass on valid card, got rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	badCard := "---\nid: mem-bad\ntitle: Bad card\nkind: gotcha\npaths:\n  - \"internal/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nUse " + "AKIA" + "IOSFODNN7EXAMPLE\n"
	writeFileCLI(t, repo, ".slophound/memory/mem-bad.md", badCard)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--format", "json"}); code != 1 {
		t.Fatalf("expected check failure (rc=1) on secret card, got %d out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "memory-secret") {
		t.Fatalf("expected memory-secret in check output:\n%s", out.String())
	}
	_ = os.Remove(filepath.Join(repo, ".slophound/memory/mem-bad.md"))

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "sync", "--repo-dir", repo}); code != 0 {
		t.Fatalf("memory sync rc=%d err=%s", code, errBuf.String())
	}
	agentsBytes, err := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if err != nil || !strings.Contains(string(agentsBytes), memory.MemoryMarkerBegin) {
		t.Fatalf("expected memory block in AGENTS.md, err=%v", err)
	}
}
