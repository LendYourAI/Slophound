package gitdiff

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/config"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitMust(t, dir, "init", "-q")
	runGitMust(t, dir, "config", "user.name", "Slophound Test")
	runGitMust(t, dir, "config", "user.email", "test@slophound.local")
	runGitMust(t, dir, "checkout", "-B", "main", "-q")
	return dir
}

func runGitMust(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func hasRule(violations []Violation, ruleID string) bool {
	for _, v := range violations {
		if v.RuleID == ruleID {
			return true
		}
	}
	return false
}

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pat  string
		path string
		want bool
	}{
		{"src/**", "src/a.go", true},
		{"src/**", "src/a/b/c.go", true},
		{"src/**", "src", false},
		{"**/*.lock", "go.lock", true},
		{"**/*.lock", "a/b/yarn.lock", true},
		{"**/*.lock", "lock", false},
		{"src/*.go", "src/main.go", true},
		{"src/*.go", "src/sub/main.go", false},
		{"src/?.go", "src/a.go", true},
		{"src/?.go", "src/ab.go", false},
		{"src/?.go", "src//.go", false},
		{"file[1].txt", "file[1].txt", true},
		{"file[1].txt", "file1.txt", false},
		{"docs/", "docs/arch.md", true},
		{"src/", "src", false},
		{"**/*", "abc", true},
	}
	for _, tc := range cases {
		if got := MatchGlob(tc.pat, tc.path); got != tc.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", tc.pat, tc.path, got, tc.want)
		}
	}
}

func TestParseUnifiedHunksEdgeCases(t *testing.T) {
	t.Run("embedded_cr_does_not_strip_plus_and_plus_plus_plus_inside_hunk_preserved", func(t *testing.T) {
		patch := "diff --git a/src/demo.txt b/src/demo.txt\n" +
			"index 1111111..2222222 100644\n" +
			"--- a/src/demo.txt\n" +
			"+++ b/src/demo.txt\n" +
			"@@ -1,0 +1,4 @@\n" +
			"+++ literal_triple_plus\n" +
			"+first\r+second\n" +
			"+crlf_line\r\n" +
			"+final_no_nl\n" +
			"\\ No newline at end of file\n"

		known := map[string]bool{"src/demo.txt": true}
		got := ParseUnifiedHunks("", []byte(patch), known)
		want := []AddedLine{
			{Path: "src/demo.txt", Line: 1, Text: "++ literal_triple_plus"},
			{Path: "src/demo.txt", Line: 2, Text: "first\r+second"},
			{Path: "src/demo.txt", Line: 3, Text: "crlf_line"},
			{Path: "src/demo.txt", Line: 4, Text: "final_no_nl"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseUnifiedHunks mismatch:\ngot:  %#v\nwant: %#v", got, want)
		}
	})

	t.Run("hunk_boundary_stops_before_next_file_header", func(t *testing.T) {
		patch := "diff --git a/src/a.txt b/src/a.txt\n" +
			"--- a/src/a.txt\n" +
			"+++ b/src/a.txt\n" +
			"@@ -1 +1 @@\n" +
			"-old\n" +
			"\\ No newline at end of file\n" +
			"+new\n" +
			"\\ No newline at end of file\n" +
			"diff --git a/src/b.txt b/src/b.txt\n" +
			"--- /dev/null\n" +
			"+++ b/src/b.txt\n" +
			"@@ -0,0 +1 @@\n" +
			"+hello\n"
		known := map[string]bool{"src/a.txt": true, "src/b.txt": true}
		got := ParseUnifiedHunks("", []byte(patch), known)
		want := []AddedLine{
			{Path: "src/a.txt", Line: 1, Text: "new"},
			{Path: "src/b.txt", Line: 1, Text: "hello"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseUnifiedHunks mismatch:\ngot:  %#v\nwant: %#v", got, want)
		}
	})
}

func TestInspectAndEvaluateRenameBypass(t *testing.T) {
	dir := initTestRepo(t)
	writeTestFile(t, dir, ".slophound.json", `{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": ["protected/**"],
  "held_paths": ["**/*.lock"]
}`)
	writeTestFile(t, dir, "protected/secret.txt", "rule\n")
	writeTestFile(t, dir, "src/base.txt", "ok\n")
	runGitMust(t, dir, "add", "-A")
	runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

	runGitMust(t, dir, "checkout", "-q", "-b", "feat/1-rename-bypass")
	runGitMust(t, dir, "mv", "--", "protected/secret.txt", "src/innocent.txt")
	runGitMust(t, dir, "commit", "-q", "-m", "feat: rename bypass")

	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	res, err := Inspect(Options{RepoDir: dir, BaseRef: "main", HeadRef: "HEAD"})
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	violations := Evaluate(res, cfg)
	if !hasRule(violations, "protected-path") {
		t.Fatalf("expected protected-path violation for previous_filename, got %+v", violations)
	}
	foundPrev := false
	for _, v := range violations {
		if v.Path == "protected/secret.txt" {
			foundPrev = true
		}
	}
	if !foundPrev {
		t.Fatalf("expected violation path protected/secret.txt, got %+v", violations)
	}
}

func TestInspectRejectsSymlinkAndSubmodule(t *testing.T) {
	t.Run("symlink_120000", func(t *testing.T) {
		dir := initTestRepo(t)
		writeTestFile(t, dir, "src/ok.txt", "ok\n")
		runGitMust(t, dir, "add", "-A")
		runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

		cmd := exec.Command("git", "-C", dir, "hash-object", "-w", "--stdin")
		cmd.Stdin = strings.NewReader(".github/workflows/ci.yml")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("hash-object: %v", err)
		}
		blob := strings.TrimSpace(string(out))
		runGitMust(t, dir, "update-index", "--add", "--cacheinfo", "120000", blob, "src/evil-link")

		res, err := Inspect(Options{RepoDir: dir, Staged: true})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		violations := Evaluate(res, config.Default())
		if !hasRule(violations, "git-symlink") {
			t.Fatalf("expected git-symlink violation, got %+v", violations)
		}
	})

	t.Run("submodule_160000", func(t *testing.T) {
		dir := initTestRepo(t)
		writeTestFile(t, dir, "src/ok.txt", "ok\n")
		runGitMust(t, dir, "add", "-A")
		runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

		headSHA := runGitMust(t, dir, "rev-parse", "HEAD")
		runGitMust(t, dir, "update-index", "--add", "--cacheinfo", "160000", headSHA, "src/submod")

		res, err := Inspect(Options{RepoDir: dir, Staged: true})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		violations := Evaluate(res, config.Default())
		if !hasRule(violations, "git-submodule") {
			t.Fatalf("expected git-submodule violation, got %+v", violations)
		}
	})
}

func TestInspectSpacesAndLeadingDashFilenames(t *testing.T) {
	dir := initTestRepo(t)
	writeTestFile(t, dir, "src/base.txt", "base\n")
	runGitMust(t, dir, "add", "-A")
	runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

	writeTestFile(t, dir, "src/with spaces.txt", "line one\n+++ literal\n")
	writeTestFile(t, dir, "src/-leading-dash.txt", "dash line\n")
	runGitMust(t, dir, "add", "--", "src/with spaces.txt", "src/-leading-dash.txt")

	res, err := Inspect(Options{RepoDir: dir, Staged: true})
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("expected 2 entries, got %+v", res.Entries)
	}
	violations := Evaluate(res, config.Default())
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", violations)
	}

	gotPaths := map[string]bool{}
	for _, al := range res.AddedLines {
		gotPaths[al.Path] = true
	}
	if !gotPaths["src/with spaces.txt"] || !gotPaths["src/-leading-dash.txt"] {
		t.Fatalf("missing added lines for special filenames: %+v", res.AddedLines)
	}
}

func TestEvaluateNoNodeAndLimits(t *testing.T) {
	t.Run("no_node_rejects_package_json_and_node_modules", func(t *testing.T) {
		dir := initTestRepo(t)
		writeTestFile(t, dir, "src/ok.txt", "ok\n")
		runGitMust(t, dir, "add", "-A")
		runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

		writeTestFile(t, dir, "src/package.json", "{}\n")
		writeTestFile(t, dir, "src/node_modules/pkg/index.js", "x\n")
		runGitMust(t, dir, "add", "-A")

		res, err := Inspect(Options{RepoDir: dir, Staged: true})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		violations := Evaluate(res, config.Default())
		if !hasRule(violations, "no-node") {
			t.Fatalf("expected no-node violation, got %+v", violations)
		}
	})

	t.Run("max_files_and_max_changed_lines", func(t *testing.T) {
		dir := initTestRepo(t)
		writeTestFile(t, dir, "src/base.txt", "ok\n")
		runGitMust(t, dir, "add", "-A")
		runGitMust(t, dir, "commit", "-q", "-m", "chore: base")

		writeTestFile(t, dir, "src/a.txt", "1\n2\n3\n4\n5\n")
		writeTestFile(t, dir, "src/b.txt", "1\n2\n")
		runGitMust(t, dir, "add", "-A")

		cfg := config.Default()
		cfg.MaxFiles = 1
		cfg.MaxChangedLines = 4

		res, err := Inspect(Options{RepoDir: dir, Staged: true})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		violations := Evaluate(res, cfg)
		if !hasRule(violations, "max-files") {
			t.Fatalf("expected max-files violation, got %+v", violations)
		}
		if !hasRule(violations, "max-changed-lines") {
			t.Fatalf("expected max-changed-lines violation, got %+v", violations)
		}
	})
}

func TestInspectRejectsDashRef(t *testing.T) {
	dir := initTestRepo(t)
	if _, err := Inspect(Options{RepoDir: dir, BaseRef: "--exec=evil"}); err == nil {
		t.Fatalf("expected error for leading dash --base ref")
	}
}
