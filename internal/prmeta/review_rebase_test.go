package prmeta

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
)

func runGitRebaseTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initRebaseTestRepo(t *testing.T) (repoDir string, baseHead string) {
	t.Helper()
	repoDir = t.TempDir()
	runGitRebaseTest(t, repoDir, "init", "-b", "main")
	runGitRebaseTest(t, repoDir, "config", "user.name", "Slophound Test")
	runGitRebaseTest(t, repoDir, "config", "user.email", "test@slophound.local")

	writeRepoFile(t, repoDir, "README.md", "base\n")
	writeRepoFile(t, repoDir, "feature.go", "package main\n\nfunc feature() int { return 1 }\n\nfunc a() int { return 1 }\nfunc b() int { return 2 }\nfunc c() int { return 3 }\nfunc d() int { return 4 }\nfunc e() int { return 5 }\nfunc f() int { return 6 }\n")
	writeRepoFile(t, repoDir, "other.go", "package main\n\nfunc other() int { return 2 }\n")
	runGitRebaseTest(t, repoDir, "add", ".")
	runGitRebaseTest(t, repoDir, "commit", "-m", "initial")
	baseHead = runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")
	return repoDir, baseHead
}

func writeRepoFile(t *testing.T, repoDir, relPath, content string) {
	t.Helper()
	full := filepath.Join(repoDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRebaseEquivalenceRealGitRepos(t *testing.T) {
	t.Run("clean_rebase_returns_rebase_equivalent", func(t *testing.T) {
		repoDir, _ := initRebaseTestRepo(t)
		runGitRebaseTest(t, repoDir, "checkout", "-b", "feat/clean")
		writeRepoFile(t, repoDir, "feature.go", "package main\n\nfunc feature() int { return 42 }\n")
		runGitRebaseTest(t, repoDir, "add", "feature.go")
		runGitRebaseTest(t, repoDir, "commit", "-m", "feat change")
		checkedHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

		// Advance main on an unrelated file.
		runGitRebaseTest(t, repoDir, "checkout", "main")
		writeRepoFile(t, repoDir, "unrelated.txt", "main moved forward\n")
		runGitRebaseTest(t, repoDir, "add", "unrelated.txt")
		runGitRebaseTest(t, repoDir, "commit", "-m", "main unrelated")

		runGitRebaseTest(t, repoDir, "checkout", "feat/clean")
		runGitRebaseTest(t, repoDir, "rebase", "main")
		currentHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")
		if currentHead == checkedHead {
			t.Fatalf("expected rebase to produce a new commit SHA")
		}

		res := CheckRebaseEquivalence(board.Deps{}, repoDir, "main", checkedHead, currentHead)
		if res.Status != "REBASE-EQUIVALENT" {
			t.Fatalf("got %+v, want REBASE-EQUIVALENT", res)
		}

		// End-to-end RunReviewGate with --repo-dir uses CheckRebaseEquivalence and exits 0.
		prJSON, _ := json.Marshal(gatePR{
			Number:      71,
			BaseRefName: "main",
			HeadRefOid:  currentHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", checkedHead, "None — clean."),
			}},
		})
		var out, errBuf bytes.Buffer
		rc := RunReviewGate([]string{"71", "--repo", "acme/demo", "--repo-dir", repoDir, "--format", "json"}, board.Deps{
			Runner: &mockGHWithRealGitRunner{prJSON: prJSON},
			Stdout: &out,
			Stderr: &errBuf,
		})
		if rc != 0 {
			t.Fatalf("RunReviewGate rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
		}
		var rep GateReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if !rep.OK || rep.Status != "REBASE-EQUIVALENT" || !rep.RebaseCarryover {
			t.Fatalf("unexpected GateReport: %+v", rep)
		}
	})

	t.Run("pr_hunk_change_returns_stale_review", func(t *testing.T) {
		repoDir, _ := initRebaseTestRepo(t)
		runGitRebaseTest(t, repoDir, "checkout", "-b", "feat/hunk")
		writeRepoFile(t, repoDir, "feature.go", "package main\n\nfunc feature() int { return 42 }\n")
		runGitRebaseTest(t, repoDir, "add", "feature.go")
		runGitRebaseTest(t, repoDir, "commit", "-m", "feat change")
		checkedHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

		writeRepoFile(t, repoDir, "feature.go", "package main\n\nfunc feature() int { return 99 }\n")
		runGitRebaseTest(t, repoDir, "add", "feature.go")
		runGitRebaseTest(t, repoDir, "commit", "--amend", "-m", "feat changed")
		currentHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

		res := CheckRebaseEquivalence(board.Deps{}, repoDir, "main", checkedHead, currentHead)
		if res.Status != "STALE-REVIEW" {
			t.Fatalf("got %+v, want STALE-REVIEW when PR diff changed", res)
		}
	})

	t.Run("overlapping_base_file_returns_rebase_verify_needed", func(t *testing.T) {
		repoDir, _ := initRebaseTestRepo(t)
		runGitRebaseTest(t, repoDir, "checkout", "-b", "feat/overlap")
		writeRepoFile(t, repoDir, "feature.go", "package main\n\nfunc feature() int { return 1 }\n\nfunc a() int { return 1 }\nfunc b() int { return 2 }\nfunc c() int { return 3 }\nfunc d() int { return 4 }\nfunc e() int { return 5 }\nfunc f() int { return 6 }\nfunc extra() int { return 9 }\n")
		runGitRebaseTest(t, repoDir, "add", "feature.go")
		runGitRebaseTest(t, repoDir, "commit", "-m", "feat extra")
		checkedHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

		// Main modifies a distant section of the same file feature.go so patch-id stays identical.
		runGitRebaseTest(t, repoDir, "checkout", "main")
		writeRepoFile(t, repoDir, "feature.go", "package main\n\n// main comment\nfunc feature() int { return 1 }\n\nfunc a() int { return 1 }\nfunc b() int { return 2 }\nfunc c() int { return 3 }\nfunc d() int { return 4 }\nfunc e() int { return 5 }\nfunc f() int { return 6 }\n")
		runGitRebaseTest(t, repoDir, "add", "feature.go")
		runGitRebaseTest(t, repoDir, "commit", "-m", "main touches feature.go")

		runGitRebaseTest(t, repoDir, "checkout", "feat/overlap")
		runGitRebaseTest(t, repoDir, "rebase", "main")
		currentHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

		res := CheckRebaseEquivalence(board.Deps{}, repoDir, "main", checkedHead, currentHead)
		if res.Status != "REBASE-VERIFY-NEEDED" {
			t.Fatalf("got %+v, want REBASE-VERIFY-NEEDED", res)
		}
		if len(res.OverlappingFiles) != 1 || res.OverlappingFiles[0] != "feature.go" {
			t.Fatalf("OverlappingFiles=%v, want [feature.go]", res.OverlappingFiles)
		}
	})

	for _, sensitivePath := range []string{"tokens.css", "package.json", "apps/web/tsconfig.app.json", ".slophound.json"} {
		t.Run("base_sensitive_"+filepath.Base(sensitivePath), func(t *testing.T) {
			repoDir, _ := initRebaseTestRepo(t)
			runGitRebaseTest(t, repoDir, "checkout", "-b", "feat/sens")
			writeRepoFile(t, repoDir, "feature.go", "package main\n\nfunc feature() int { return 7 }\n")
			runGitRebaseTest(t, repoDir, "add", "feature.go")
			runGitRebaseTest(t, repoDir, "commit", "-m", "feat")
			checkedHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

			runGitRebaseTest(t, repoDir, "checkout", "main")
			writeRepoFile(t, repoDir, sensitivePath, "updated\n")
			runGitRebaseTest(t, repoDir, "add", sensitivePath)
			runGitRebaseTest(t, repoDir, "commit", "-m", "update sensitive file")

			runGitRebaseTest(t, repoDir, "checkout", "feat/sens")
			runGitRebaseTest(t, repoDir, "rebase", "main")
			currentHead := runGitRebaseTest(t, repoDir, "rev-parse", "HEAD")

			res := CheckRebaseEquivalence(board.Deps{}, repoDir, "main", checkedHead, currentHead)
			if res.Status != "REBASE-VERIFY-NEEDED" {
				t.Fatalf("got %+v, want REBASE-VERIFY-NEEDED for %s", res, sensitivePath)
			}
			if !strings.Contains(res.Reason, sensitivePath) {
				t.Fatalf("expected reason to mention %s, got %q", sensitivePath, res.Reason)
			}
		})
	}

	t.Run("missing_commit_and_unknown_base_hint_git_fetch", func(t *testing.T) {
		repoDir, baseHead := initRebaseTestRepo(t)

		missingCommit := CheckRebaseEquivalence(board.Deps{}, repoDir, "main", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", baseHead)
		if missingCommit.Status != "REBASE-VERIFY-NEEDED" || !strings.Contains(missingCommit.Reason, "git fetch") {
			t.Fatalf("got %+v, want REBASE-VERIFY-NEEDED with git fetch hint", missingCommit)
		}

		missingBase := CheckRebaseEquivalence(board.Deps{}, repoDir, "nonexistent-base", baseHead, baseHead)
		if missingBase.Status != "REBASE-VERIFY-NEEDED" || !strings.Contains(missingBase.Reason, "git fetch") {
			t.Fatalf("got %+v, want REBASE-VERIFY-NEEDED with git fetch hint", missingBase)
		}

		emptyBase := CheckRebaseEquivalence(board.Deps{}, repoDir, "", baseHead, baseHead)
		if emptyBase.Status != "REBASE-VERIFY-NEEDED" || !strings.Contains(emptyBase.Reason, "git fetch") {
			t.Fatalf("got %+v, want REBASE-VERIFY-NEEDED for empty baseRef", emptyBase)
		}
	})
}

type mockGHWithRealGitRunner struct {
	prJSON []byte
}

func (m *mockGHWithRealGitRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "gh" && len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
		return m.prJSON, nil, nil
	}
	return board.ExecRunner{}.Run(dir, stdin, name, args...)
}
