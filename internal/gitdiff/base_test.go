package gitdiff

import (
	"os/exec"
	"strings"
	"testing"
)

func initTestRepoWithOrigin(t *testing.T) (dir string, remoteDir string) {
	t.Helper()
	t.Setenv("SLOPHOUND_BASE", "")
	remoteDir = t.TempDir()
	cmd := exec.Command("git", "init", "--bare", "-q", remoteDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare failed: %v\n%s", err, string(out))
	}

	dir = initTestRepo(t)
	writeTestFile(t, dir, "src/base.go", "package src\n\nvar Base = 1\n")
	runGitMust(t, dir, "add", "-A")
	runGitMust(t, dir, "commit", "-q", "-m", "chore: initial main")
	runGitMust(t, dir, "remote", "add", "origin", remoteDir)
	runGitMust(t, dir, "push", "-q", "-u", "origin", "main")
	runGitMust(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	return dir, remoteDir
}

func commitFile(t *testing.T, dir, rel, content, msg string) {
	t.Helper()
	writeTestFile(t, dir, rel, content)
	runGitMust(t, dir, "add", "--", rel)
	runGitMust(t, dir, "commit", "-q", "-m", msg)
}

func entryPathSet(res *DiffResult) map[string]bool {
	m := make(map[string]bool, len(res.Entries))
	for _, e := range res.Entries {
		m[e.Path] = true
	}
	return m
}

func TestResolveDiffSpecStackedBranches(t *testing.T) {
	t.Run("normal_branch_off_origin_main", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/normal")
		commitFile(t, dir, "src/normal.go", "package src\nvar N = 1\n", "feat: normal")

		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if res.DiffSpec != "range:origin/main...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:origin/main...HEAD", res.DiffSpec)
		}
		if paths := entryPathSet(res); !paths["src/normal.go"] || len(paths) != 1 {
			t.Fatalf("entries = %+v, want only src/normal.go", res.Entries)
		}
	})

	t.Run("stacked_branch_off_remote_parent_excludes_parent_lines", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/login-page")
		commitFile(t, dir, "src/login.go", "package src\nvar L1 = 1\nvar L2 = 2\nvar L3 = 3\n", "feat: login page")
		runGitMust(t, dir, "push", "-q", "origin", "feat/login-page")

		runGitMust(t, dir, "checkout", "-q", "-b", "feat/login-2fa")
		commitFile(t, dir, "src/twofa.go", "package src\nvar T1 = 1\n", "feat: 2fa")

		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if res.DiffSpec != "range:origin/feat/login-page...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:origin/feat/login-page...HEAD", res.DiffSpec)
		}
		if paths := entryPathSet(res); !paths["src/twofa.go"] || paths["src/login.go"] {
			t.Fatalf("expected only src/twofa.go (parent excluded), got %+v", res.Entries)
		}
		if res.TotalAdded != 2 {
			t.Fatalf("TotalAdded = %d, want 2 (excluding parent's 4 lines)", res.TotalAdded)
		}

		// Explicit --head without --base (like slophound pre-pr) also detects stacked base.
		headRes, err := Inspect(Options{RepoDir: dir, HeadRef: "HEAD"})
		if err != nil {
			t.Fatalf("Inspect(--head HEAD): %v", err)
		}
		if headRes.DiffSpec != "range:origin/feat/login-page...HEAD" {
			t.Fatalf("HeadRef DiffSpec = %q, want range:origin/feat/login-page...HEAD", headRes.DiffSpec)
		}
	})

	t.Run("stacked_branch_off_local_only_parent", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/login-page")
		commitFile(t, dir, "src/login.go", "package src\nvar L = 1\n", "feat: local login")

		runGitMust(t, dir, "checkout", "-q", "-b", "feat/login-child")
		commitFile(t, dir, "src/child.go", "package src\nvar C = 1\n", "feat: child")

		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if res.DiffSpec != "range:feat/login-page...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:feat/login-page...HEAD", res.DiffSpec)
		}
		if paths := entryPathSet(res); !paths["src/child.go"] || paths["src/login.go"] {
			t.Fatalf("expected only src/child.go, got %+v", res.Entries)
		}
	})

	t.Run("multi_level_stack_picks_nearest_ancestor", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/a")
		commitFile(t, dir, "src/a.go", "package src\nvar A = 1\n", "feat: a")

		runGitMust(t, dir, "checkout", "-q", "-b", "feat/b")
		commitFile(t, dir, "src/b.go", "package src\nvar B = 1\n", "feat: b")

		runGitMust(t, dir, "checkout", "-q", "-b", "feat/c")
		commitFile(t, dir, "src/c.go", "package src\nvar C = 1\n", "feat: c")

		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if res.DiffSpec != "range:feat/b...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:feat/b...HEAD", res.DiffSpec)
		}
		if paths := entryPathSet(res); !paths["src/c.go"] || paths["src/a.go"] || paths["src/b.go"] {
			t.Fatalf("expected only src/c.go, got %+v", res.Entries)
		}
	})

	t.Run("already_merged_branch_never_picked", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "old-merged")
		commitFile(t, dir, "src/old.go", "package src\nvar Old = 1\n", "feat: old")

		runGitMust(t, dir, "checkout", "-q", "main")
		runGitMust(t, dir, "merge", "-q", "--no-ff", "old-merged", "-m", "merge old-merged")
		runGitMust(t, dir, "push", "-q", "origin", "main")

		runGitMust(t, dir, "checkout", "-q", "-b", "feat/fresh")
		commitFile(t, dir, "src/fresh.go", "package src\nvar Fresh = 1\n", "feat: fresh")

		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if res.DiffSpec != "range:origin/main...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:origin/main...HEAD (never old-merged)", res.DiffSpec)
		}
	})

	t.Run("duplicate_alias_branch_at_head_never_picked", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/work")
		commitFile(t, dir, "src/work.go", "package src\nvar Work = 1\n", "feat: work")
		runGitMust(t, dir, "branch", "feat/work-alias", "HEAD")

		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if res.DiffSpec != "range:origin/main...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:origin/main...HEAD (alias at HEAD skipped)", res.DiffSpec)
		}
		if paths := entryPathSet(res); !paths["src/work.go"] {
			t.Fatalf("expected src/work.go in diff, got %+v", res.Entries)
		}
	})

	t.Run("slophound_base_env_override_and_fail_closed", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/a")
		commitFile(t, dir, "src/a.go", "package src\nvar A = 1\n", "feat: a")
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/b")
		commitFile(t, dir, "src/b.go", "package src\nvar B = 1\n", "feat: b")

		t.Setenv("SLOPHOUND_BASE", "origin/main")
		res, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect with SLOPHOUND_BASE=origin/main: %v", err)
		}
		if res.DiffSpec != "range:origin/main...HEAD" {
			t.Fatalf("DiffSpec = %q, want range:origin/main...HEAD", res.DiffSpec)
		}

		t.Setenv("SLOPHOUND_BASE", "--exec=evil")
		if _, err := Inspect(Options{RepoDir: dir}); err == nil || !strings.Contains(err.Error(), "SLOPHOUND_BASE") {
			t.Fatalf("expected fail-closed error for leading-dash SLOPHOUND_BASE, got %v", err)
		}

		t.Setenv("SLOPHOUND_BASE", "refs/heads/does-not-exist")
		if _, err := Inspect(Options{RepoDir: dir}); err == nil || !strings.Contains(err.Error(), "SLOPHOUND_BASE") {
			t.Fatalf("expected fail-closed error for missing SLOPHOUND_BASE, got %v", err)
		}
	})

	t.Run("explicit_branch_config_and_cross_branch_upstream_precedence", func(t *testing.T) {
		dir, _ := initTestRepoWithOrigin(t)
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/parent")
		commitFile(t, dir, "src/parent.go", "package src\nvar P = 1\n", "feat: parent")
		runGitMust(t, dir, "push", "-q", "origin", "feat/parent")

		runGitMust(t, dir, "checkout", "-q", "-b", "feat/mid")
		commitFile(t, dir, "src/mid.go", "package src\nvar M = 1\n", "feat: mid")

		// Cut feat/child directly from feat/mid with 0 new commits (baseSHA == headSHA).
		runGitMust(t, dir, "checkout", "-q", "-b", "feat/child")

		// 1) Cross-branch @{upstream} (feat/child tracks origin/feat/parent) overrides heuristic, even when baseSHA == headSHA? No, here parent is behind mid.
		runGitMust(t, dir, "branch", "--set-upstream-to=origin/feat/parent", "feat/child")
		resUp, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect cross-branch upstream: %v", err)
		}
		if resUp.DiffSpec != "range:origin/feat/parent...HEAD" {
			t.Fatalf("cross-branch upstream DiffSpec = %q, want range:origin/feat/parent...HEAD", resUp.DiffSpec)
		}

		// 2) branch.<cur>.gh-merge-base works even when baseSHA == headSHA (0 lines diffed, not main).
		runGitMust(t, dir, "config", "branch.feat/child.gh-merge-base", "feat/mid")
		resGH, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect gh-merge-base: %v", err)
		}
		if resGH.DiffSpec != "range:feat/mid...HEAD" || len(resGH.Entries) != 0 {
			t.Fatalf("gh-merge-base = (%q, %d entries), want (range:feat/mid...HEAD, 0)", resGH.DiffSpec, len(resGH.Entries))
		}

		// 3) branch.<cur>.slophound-base takes precedence over gh-merge-base.
		runGitMust(t, dir, "config", "branch.feat/child.slophound-base", "origin/feat/parent")
		resCfg, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect slophound-base: %v", err)
		}
		if resCfg.DiffSpec != "range:origin/feat/parent...HEAD" {
			t.Fatalf("slophound-base DiffSpec = %q, want range:origin/feat/parent...HEAD", resCfg.DiffSpec)
		}

		// 4) Clear explicit branch configs, add a child commit, and push own upstream:
		// same-branch @{upstream} (origin/feat/child) does NOT count, so heuristic picks feat/mid.
		runGitMust(t, dir, "config", "--unset", "branch.feat/child.slophound-base")
		runGitMust(t, dir, "config", "--unset", "branch.feat/child.gh-merge-base")
		commitFile(t, dir, "src/child.go", "package src\nvar C = 1\n", "feat: child")
		runGitMust(t, dir, "push", "-q", "-u", "origin", "feat/child")
		resSelfUp, err := Inspect(Options{RepoDir: dir})
		if err != nil {
			t.Fatalf("Inspect same-branch upstream: %v", err)
		}
		if resSelfUp.DiffSpec != "range:feat/mid...HEAD" {
			t.Fatalf("same-branch upstream DiffSpec = %q, want range:feat/mid...HEAD", resSelfUp.DiffSpec)
		}
	})
}
