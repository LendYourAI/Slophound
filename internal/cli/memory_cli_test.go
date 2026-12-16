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

	// --kind=<val> validation and list / verify / prune CLI paths.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "for-paths", "--repo-dir", repo, "--kind=bogus", "--", "internal/db/pool.go"}); code != 2 {
		t.Fatalf("expected exit 2 on invalid --kind=bogus, got %d", code)
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "for-paths", "--repo-dir", repo, "--kind=invariant", "--", "internal/db/pool.go"}); code != 0 || !strings.Contains(out.String(), "mem-db-cap") {
		t.Fatalf("expected mem-db-cap with --kind=invariant, rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// Modify internal/db/pool.go and commit so mem-db-cap becomes stale.
	writeFileCLI(t, repo, "internal/db/pool.go", "package db\nfunc Open() int { return 2 }\n")
	runGitCLI(t, repo, "add", "internal/db/pool.go")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: update pool")

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "list", "--repo-dir", repo, "--stale"}); code != 0 || !strings.Contains(out.String(), "STALE") {
		t.Fatalf("expected STALE in memory list --stale, rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "verify", "--repo-dir", repo, "mem-db-cap"}); code != 0 {
		t.Fatalf("memory verify failed rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// Make stale again and test prune --stale --dry-run and --yes.
	writeFileCLI(t, repo, "internal/db/pool.go", "package db\nfunc Open() int { return 3 }\n")
	runGitCLI(t, repo, "add", "internal/db/pool.go")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: update pool v3")

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "prune", "--repo-dir", repo, "--stale", "--dry-run"}); code != 0 || !strings.Contains(out.String(), "STALE mem-db-cap") {
		t.Fatalf("expected STALE mem-db-cap in prune --dry-run, rc=%d out=%s", code, out.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "prune", "--repo-dir", repo, "--stale", "--yes"}); code != 0 || !strings.Contains(out.String(), "Pruned 1") {
		t.Fatalf("expected Pruned 1 in prune --yes, rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// slophound check catches memory-schema, memory-glob, and memory-size defects.
	badSchema := "---\nid: BAD ID\ntitle: Bad\nkind: gotcha\npaths:\n  - \"internal/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nbody\n"
	writeFileCLI(t, repo, ".slophound/memory/BAD ID.md", badSchema)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--skip-paths", "--format", "json"}); code != 1 || !strings.Contains(out.String(), "memory-schema") {
		t.Fatalf("expected memory-schema from check, rc=%d out=%s", code, out.String())
	}
	_ = os.Remove(filepath.Join(repo, ".slophound/memory/BAD ID.md"))

	badGlob := "---\nid: mem-bad-glob\ntitle: Bad glob\nkind: gotcha\npaths:\n  - \"**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nbody\n"
	writeFileCLI(t, repo, ".slophound/memory/mem-bad-glob.md", badGlob)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--skip-paths", "--format", "json"}); code != 1 || !strings.Contains(out.String(), "memory-glob") {
		t.Fatalf("expected memory-glob from check, rc=%d out=%s", code, out.String())
	}
	_ = os.Remove(filepath.Join(repo, ".slophound/memory/mem-bad-glob.md"))

	badSize := "---\nid: mem-bad-size\ntitle: Bad size\nkind: gotcha\npaths:\n  - \"internal/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\n" + strings.Repeat("x", memory.MaxBodyChars+5) + "\n"
	writeFileCLI(t, repo, ".slophound/memory/mem-bad-size.md", badSize)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--skip-paths", "--format", "json"}); code != 1 || !strings.Contains(out.String(), "memory-size") {
		t.Fatalf("expected memory-size from check, rc=%d out=%s", code, out.String())
	}
	_ = os.Remove(filepath.Join(repo, ".slophound/memory/mem-bad-size.md"))
}
