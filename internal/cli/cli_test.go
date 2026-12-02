package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initCLIRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitCLI(t, dir, "init", "-q")
	runGitCLI(t, dir, "config", "user.name", "Slophound Test")
	runGitCLI(t, dir, "config", "user.email", "test@slophound.local")
	runGitCLI(t, dir, "checkout", "-B", "main", "-q")
	return dir
}

func runGitCLI(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", full...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
}

func writeFileCLI(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestVersionHelpAndPlaceholders(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	if code := app.Run([]string{"--version"}); code != 0 {
		t.Fatalf("--version code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), Version) {
		t.Fatalf("expected version %q in %q", Version, out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"--help"}); code != 0 {
		t.Fatalf("--help code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "check") {
		t.Fatalf("expected check in help output: %q", out.String())
	}

	for _, cmd := range []string{"init", "sweep", "claim", "ping", "pause", "pr-meta", "contract", "verify", "sync", "status", "hook", "review-pack", "doctor"} {
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{cmd}); code != 2 {
			t.Fatalf("placeholder %q exit code = %d, want 2", cmd, code)
		}
		if !strings.Contains(errBuf.String(), "not yet implemented") {
			t.Fatalf("placeholder %q stderr = %q", cmd, errBuf.String())
		}
	}
}

func TestCheckFormatsTextJSONGitHub(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, "go.mod", "module example.com/test\n\ngo 1.21\n")
	writeFileCLI(t, dir, "src/main.go", "package main\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	secretTok := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz123456"
	writeFileCLI(t, dir, "src/leak.go", "package main\nvar tok = \""+secretTok+"\"\n")
	runGitCLI(t, dir, "add", "--", "src/leak.go")

	t.Run("text_format_returns_1", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--format", "text"})
		if code != 1 {
			t.Fatalf("code = %d, want 1 (stderr=%s)", code, errBuf.String())
		}
		got := out.String()
		if !strings.Contains(got, "[github-token] src/leak.go:2") {
			t.Fatalf("unexpected text output: %q", got)
		}
		if strings.Contains(got, secretTok) {
			t.Fatalf("text output leaked secret value!")
		}
		if !strings.Contains(got, "stacks=go") {
			t.Fatalf("expected stacks=go in summary: %q", got)
		}
	})

	t.Run("json_format_returns_1", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--format", "json"})
		if code != 1 {
			t.Fatalf("code = %d, want 1", code)
		}
		if strings.Contains(out.String(), secretTok) {
			t.Fatalf("JSON output leaked secret value!")
		}
		var rep Report
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if rep.OK || rep.Summary.FindingCount != 1 || len(rep.Findings) != 1 {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if rep.Findings[0].RuleID != "github-token" || rep.Findings[0].Line != 2 {
			t.Fatalf("unexpected finding: %+v", rep.Findings[0])
		}
	})

	t.Run("github_format_and_step_summary", func(t *testing.T) {
		summaryFile := filepath.Join(t.TempDir(), "summary.md")
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf, StepSummaryPath: summaryFile}
		code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--format", "github"})
		if code != 1 {
			t.Fatalf("code = %d, want 1 (stderr=%s)", code, errBuf.String())
		}
		got := out.String()
		if !strings.Contains(got, "::error file=src/leak.go,line=2,title=[github-token]::") {
			t.Fatalf("unexpected github annotation: %q", got)
		}
		if strings.Contains(got, secretTok) {
			t.Fatalf("github output leaked secret value!")
		}

		sumBytes, err := os.ReadFile(summaryFile)
		if err != nil {
			t.Fatalf("read GITHUB_STEP_SUMMARY: %v", err)
		}
		sumStr := string(sumBytes)
		if !strings.Contains(sumStr, "### Slophound Check Summary") || !strings.Contains(sumStr, "`github-token`") {
			t.Fatalf("unexpected step summary: %q", sumStr)
		}
		if strings.Contains(sumStr, secretTok) {
			t.Fatalf("step summary leaked secret value!")
		}
	})

	t.Run("passing_check_returns_0_with_empty_json_findings", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--skip-secrets", "--format", "json"})
		if code != 0 {
			t.Fatalf("code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), `"findings": []`) {
			t.Fatalf("expected non-null empty findings array in JSON: %s", out.String())
		}
	})
}

func TestCheckInvalidFormatReturns2(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf}
	if code := app.Run([]string{"check", "--format", "xml"}); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
}
