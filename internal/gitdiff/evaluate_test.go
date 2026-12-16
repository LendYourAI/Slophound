package gitdiff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/config"
)

func TestInspectPopulatesEntryAdditionsAndDeletions(t *testing.T) {
	dir := initTestRepo(t)
	writeTestFile(t, dir, "src/mod.go", "package src\n\nvar a = 1\nvar b = 2\n")
	writeTestFile(t, dir, "src/ren.txt", "line1\nline2\nline3\n")
	writeTestFile(t, dir, "src/del.txt", "drop1\ndrop2\n")
	writeTestFile(t, dir, "src/copy_src.txt", "same1\nsame2\nsame3\n")
	runGitMust(t, dir, "add", "-A")
	runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

	runGitMust(t, dir, "checkout", "-q", "-b", "feat/inspect-numstat")
	writeTestFile(t, dir, "src/mod.go", "package src\n\nvar a = 10\nvar c = 3\nvar d = 4\n")
	runGitMust(t, dir, "mv", "--", "src/ren.txt", "src/renamed with space.txt")
	writeTestFile(t, dir, "src/renamed with space.txt", "line1\nline2\nline3\nline4\n")
	_ = os.Remove(filepath.Join(dir, "src", "del.txt"))
	writeTestFile(t, dir, "src/copy_dst.txt", "same1\nsame2\nsame3\n")
	if err := os.WriteFile(filepath.Join(dir, "src", "bin.dat"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	runGitMust(t, dir, "add", "-A")
	runGitMust(t, dir, "commit", "-q", "-m", "feat: changes")

	res, err := Inspect(Options{RepoDir: dir, BaseRef: "main", HeadRef: "HEAD"})
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	byPath := make(map[string]Entry, len(res.Entries))
	for _, e := range res.Entries {
		byPath[e.Path] = e
	}

	if e := byPath["src/mod.go"]; e.Additions != 3 || e.Deletions != 2 {
		t.Fatalf("src/mod.go numstat = +%d/-%d, want +3/-2", e.Additions, e.Deletions)
	}
	if e := byPath["src/renamed with space.txt"]; e.PreviousPath != "src/ren.txt" || e.Additions != 1 || e.Deletions != 0 {
		t.Fatalf("renamed entry = %+v, want PreviousPath=src/ren.txt +1/-0", e)
	}
	if e := byPath["src/del.txt"]; e.Additions != 0 || e.Deletions != 2 {
		t.Fatalf("src/del.txt numstat = +%d/-%d, want +0/-2", e.Additions, e.Deletions)
	}
	if e := byPath["src/bin.dat"]; e.Additions != 0 || e.Deletions != 0 {
		t.Fatalf("src/bin.dat numstat = +%d/-%d, want +0/-0", e.Additions, e.Deletions)
	}
	if res.TotalAdded != 4 || res.TotalDeleted != 4 || res.TotalChangedLines != 8 {
		t.Fatalf("totals = +%d/-%d (%d), want +4/-4 (8)", res.TotalAdded, res.TotalDeleted, res.TotalChangedLines)
	}

	// Dirty worktree inspection should also populate Entry.Additions / Deletions.
	writeTestFile(t, dir, "src/mod.go", "package src\n\nvar a = 10\nvar c = 3\nvar d = 4\nvar e = 5\n")
	writeTestFile(t, dir, "src/untracked.go", "package src\nvar u = 1\n")
	dirtyRes, err := Inspect(Options{RepoDir: dir, Dirty: true})
	if err != nil {
		t.Fatalf("Inspect(--dirty): %v", err)
	}
	dirtyByPath := make(map[string]Entry, len(dirtyRes.Entries))
	for _, e := range dirtyRes.Entries {
		dirtyByPath[e.Path] = e
	}
	if e := dirtyByPath["src/mod.go"]; e.Additions != 1 || e.Deletions != 0 {
		t.Fatalf("dirty src/mod.go = +%d/-%d, want +1/-0", e.Additions, e.Deletions)
	}
	if e := dirtyByPath["src/untracked.go"]; e.Additions != 2 || e.Deletions != 0 {
		t.Fatalf("dirty src/untracked.go = +%d/-%d, want +2/-0", e.Additions, e.Deletions)
	}
}

func TestEvaluateAddedLogicExclusionsAndTotalCap(t *testing.T) {
	t.Run("deletions_tests_lockfiles_snapshots_assets_excluded_from_max_changed_lines", func(t *testing.T) {
		cfg := config.Default()
		cfg.MaxChangedLines = 10
		cfg.MaxTotalChangedLines = 5000
		cfg.HeldPaths = nil

		res := &DiffResult{
			Entries: []Entry{
				{Path: "internal/svc/app.go", Status: "M", Additions: 8, Deletions: 900},
				{Path: "internal/svc/app_test.go", Status: "M", Additions: 300},
				{Path: "web/Button.test.tsx", Status: "A", Additions: 200},
				{Path: "web/Button.spec.ts", Status: "A", Additions: 200},
				{Path: "tests/e2e/smoke.ts", Status: "A", Additions: 200},
				{Path: "web/__tests__/page.tsx", Status: "A", Additions: 200},
				{Path: "web/package-lock.json", Status: "M", Additions: 500},
				{Path: "web/pnpm-lock.yaml", Status: "M", Additions: 400},
				{Path: "web/yarn.lock", Status: "M", Additions: 300},
				{Path: "rust/Cargo.lock", Status: "M", Additions: 300},
				{Path: "custom.lock", Status: "M", Additions: 100},
				{Path: "web/Button.snap", Status: "M", Additions: 100},
				{Path: "web/dist/app.min.js", Status: "A", Additions: 100},
				{Path: "web/assets/logo.svg", Status: "A", Additions: 100},
			},
			TotalAdded:        3008,
			TotalDeleted:      900,
			TotalChangedLines: 3908,
		}

		if vs := Evaluate(res, cfg); len(vs) != 0 {
			t.Fatalf("expected 0 violations when only 8 production-logic lines added, got %+v", vs)
		}

		// Exceeding max_total_changed_lines triggers max-total-changed-lines even when added logic is 8.
		cfg.MaxTotalChangedLines = 3900
		vs := Evaluate(res, cfg)
		if !hasRule(vs, "max-total-changed-lines") || hasRule(vs, "max-changed-lines") {
			t.Fatalf("expected only max-total-changed-lines, got %+v", vs)
		}

		// Setting MaxTotalChangedLines = 0 disables the total cap.
		cfg.MaxTotalChangedLines = 0
		if vs := Evaluate(res, cfg); len(vs) != 0 {
			t.Fatalf("expected 0 violations with MaxTotalChangedLines=0, got %+v", vs)
		}
	})
}

func TestEvaluateUIHeavyThreshold(t *testing.T) {
	t.Run("ui_heavy_70_percent_uses_ui_max_changed_lines", func(t *testing.T) {
		cfg := config.Default() // MaxChangedLines=1200, UIMaxChangedLines=2000
		res := &DiffResult{
			Entries: []Entry{
				{Path: "web/Dashboard.tsx", Status: "M", Additions: 1400},
				{Path: "internal/api/handler.go", Status: "M", Additions: 400},
			},
			TotalAdded:        1800,
			TotalChangedLines: 1800,
		}
		if vs := Evaluate(res, cfg); len(vs) != 0 {
			t.Fatalf("expected 0 violations for 1800 UI-heavy lines (77.7%% UI <= 2000), got %+v", vs)
		}

		// Exceeding UIMaxChangedLines=2000 fails.
		res.Entries[0].Additions = 1700
		res.TotalAdded = 2100
		res.TotalChangedLines = 2100
		if vs := Evaluate(res, cfg); !hasRule(vs, "max-changed-lines") {
			t.Fatalf("expected max-changed-lines when exceeding UIMaxChangedLines, got %+v", vs)
		}
	})

	t.Run("below_70_percent_uses_standard_max_changed_lines", func(t *testing.T) {
		cfg := config.Default()
		res := &DiffResult{
			Entries: []Entry{
				{Path: "web/styles.css", Status: "M", Additions: 690},
				{Path: "internal/api/handler.go", Status: "M", Additions: 610},
			},
			TotalAdded:        1300,
			TotalChangedLines: 1300,
		}
		if vs := Evaluate(res, cfg); !hasRule(vs, "max-changed-lines") {
			t.Fatalf("expected max-changed-lines when UI share < 70%%, got %+v", vs)
		}
	})

	t.Run("custom_ui_paths_and_disabled_max_changed_lines", func(t *testing.T) {
		cfg := config.Default()
		cfg.UIPaths = []string{"templates/**"}
		res := &DiffResult{
			Entries: []Entry{
				{Path: "templates/index.tmpl", Status: "A", Additions: 1500},
			},
			TotalAdded:        1500,
			TotalChangedLines: 1500,
		}
		if vs := Evaluate(res, cfg); len(vs) != 0 {
			t.Fatalf("expected custom UIPaths to use UIMaxChangedLines, got %+v", vs)
		}

		cfg.MaxChangedLines = 0
		res.Entries[0].Additions = 2500
		res.TotalAdded = 2500
		res.TotalChangedLines = 2500
		if vs := Evaluate(res, cfg); len(vs) != 0 {
			t.Fatalf("expected MaxChangedLines=0 to disable limit even when UI-heavy, got %+v", vs)
		}
	})
}

func TestEvaluateExplicitAllowedPathsPrecedence(t *testing.T) {
	t.Run("tests_allowed_by_default_and_non_global_allowed_overrides_default_protected", func(t *testing.T) {
		cfg := config.Default()
		res := &DiffResult{
			Entries: []Entry{
				{Path: "tests/integration/run.sh", Status: "A", Additions: 5},
			},
		}
		if vs := Evaluate(res, cfg); len(vs) != 0 {
			t.Fatalf("expected tests/** allowed by default, got %+v", vs)
		}

		// Global wildcard "**" does not override default protected_paths like packs/**.
		resPacks := &DiffResult{
			Entries: []Entry{{Path: "packs/golang/rule.go", Status: "M", Additions: 5}},
		}
		if vs := Evaluate(resPacks, cfg); !hasRule(vs, "protected-path") {
			t.Fatalf("expected global ** not to override packs/**, got %+v", vs)
		}

		// Explicit non-global allowed_paths overrides default protected_paths except workflows & config.
		cfg.AllowedPaths = []string{"packs/**", ".github/workflows/**", ".slophound.json"}
		if vs := Evaluate(resPacks, cfg); len(vs) != 0 {
			t.Fatalf("expected explicit packs/** to override default protected_paths, got %+v", vs)
		}

		for _, immutable := range []string{".github/workflows/ci.yml", ".slophound.json"} {
			immRes := &DiffResult{Entries: []Entry{{Path: immutable, Status: "M", Additions: 1}}}
			if vs := Evaluate(immRes, cfg); !hasRule(vs, "protected-path") {
				t.Fatalf("expected %s to remain protected-path, got %+v", immutable, vs)
			}
		}

		// Custom task protected_paths still block even when covered by explicit allowed_paths.
		cfg.ProtectedPaths = append(cfg.ProtectedPaths, "packs/golang/locked.go")
		lockedRes := &DiffResult{Entries: []Entry{{Path: "packs/golang/locked.go", Status: "M", Additions: 1}}}
		if vs := Evaluate(lockedRes, cfg); !hasRule(vs, "protected-path") {
			t.Fatalf("expected custom protected path to stay blocked, got %+v", vs)
		}
	})
}

func TestEvaluateWithOptionsSkipScopeVolumePreservesSecurity(t *testing.T) {
	noNodeTrue := true
	cfg := config.Default()
	cfg.NoNode = &noNodeTrue
	cfg.MaxFiles = 1
	cfg.MaxChangedLines = 1
	cfg.MaxTotalChangedLines = 1
	cfg.AllowedPaths = []string{"src/**"}

	res := &DiffResult{
		TrackedPaths: []string{"web/node_modules/x/index.js"},
		Entries: []Entry{
			{Path: ".github/workflows/ci.yml", Status: "M", Additions: 100},
			{Path: "go.mod", Status: "M", Additions: 5},
			{Path: "other/outside.go", Status: "A", Additions: 5},
			{Path: "src/link", NewMode: "120000", Status: "A"},
			{Path: "src/submod", NewMode: "160000", Status: "A"},
			{Path: "../escape.txt", Status: "A", Additions: 1},
			{Path: "src/package.json", Status: "A", Additions: 1},
		},
		TotalAdded:        112,
		TotalChangedLines: 112,
	}

	vs := EvaluateWithOptions(res, cfg, EvaluateOptions{SkipScopeVolume: true})

	for _, skipped := range []string{
		"protected-path", "held-path", "allowed-path",
		"max-files", "max-changed-lines", "max-total-changed-lines",
	} {
		if hasRule(vs, skipped) {
			t.Fatalf("expected %s skipped when SkipScopeVolume=true, got %+v", skipped, vs)
		}
	}
	for _, kept := range []string{"git-symlink", "git-submodule", "path-safety", "no-node"} {
		if !hasRule(vs, kept) {
			t.Fatalf("expected security invariant %s preserved under SkipScopeVolume=true, got %+v", kept, vs)
		}
	}
}

func TestEvaluateMaxChangedLinesVolumeBreakdown(t *testing.T) {
	cfg := config.Default()
	cfg.MaxChangedLines = 10

	res := &DiffResult{
		DiffSpec: "range:origin/main...HEAD",
		Entries: []Entry{
			{Path: "internal/svc/app.go", Status: "M", Additions: 15, Deletions: 40},
			{Path: "internal/svc/app_test.go", Status: "M", Additions: 25, Deletions: 5},
			{Path: "web/assets/logo.svg", Status: "A", Additions: 30},
			{Path: "custom.lock", Status: "M", Additions: 12},
		},
		TotalAdded:        82,
		TotalDeleted:      45,
		TotalChangedLines: 127,
	}

	vs := Evaluate(res, cfg)
	var msg string
	for _, v := range vs {
		if v.RuleID == "max-changed-lines" {
			msg = v.Message
			break
		}
	}
	if msg == "" {
		t.Fatalf("expected max-changed-lines violation, got %+v", vs)
	}
	for _, want := range []string{
		"15 added logic lines exceeds limit 10",
		"diff=range:origin/main...HEAD",
		"excluded: tests=25, assets=42, deletions=45",
		"SLOPHOUND_BASE=<ref> or --base <ref> if stacked",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("max-changed-lines message %q missing %q", msg, want)
		}
	}

	// Empty DiffSpec falls back to diff=none.
	res.DiffSpec = ""
	vsEmpty := Evaluate(res, cfg)
	var msgEmpty string
	for _, v := range vsEmpty {
		if v.RuleID == "max-changed-lines" {
			msgEmpty = v.Message
			break
		}
	}
	if !strings.Contains(msgEmpty, "diff=none;") {
		t.Fatalf("expected diff=none when DiffSpec empty, got %q", msgEmpty)
	}
}
