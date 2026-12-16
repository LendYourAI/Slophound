package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initPrePRGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitCLI(t, dir, "init", "-q")
	runGitCLI(t, dir, "config", "user.name", "Slophound Test")
	runGitCLI(t, dir, "config", "user.email", "test@slophound.local")
	runGitCLI(t, dir, "checkout", "-B", "main", "-q")

	writeRepoText(t, filepath.Join(dir, "go.mod"), "module github.com/acme/demo\n\ngo 1.21\n")
	writeRepoText(t, filepath.Join(dir, "pkg", "calc.go"), "package pkg\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n")
	writeRepoText(t, filepath.Join(dir, "pkg", "calc_test.go"), "package pkg\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	runGitCLI(t, dir, "checkout", "-q", "-b", "feat/85-prepr-gate")
	return dir
}

func writeRepoText(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiffCoverageGoCoverprofileAndLCOV(t *testing.T) {
	repo := initPrePRGitRepo(t)

	// Add production Go function, production TS file, and test files.
	writeRepoText(t, filepath.Join(repo, "pkg", "calc.go"), `package pkg

func Add(a, b int) int {
	return a + b
}

func Sub(a, b int) int {
	return a - b
}
`)
	writeRepoText(t, filepath.Join(repo, "pkg", "calc_test.go"), "package pkg\n\nfunc TestUntouched() {}\n")
	writeRepoText(t, filepath.Join(repo, "web", "app.ts"), "export function greet() {\n  return 'hi'\n}\n")
	writeRepoText(t, filepath.Join(repo, "web", "app.test.ts"), "test('x', () => {})\n")
	writeRepoText(t, filepath.Join(repo, "web", "app.spec.ts"), "test('y', () => {})\n")
	writeRepoText(t, filepath.Join(repo, "tests", "helper.go"), "package tests\nfunc H() int { return 1 }\n")

	runGitCLI(t, repo, "add", "-A")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: add sub and web greet")

	// Coverprofile with 0 hits on pkg/calc.go lines 7..9, plus 0 hits on excluded test files.
	zeroCov := strings.Join([]string{
		"mode: set",
		"github.com/acme/demo/pkg/calc.go:3.22,5.2 1 1",
		"github.com/acme/demo/pkg/calc.go:7.22,9.2 1 0",
		"github.com/acme/demo/pkg/calc_test.go:3.20,3.22 1 0",
		"github.com/acme/demo/tests/helper.go:2.14,2.28 1 0",
	}, "\n") + "\n"
	writeRepoText(t, filepath.Join(repo, "cov.out"), zeroCov)

	lcovZero := strings.Join([]string{
		"SF:web/app.ts",
		"DA:1,0",
		"DA:2,0",
		"end_of_record",
		"SF:web/app.test.ts",
		"DA:1,0",
		"end_of_record",
	}, "\n") + "\n"
	writeRepoText(t, filepath.Join(repo, "lcov.info"), lcovZero)

	rep, code, err := analyzeDiffCoverage(repo, "main", "HEAD", "cov.out", "lcov.info")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != 1 || rep.OK {
		t.Fatalf("expected code=1 OK=false, got code=%d rep=%+v", code, rep)
	}
	if len(rep.FlaggedFiles) != 2 || rep.FlaggedFiles[0] != "pkg/calc.go" || rep.FlaggedFiles[1] != "web/app.ts" {
		t.Fatalf("unexpected flagged files: %+v", rep.FlaggedFiles)
	}
	if rep.CoveredLines != 0 || rep.UncoveredLines != 5 {
		t.Fatalf("expected covered=0 uncovered=5, got %+v", rep)
	}

	// Non-zero hit on Sub passes diff coverage.
	passCov := strings.Join([]string{
		"mode: set",
		"github.com/acme/demo/pkg/calc.go:3.22,5.2 1 1",
		"github.com/acme/demo/pkg/calc.go:7.22,9.2 1 2",
	}, "\n") + "\n"
	writeRepoText(t, filepath.Join(repo, "cov-pass.out"), passCov)
	lcovPass := "SF:web/app.ts\nDA:1,1\nDA:2,0\nend_of_record\n"
	writeRepoText(t, filepath.Join(repo, "lcov-pass.info"), lcovPass)

	rep, code, err = analyzeDiffCoverage(repo, "main", "HEAD", "cov-pass.out", "lcov-pass.info")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != 0 || !rep.OK || rep.CoveredLines != 4 || rep.UncoveredLines != 1 {
		t.Fatalf("expected code=0 OK=true covered=4 uncovered=1, got code=%d rep=%+v", code, rep)
	}
}

func TestDiffCoverageNonExecutableDiffAndWindowsPaths(t *testing.T) {
	repo := initPrePRGitRepo(t)

	// Comment + type-only additions at top of pkg/calc.go (lines 1-4), leaving executable lines 6-8 untouched.
	writeRepoText(t, filepath.Join(repo, "pkg", "calc.go"), `// Package pkg provides math helpers.
package pkg

type Pair struct{ A, B int }

func Add(a, b int) int {
	return a + b
}
`)
	writeRepoText(t, filepath.Join(repo, "web", "app.ts"), "export const v = 1\n")
	runGitCLI(t, repo, "add", "-A")
	runGitCLI(t, repo, "commit", "-q", "-m", "docs: comment and type only")

	// Even with 0 hits on existing lines 6-8, comment/type-only diff lines must not false-fail diffcov.
	covWin := "mode: set\npkg\\calc.go:6.22,8.2 1 0\n"
	writeRepoText(t, filepath.Join(repo, "cov-nonexec.out"), covWin)
	rep, code, err := analyzeDiffCoverage(repo, "main", "HEAD", "cov-nonexec.out", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != 0 || !rep.OK || len(rep.Files) != 0 {
		t.Fatalf("expected non-executable diff to pass with 0 flagged files, got code=%d rep=%+v", code, rep)
	}

	// Windows backslash paths in both coverprofile and LCOV map cleanly to repo-relative forward-slash paths.
	writeRepoText(t, filepath.Join(repo, "pkg", "calc.go"), `// Package pkg provides math helpers.
package pkg

type Pair struct{ A, B int }

func Add(a, b int) int {
	return a + b
}

func Neg(a int) int {
	return -a
}
`)
	runGitCLI(t, repo, "add", "--", "pkg/calc.go")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: add Neg")

	covBackslash := "mode: set\ngithub.com/acme/demo\\pkg\\calc.go:10.20,12.2 1 0\n"
	writeRepoText(t, filepath.Join(repo, "cov-win.out"), covBackslash)
	lcovBackslash := "SF:web\\app.ts\nDA:1,1\nend_of_record\n"
	writeRepoText(t, filepath.Join(repo, "lcov-win.info"), lcovBackslash)

	rep, code, err = analyzeDiffCoverage(repo, "main", "HEAD", "cov-win.out", "lcov-win.info")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != 1 || rep.OK || len(rep.FlaggedFiles) != 1 || rep.FlaggedFiles[0] != "pkg/calc.go" {
		t.Fatalf("expected pkg/calc.go flagged and web/app.ts passing via backslash normalization, got code=%d rep=%+v", code, rep)
	}
	if rep.CoveredLines != 1 || rep.UncoveredLines != 3 {
		t.Fatalf("expected covered=1 uncovered=3, got %+v", rep)
	}
}

func TestDiffCoverageConfinementSymlinksAndTraversal(t *testing.T) {
	repo := initPrePRGitRepo(t)
	outsideDir := t.TempDir()
	outsideCov := filepath.Join(outsideDir, "outside.cov")
	writeRepoText(t, outsideCov, "mode: set\n")

	// Traversal and abs-outside-root rejected with exit 2.
	for _, badPath := range []string{"../outside.cov", outsideCov} {
		_, code, err := analyzeDiffCoverage(repo, "main", "HEAD", badPath, "")
		if code != 2 || err == nil {
			t.Fatalf("expected confinement error code=2 for %q, got code=%d err=%v", badPath, code, err)
		}
	}

	// Real file symlink and parent-dir symlink rejected when symlinks are supported.
	symFile := filepath.Join(repo, "sym.cov")
	if err := os.Symlink(outsideCov, symFile); err == nil {
		_, code, cErr := analyzeDiffCoverage(repo, "main", "HEAD", "sym.cov", "")
		if code != 2 || cErr == nil {
			t.Fatalf("expected symlink file rejection code=2, got code=%d err=%v", code, cErr)
		}
	}
	symParent := filepath.Join(repo, "symdir")
	if err := os.Symlink(outsideDir, symParent); err == nil {
		_, code, cErr := analyzeDiffCoverage(repo, "main", "HEAD", filepath.Join("symdir", "outside.cov"), "")
		if code != 2 || cErr == nil {
			t.Fatalf("expected symlink parent dir rejection code=2, got code=%d err=%v", code, cErr)
		}
	}
}

func TestRunPrePREndToEndAndCLIFlagMatrix(t *testing.T) {
	repo := initPrePRGitRepo(t)
	writeRepoText(t, filepath.Join(repo, "pkg", "calc.go"), `package pkg

func Add(a, b int) int {
	return a + b
}

func Mul(a, b int) int {
	return a * b
}
`)
	runGitCLI(t, repo, "add", "-A")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: add mul")

	// Stage artifacts outside git tracking so check stays clean (or inside .slophound/).
	artDir := t.TempDir()
	bodyPath := filepath.Join(artDir, "pr-body.md")
	writeRepoText(t, bodyPath, "## Summary\nAdd Mul helper.\n\nCloses #85\n")

	proofDir := filepath.Join(repo, ".slophound")
	writeRepoText(t, filepath.Join(proofDir, "proof.json"), `{"command":"go test ./...","exit_code":0,"stdout_sha256":"abc123","summary":"PASS: go test ./... (exit 0, 10ms)","duration_ms":10}`)
	writeRepoText(t, filepath.Join(proofDir, "cov.out"), "mode: set\ngithub.com/acme/demo/pkg/calc.go:7.22,9.2 1 1\n")

	// Help flag.
	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf}
	if rc := app.Run([]string{"pre-pr", "--help"}); rc != 0 || !strings.Contains(out.String(), "slophound pre-pr") {
		t.Fatalf("help rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	// CLI flag matrix: missing value, empty value, invalid format, unknown flag -> exit 2.
	badArgs := [][]string{
		{"pre-pr", "--base"},
		{"pre-pr", "--base="},
		{"pre-pr", "--proof="},
		{"pre-pr", "--coverprofile="},
		{"pre-pr", "--lcov="},
		{"pre-pr", "--format="},
		{"pre-pr", "--format=yaml"},
		{"pre-pr", "--unknown-flag"},
	}
	for _, argv := range badArgs {
		out.Reset()
		errBuf.Reset()
		if rc := app.Run(argv); rc != 2 {
			t.Fatalf("expected rc=2 for %v, got rc=%d out=%s err=%s", argv, rc, out.String(), errBuf.String())
		}
	}

	// Full passing pre-pr (--flag=val syntax, auto-detected branch/base/head, text output).
	out.Reset()
	errBuf.Reset()
	rc := app.Run([]string{
		"pre-pr",
		"--repo-dir=" + repo,
		"--title=feat(math): add mul helper",
		"--body-file=" + bodyPath,
		"--proof=.slophound/proof.json",
		"--coverprofile=.slophound/cov.out",
	})
	if rc != 0 || !strings.Contains(out.String(), "pre-pr: PASS |") {
		t.Fatalf("expected rc=0 PASS, got rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	// JSON format output.
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{
		"pre-pr",
		"--repo-dir", repo,
		"--title", "feat(math): add mul helper",
		"--body-file", bodyPath,
		"--proof", ".slophound/proof.json",
		"--coverprofile", ".slophound/cov.out",
		"--format", "json",
	})
	if rc != 0 {
		t.Fatalf("json pre-pr rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
	var rep PrePRReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal json report: %v\n%s", err, out.String())
	}
	if !rep.OK || len(rep.Stages) != 3 || rep.DiffCov == nil || rep.DiffCov.CoveredLines != 3 {
		t.Fatalf("unexpected json report: %+v", rep)
	}

	// Zero-coverage coverprofile fails gate (exit 1).
	writeRepoText(t, filepath.Join(proofDir, "cov-zero.out"), "mode: set\ngithub.com/acme/demo/pkg/calc.go:7.22,9.2 1 0\n")
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{
		"pre-pr",
		"--repo-dir", repo,
		"--coverprofile", ".slophound/cov-zero.out",
	})
	if rc != 1 || !strings.Contains(out.String(), "pre-pr: FAIL |") || !strings.Contains(out.String(), "[DIFF-COV] pkg/calc.go") {
		t.Fatalf("expected rc=1 DIFF-COV fail, got rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	// Check-stage slop finding fails gate (exit 1).
	writeRepoText(t, filepath.Join(repo, "pkg", "calc.go"), "package pkg\n\nfunc Mul(a, b int) int {\n\tpanic(\"boom\")\n}\n")
	runGitCLI(t, repo, "add", "--", "pkg/calc.go")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: prod panic")
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{"pre-pr", "--repo-dir", repo})
	if rc != 1 || !strings.Contains(out.String(), "pre-pr: FAIL |") || !strings.Contains(out.String(), "GO-PROD-PANIC") {
		t.Fatalf("expected rc=1 check fail, got rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
}
