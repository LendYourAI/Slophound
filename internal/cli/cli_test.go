package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

type doctorMockRunner struct {
	failGit bool
	failGH  bool
}

func (d doctorMockRunner) Run(_ string, _ []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		if d.failGit {
			return nil, []byte("git not found"), errors.New("not found")
		}
		return []byte("git version 2.45.0\n"), nil, nil
	}
	if name == "gh" {
		if d.failGH {
			return nil, []byte("not logged in"), errors.New("exit status 1")
		}
		return []byte("Logged in to github.com\n"), nil, nil
	}
	return nil, nil, nil
}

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

func TestVersionHelpAndAllCommandsWired(t *testing.T) {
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
	allCmds := []string{
		"init", "sweep", "claim", "quick", "ping", "pause", "status", "board",
		"check", "rules", "explain", "context", "pr-meta", "review", "review-pack", "review-gate", "mcp", "contract", "plan", "verify",
		"sync", "deinit", "remove", "hook", "doctor", "update", "upgrade", "self-update", "uninstall", "self-uninstall",
	}
	for _, cmd := range allCmds {
		if cmd != "remove" && cmd != "self-uninstall" && cmd != "self-update" && !strings.Contains(out.String(), cmd) {
			t.Fatalf("expected %q in help output: %q", cmd, out.String())
		}
		var hOut, hErr bytes.Buffer
		hApp := NewApp(&hOut, &hErr)
		if code := hApp.Run([]string{cmd, "--help"}); code != 0 {
			t.Fatalf("%s --help code = %d, want 0 (stderr=%s)", cmd, code, hErr.String())
		}
		if strings.Contains(hErr.String(), "not yet implemented") {
			t.Fatalf("%s still reports placeholder error: %s", cmd, hErr.String())
		}
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"--unknown-flag"}); code != 2 {
		t.Fatalf("unknown flag code = %d, want 2", code)
	}
}

func TestDoctorTextJSONAndFailures(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, "go.mod", "module example.com/doc\n\ngo 1.21\n")
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"packs":["go"]}`)
	writeFileCLI(t, repo, "AGENTS.md", "# AGENTS\n")

	var out, errBuf bytes.Buffer
	app := &App{
		Stdout: &out,
		Stderr: &errBuf,
		Runner: doctorMockRunner{},
	}
	start := time.Now()
	code := app.Run([]string{"doctor", "--repo-dir", repo})
	elapsed := time.Since(start)
	if code != 0 {
		t.Fatalf("doctor code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("doctor took %v, expected <1s", elapsed)
	}
	if !strings.Contains(out.String(), "HEALTHY") || !strings.Contains(out.String(), "gh_auth") {
		t.Fatalf("unexpected doctor text output:\n%s", out.String())
	}

	// JSON output with gh auth warn still exits 0.
	out.Reset()
	errBuf.Reset()
	app.Runner = doctorMockRunner{failGH: true}
	code = app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"})
	if code != 0 {
		t.Fatalf("doctor json code = %d, want 0", code)
	}
	var rep DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid doctor JSON: %v", err)
	}
	if !rep.OK || len(rep.Checks) < 6 {
		t.Fatalf("unexpected doctor report: %+v", rep)
	}

	// Invalid .slophound.json or missing git causes exit 1.
	writeFileCLI(t, repo, ".slophound.json", "{bad json")
	out.Reset()
	errBuf.Reset()
	app.Runner = doctorMockRunner{failGit: true}
	code = app.Run([]string{"doctor", "--repo-dir", repo})
	if code != 1 {
		t.Fatalf("doctor failure code = %d, want 1", code)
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

func TestCheckEndToEndSlopAndAutoDetectedPacksGitHubFormat(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, "go.mod", "module example.com/e2e\n\ngo 1.21\n")
	writeFileCLI(t, dir, "requirements.txt", "pytest==8.0.0\n")
	writeFileCLI(t, dir, "Cargo.toml", "[package]\nname = \"e2e\"\nversion = \"0.1.0\"\n")
	writeFileCLI(t, dir, "tsconfig.json", "{}\n")
	writeFileCLI(t, dir, "src/base.go", "package base\n// slophound-ignore: GO-TODO-CONTEXT tracked in follow-up\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	// Add files with universal slop + pack findings (plus one disk-suppressed line).
	writeFileCLI(t, dir, "src/base.go", "package base\n// slophound-ignore: GO-TODO-CONTEXT tracked in follow-up\nfunc f() { _ = context.TODO() }\n")
	writeFileCLI(t, dir, "src/worker.go", "package worker\nfunc run() {\n\tpanic(\"bad\")\n}\n")
	writeFileCLI(t, dir, "src/job.py", "import subprocess\nsubprocess.run('ls', shell=True)\n")
	writeFileCLI(t, dir, "src/lib.rs", "pub fn val(x: Option<i32>) -> i32 { x.unwrap() }\n")
	writeFileCLI(t, dir, "src/app.ts", "// @ts-ignore\nexport const x: any = 1;\n")
	runGitCLI(t, dir, "add", "-A")

	summaryFile := filepath.Join(t.TempDir(), "summary.md")
	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf, StepSummaryPath: summaryFile}
	code := app.Run([]string{
		"check",
		"--repo-dir", dir,
		"--staged",
		"--allowed", "src/**",
		"--format", "github",
	})
	if code != 1 {
		t.Fatalf("code = %d, want 1 (stderr=%s, stdout=%s)", code, errBuf.String(), out.String())
	}

	got := out.String()
	wantAnnotations := []string{
		"::error file=src/app.ts,line=1,title=[SLOP-SILENCE]::",
		"::error file=src/worker.go,line=3,title=[GO-PROD-PANIC]::",
		"::error file=src/job.py,line=2,title=[PY-SHELL-INJECT]::",
		"::error file=src/lib.rs,line=1,title=[RS-UNWRAP]::",
		"::error file=src/app.ts,line=2,title=[TS-ANY]::",
	}
	for _, want := range wantAnnotations {
		if !strings.Contains(got, want) {
			t.Fatalf("missing annotation %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "GO-TODO-CONTEXT") {
		t.Fatalf("expected disk-based preceding slophound-ignore to suppress GO-TODO-CONTEXT, got:\n%s", got)
	}

	// Verify --skip-slop and --skip-packs isolate engines cleanly.
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{
		"check",
		"--repo-dir", dir,
		"--staged",
		"--allowed", "src/**",
		"--skip-slop",
		"--skip-packs",
		"--format", "json",
	})
	if code != 0 {
		t.Fatalf("expected code 0 with --skip-slop --skip-packs, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// Verify unknown --pack fails with exit code 2.
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{
		"check",
		"--repo-dir", dir,
		"--staged",
		"--pack", "nonexistent-pack",
	})
	if code != 2 {
		t.Fatalf("expected code 2 for unknown --pack, got %d", code)
	}
}

func TestCheckPHPVanillaConfigExceptionsAndExit2(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, "composer.json", "{}\n")
	writeFileCLI(t, dir, "guardrails.config.php", "<?php\ndeclare(strict_types=1);\nreturn ['dependsOn' => ['Billing' => ['Auth']]];\n")
	writeFileCLI(t, dir, ".slophound.json", `{
  "version": 1,
  "allowed_paths": ["src/**", "guardrails.exceptions"],
  "protected_paths": [],
  "held_paths": []
}
`)
	writeFileCLI(t, dir, "src/Base.php", "<?php\ndeclare(strict_types=1);\nfinal class Base {}\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	// Add non-final class -> fails with exit 1 [final-class].
	writeFileCLI(t, dir, "src/Legacy.php", "<?php\ndeclare(strict_types=1);\nclass Legacy {}\n")
	runGitCLI(t, dir, "add", "--", "src/Legacy.php")

	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf}
	code := app.Run([]string{"check", "--repo-dir", dir, "--staged"})
	if code != 1 || !strings.Contains(out.String(), "[final-class]") {
		t.Fatalf("expected exit 1 with [final-class], got code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// Suppress via guardrails.exceptions -> passes with exit 0.
	writeFileCLI(t, dir, "guardrails.exceptions", "./src/Legacy.php:1-5 final-class #15: temporary adapter\n")
	runGitCLI(t, dir, "add", "--", "guardrails.exceptions")
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"check", "--repo-dir", dir, "--staged"})
	if code != 0 {
		t.Fatalf("expected exit 0 after guardrails.exceptions suppression, got code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// Malformed guardrails.exceptions -> fails with exit 2.
	writeFileCLI(t, dir, "guardrails.exceptions", "src/Legacy.php malformed line without range\n")
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"check", "--repo-dir", dir, "--staged"})
	if code != 2 || !strings.Contains(errBuf.String(), "guardrails.exceptions") {
		t.Fatalf("expected exit 2 on malformed guardrails.exceptions, got code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
}

func TestCheckSurfacePacksConfigTamperAndCustomRules(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, ".slophound.json", `{
  "version": 1,
  "allowed_paths": ["**"],
  "protected_paths": [],
  "held_paths": [],
  "require_sha_pins": true,
  "custom_rules": [
    {
      "id": "CUSTOM-NO-PRINTLN",
      "message": "use structured logger instead of fmt.Println",
      "glob": "src/**/*.go",
      "pattern": "\\bfmt\\.Println\\(",
      "severity": "error"
    }
  ]
}
`)
	writeFileCLI(t, dir, "migrations/0001_init.sql", "CREATE TABLE items (id BIGINT);\n")
	writeFileCLI(t, dir, ".github/workflows/ci.yml", "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	writeFileCLI(t, dir, "tsconfig.json", "{\n  \"compilerOptions\": {\n    \"strict\": false\n  }\n}\n")
	writeFileCLI(t, dir, "migrations/0001_init.sql", "CREATE TABLE items (id BIGINT);\nDROP TABLE items;\n")
	writeFileCLI(t, dir, ".github/workflows/ci.yml", "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n      - run: echo \"${{ github.event.pull_request.title }}\"\n")
	writeFileCLI(t, dir, "src/log.go", "package src\nimport \"fmt\"\nfunc hi() { fmt.Println(\"hi\") }\n")
	runGitCLI(t, dir, "add", "-A")

	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf}
	code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--format", "text"})
	if code != 1 {
		t.Fatalf("expected code 1, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	got := out.String()
	for _, want := range []string{
		"[SLOP-CONFIG-WEAKEN]",
		"[SQL-MIGRATION-IMMUTABLE]",
		"[SQL-DESTRUCTIVE-DDL]",
		"[GHA-UNPINNED-ACTION]",
		"[GHA-SCRIPT-INJECT]",
		"[CUSTOM-NO-PRINTLN]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %s in check output:\n%s", want, got)
		}
	}
}

func TestCLIMCPServerAndDoctorChecks(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, "go.mod", "module example.com/mcptest\n\ngo 1.21\n")
	writeFileCLI(t, dir, "src/ok.go", "package src\nfunc OK() int { return 1 }\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	// Before hook install: doctor shows warn for claude_hooks and mcp_config.
	var docOut, docErr bytes.Buffer
	docApp := &App{Stdout: &docOut, Stderr: &docErr}
	_ = docApp.Run([]string{"doctor", "--repo-dir", dir, "--format", "json"})
	if !strings.Contains(docOut.String(), `"claude_hooks"`) || !strings.Contains(docOut.String(), `"mcp_config"`) {
		t.Fatalf("doctor missing claude_hooks/mcp_config checks:\n%s", docOut.String())
	}

	// Install --claude --cursor via CLI hook subcommand.
	var hkOut, hkErr bytes.Buffer
	hkApp := &App{Stdout: &hkOut, Stderr: &hkErr}
	if code := hkApp.Run([]string{"hook", "install", "--claude", "--cursor", "--repo-dir", dir}); code != 0 {
		t.Fatalf("hook install --claude --cursor code=%d err=%s", code, hkErr.String())
	}

	docOut.Reset()
	_ = docApp.Run([]string{"doctor", "--repo-dir", dir, "--format", "json"})
	var rep DoctorReport
	if err := json.Unmarshal(docOut.Bytes(), &rep); err != nil {
		t.Fatalf("invalid doctor JSON: %v", err)
	}
	seenOK := map[string]bool{}
	for _, c := range rep.Checks {
		if c.Status == "ok" {
			seenOK[c.Name] = true
		}
		if c.Name == "claude_hook_drift" {
			t.Fatalf("unexpected claude_hook_drift warning after fresh hook install --claude: %+v", c)
		}
	}
	if !seenOK["claude_hooks"] || !seenOK["mcp_config"] {
		t.Fatalf("expected claude_hooks and mcp_config ok after install, got %+v", rep.Checks)
	}

	// Stage a violating Go change and query via `slophound mcp` stdio loop.
	writeFileCLI(t, dir, "src/bad.go", "package src\nfunc Bad() { panic(\"boom\") }\n")
	runGitCLI(t, dir, "add", "src/bad.go")

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_check","arguments":{"staged":true,"skip_paths":true,"format":"text"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_doctor","arguments":{"format":"json"}}}`,
	}, "\n") + "\n"

	var mcpOut, mcpErr bytes.Buffer
	mcpApp := &App{Stdin: strings.NewReader(reqs), Stdout: &mcpOut, Stderr: &mcpErr}
	if code := mcpApp.Run([]string{"mcp", "--repo-dir", dir}); code != 0 {
		t.Fatalf("mcp code=%d err=%s", code, mcpErr.String())
	}
	lines := strings.Split(strings.TrimSpace(mcpOut.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses, got %d:\n%s", len(lines), mcpOut.String())
	}
	if !strings.Contains(lines[1], `"isError":true`) || !strings.Contains(lines[1], "GO-PROD-PANIC") {
		t.Fatalf("expected slophound_check MCP tool to surface GO-PROD-PANIC: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"isError":false`) || !strings.Contains(lines[2], "mcp_config") {
		t.Fatalf("expected slophound_doctor MCP tool output, got: %s", lines[2])
	}
}

type mockCLIBoardRunner struct {
	dirs []string
}

func (m *mockCLIBoardRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		m.dirs = append(m.dirs, dir)
		return board.ExecRunner{}.Run(dir, stdin, name, args...)
	}
	joined := name + " " + strings.Join(args, " ")
	switch {
	case strings.Contains(joined, "gh api user"):
		return []byte(`{"login":"reviewer-bot"}`), nil, nil
	case strings.Contains(joined, "gh issue list"):
		return []byte(`[{"number":29,"title":"feat: mcp","labels":[{"name":"status:ready"}]}]`), nil, nil
	case strings.Contains(joined, "gh pr list"):
		return []byte(`[]`), nil, nil
	case strings.Contains(joined, "gh pr view 34") && strings.Contains(joined, "reviews,comments"):
		return []byte(`{"number":34,"url":"https://github.com/acme/demo/pull/34","headRefOid":"abcdef1234567","labels":[],"reviews":[{"submittedAt":"2026-12-02T01:00:00Z","body":"## Independent AI PR Review\n\n**Review Round:** 1\n**Checked Head:** abcdef1234567\n**Verdict:** ` + "`APPROVE`" + `\n\n### Findings\nNone.\n","commit":{"oid":"abcdef1234567"}}],"comments":[]}`), nil, nil
	case strings.Contains(joined, "gh pr view 34"):
		return []byte(`{"number":34,"title":"feat(mcp): test","body":"## Summary\nCloses #29\nAdd MCP.\n\n## Verification\nRAN: go test\nRESULT: pass\nTESTS: pass\nSEEDS: n/a\nNOT RUN: none\n","author":{"login":"author-dev"},"baseRefName":"main","headRefName":"feat/29-mcp","headRefOid":"abcdef1234567","labels":[]}`), nil, nil
	case strings.Contains(joined, "gh pr diff 34"):
		return []byte("diff --git a/a.go b/a.go\n+package main\n"), nil, nil
	default:
		return nil, []byte("unexpected call: " + joined), nil
	}
}

func TestCLIMCPStatusReviewPackAndReviewGateBridge(t *testing.T) {
	dir := initCLIRepo(t)
	runGitCLI(t, dir, "remote", "add", "origin", "https://github.com/acme/demo.git")

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_review_pack","arguments":{"pr":34}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_review_gate","arguments":{"pr":34}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_review_gate","arguments":{"pr":34,"max_rounds":0}}}`,
	}, "\n") + "\n"

	var out, errBuf bytes.Buffer
	runner := &mockCLIBoardRunner{}
	app := &App{
		Stdin:   strings.NewReader(reqs),
		Stdout:  &out,
		Stderr:  &errBuf,
		Runner:  runner,
		WorkDir: dir,
	}
	if code := app.Run([]string{"mcp"}); code != 0 {
		t.Fatalf("mcp code=%d err=%s", code, errBuf.String())
	}
	if len(runner.dirs) == 0 {
		t.Fatalf("expected MCP bridge to forward confined WorkDir to git repo resolution")
	}
	for _, gotDir := range runner.dirs {
		if filepath.Clean(gotDir) == "." {
			t.Fatalf("expected resolved temp dir WorkDir, got %q", gotDir)
		}
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d responses, want 4:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"isError":false`) || !strings.Contains(lines[0], "feat: mcp") {
		t.Fatalf("slophound_status failed via bridge: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"isError":false`) || !strings.Contains(lines[1], "acme/demo#34") {
		t.Fatalf("slophound_review_pack failed via bridge: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"isError":false`) || !strings.Contains(lines[2], `\"status\": \"PASS\"`) {
		t.Fatalf("slophound_review_gate failed via bridge: %s", lines[2])
	}
	if !strings.Contains(lines[3], `-32602`) || !strings.Contains(lines[3], "max_rounds must be a positive integer") {
		t.Fatalf("expected -32602 for max_rounds=0, got: %s", lines[3])
	}
}

func TestComputeNextHintAndBareCLINext(t *testing.T) {
	// 1. Uninitialized repo suggests slophound init.
	empty := t.TempDir()
	if got := ComputeNextHint(empty, doctorMockRunner{}, nil); !strings.Contains(got, "slophound init") {
		t.Fatalf("expected init hint on empty dir, got %q", got)
	}

	// Bare CLI prints Next: hint on stderr alongside usage.
	var bareOut, bareErr bytes.Buffer
	bareApp := &App{Stdout: &bareOut, Stderr: &bareErr, Runner: doctorMockRunner{}, WorkDir: empty}
	if code := bareApp.Run(nil); code != 2 {
		t.Fatalf("bare Run code = %d, want 2", code)
	}
	if !strings.Contains(bareErr.String(), "Next: Run 'slophound init'") {
		t.Fatalf("expected Next: hint in bare usage stderr, got:\n%s", bareErr.String())
	}

	// 2. Initialized repo with ready issue recommends slophound claim <N>.
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, ".slophound.json", `{"packs":["go"]}`+"\n")
	runGitCLI(t, dir, "add", ".slophound.json")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: init")
	rep := &board.StatusReport{
		Issues: []board.StatusIssue{{Number: 42, Status: "status:ready"}},
	}
	if got := ComputeNextHint(dir, board.ExecRunner{}, rep); !strings.Contains(got, "slophound claim 42") {
		t.Fatalf("expected claim 42 hint, got %q", got)
	}

	// 3. Initialized clean main with 0 open tasks & PLAN.md recommends create-tasks; without PLAN.md recommends shape-plan.
	noPlan := ComputeNextHint(dir, board.ExecRunner{}, &board.StatusReport{})
	if !strings.Contains(noPlan, "shape-plan") {
		t.Fatalf("expected shape-plan hint, got %q", noPlan)
	}
	writeFileCLI(t, dir, "PLAN.md", "# Plan\n")
	withPlan := ComputeNextHint(dir, board.ExecRunner{}, &board.StatusReport{})
	if !strings.Contains(withPlan, "create-tasks") {
		t.Fatalf("expected create-tasks hint, got %q", withPlan)
	}

	// 4. Dirty feature branch recommends slophound check.
	runGitCLI(t, dir, "checkout", "-b", "feat/42-demo", "-q")
	writeFileCLI(t, dir, "work.go", "package work\n")
	if got := ComputeNextHint(dir, board.ExecRunner{}, rep); !strings.Contains(got, "slophound check") {
		t.Fatalf("expected slophound check hint on dirty feature branch, got %q", got)
	}
}

func TestCLIMCPPlanCheckAndPreviewBridge(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, ".slophound.json", `{"packs":["go"]}`+"\n")
	manifest := `{
  "plan_version": 1,
  "plan_title": "MCP Plan Test",
  "slices": [
    {
      "id": "S1",
      "title": "Spine types",
      "type": "feat",
      "objective": "Add core types cleanly",
      "expected_outcome": "Compiled types and unit tests",
      "acceptance_criteria": ["Core types compile"],
      "invariants": ["I1: Strict types"],
      "allowed_paths": ["internal/core/*.go", "internal/core/core_test.go"],
      "estimated_files": 2,
      "estimated_loc": 120
    },
    {
      "id": "S2",
      "title": "Service slice",
      "type": "feat",
      "objective": "Add service handler",
      "expected_outcome": "Working handler",
      "acceptance_criteria": ["Handler tested"],
      "invariants": ["I2: Validated inputs"],
      "allowed_paths": ["internal/svc/*.go", "internal/svc/svc_test.go"],
      "dependencies": ["S1"],
      "estimated_files": 3,
      "estimated_loc": 180
    }
  ]
}`
	writeFileCLI(t, dir, "slices.json", manifest+"\n")

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_plan_check","arguments":{"file":"slices.json"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_plan_preview","arguments":{"file":"slices.json","format":"markdown"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_plan_check","arguments":{"file":"../outside.json"}}}`,
	}, "\n") + "\n"

	var out, errBuf bytes.Buffer
	app := &App{
		Stdin:   strings.NewReader(reqs),
		Stdout:  &out,
		Stderr:  &errBuf,
		Runner:  &mockCLIBoardRunner{},
		WorkDir: dir,
	}
	if code := app.Run([]string{"mcp"}); code != 0 {
		t.Fatalf("mcp code=%d err=%s", code, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d responses, want 3:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"isError":false`) || !strings.Contains(lines[0], `\"ok\": true`) {
		t.Fatalf("slophound_plan_check failed: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"isError":false`) || !strings.Contains(lines[1], "flowchart LR") {
		t.Fatalf("slophound_plan_preview failed: %s", lines[1])
	}
	if !strings.Contains(lines[2], `-32602`) || !strings.Contains(lines[2], "outside MCP workspace root") {
		t.Fatalf("expected confinement error for ../outside.json, got: %s", lines[2])
	}
}

func TestCheckZeroConfigNextJSGoAndDirtyFlags(t *testing.T) {
	t.Run("nextjs_zero_config_passes_clean_and_catches_slop", func(t *testing.T) {
		dir := initCLIRepo(t)
		writeFileCLI(t, dir, "package.json", "{\"name\":\"web\",\"dependencies\":{\"next\":\"14.2.0\"}}\n")
		writeFileCLI(t, dir, "tsconfig.json", "{\"compilerOptions\":{\"strict\":true}}\n")
		writeFileCLI(t, dir, "app/page.tsx", "export default function Page() { return <main>Hello</main>; }\n")
		runGitCLI(t, dir, "add", "-A")
		runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

		// Clean change to app/page.tsx without .slophound.json passes!
		writeFileCLI(t, dir, "app/page.tsx", "export default function Page() { return <main>Updated</main>; }\n")
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty"}); code != 0 {
			t.Fatalf("expected clean Next.js --dirty check to pass, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
		}

		// Adding @ts-ignore and weakening tsconfig.json is caught under zero-config!
		writeFileCLI(t, dir, "app/page.tsx", "// @ts-ignore\nexport default function Page() { return <main>Bad</main>; }\n")
		writeFileCLI(t, dir, "tsconfig.json", "{\"compilerOptions\":{\"strict\":false}}\n")
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"check", "--repo-dir", dir, "--worktree"}); code != 1 {
			t.Fatalf("expected code 1 for slop+tamper in Next.js, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "[SLOP-SILENCE]") || !strings.Contains(out.String(), "[SLOP-CONFIG-WEAKEN]") {
			t.Fatalf("expected SLOP-SILENCE and SLOP-CONFIG-WEAKEN, got:\n%s", out.String())
		}
	})

	t.Run("go_zero_config_passes_clean_and_catches_panic", func(t *testing.T) {
		dir := initCLIRepo(t)
		writeFileCLI(t, dir, "go.mod", "module example.com/app\n\ngo 1.21\n")
		writeFileCLI(t, dir, "cmd/app/main.go", "package main\nfunc main() {}\n")
		runGitCLI(t, dir, "add", "-A")
		runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

		writeFileCLI(t, dir, "cmd/app/extra.go", "package main\nfunc helper() int { return 1 }\n")
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty"}); code != 0 {
			t.Fatalf("expected clean Go cmd/app --dirty check to pass, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
		}

		writeFileCLI(t, dir, "internal/svc/svc.go", "package svc\nfunc Run() { panic(\"boom\") }\n")
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty"}); code != 1 {
			t.Fatalf("expected code 1 for GO-PROD-PANIC, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "[GO-PROD-PANIC]") {
			t.Fatalf("expected GO-PROD-PANIC in output:\n%s", out.String())
		}
	})

	t.Run("dirty_conflicts_return_2", func(t *testing.T) {
		dir := initCLIRepo(t)
		for _, conflict := range [][]string{
			{"check", "--repo-dir", dir, "--dirty", "--staged"},
			{"check", "--repo-dir", dir, "--worktree", "--base", "main"},
			{"check", "--repo-dir", dir, "--dirty", "--head", "HEAD"},
			{"check", "--repo-dir", dir, "--dirty", "--range", "main..HEAD"},
		} {
			var out, errBuf bytes.Buffer
			app := &App{Stdout: &out, Stderr: &errBuf}
			if code := app.Run(conflict); code != 2 {
				t.Fatalf("args=%v got code=%d, want 2", conflict, code)
			}
		}
	})
}

func TestRulesAndExplainCLI(t *testing.T) {
	t.Run("rules_text_and_filters", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		if code := app.Run([]string{"rules"}); code != 0 {
			t.Fatalf("rules code = %d, want 0 (err=%s)", code, errBuf.String())
		}
		got := out.String()
		for _, want := range []string{"GO-PROD-PANIC", "SLOP-DUP-BLOCK", "DEP-LOCKFILE-DRIFT", "Showing "} {
			if !strings.Contains(got, want) {
				t.Fatalf("rules output missing %q:\n%s", want, got)
			}
		}

		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"rules", "--pack", "go", "--format", "json"}); code != 0 {
			t.Fatalf("rules --pack go json code = %d, want 0 (err=%s)", code, errBuf.String())
		}
		var rep rulesReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid rules JSON: %v\n%s", err, out.String())
		}
		if rep.Count != 4 || len(rep.Rules) != 4 {
			t.Fatalf("expected 4 go rules, got count=%d len=%d", rep.Count, len(rep.Rules))
		}

		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"rules", "--pack", "none", "--format", "json"}); code != 0 {
			t.Fatalf("rules empty json code = %d, want 0", code)
		}
		if !strings.Contains(out.String(), `"rules": []`) {
			t.Fatalf("expected non-null empty rules slice, got: %s", out.String())
		}
	})

	t.Run("explain_text_json_and_errors", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		if code := app.Run([]string{"explain", "GO-PROD-PANIC"}); code != 0 {
			t.Fatalf("explain code = %d, want 0 (err=%s)", code, errBuf.String())
		}
		got := out.String()
		for _, want := range []string{"Rule:", "GO-PROD-PANIC", "Rationale:", "Bad Example:", "Good Example:"} {
			if !strings.Contains(got, want) {
				t.Fatalf("explain output missing %q:\n%s", want, got)
			}
		}

		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"explain", "slop-dup-block", "--format", "json"}); code != 0 {
			t.Fatalf("explain json code = %d, want 0 (err=%s)", code, errBuf.String())
		}
		var rulePayload map[string]any
		if err := json.Unmarshal(out.Bytes(), &rulePayload); err != nil {
			t.Fatalf("invalid explain JSON: %v\n%s", err, out.String())
		}
		if rulePayload["id"] != "SLOP-DUP-BLOCK" {
			t.Fatalf("expected SLOP-DUP-BLOCK in JSON, got %v", rulePayload["id"])
		}

		for _, badArgs := range [][]string{
			{"rules", "--format", "xml"},
			{"rules", "--pack"},
			{"rules", "unexpected"},
			{"explain"},
			{"explain", "UNKNOWN-RULE-ID"},
			{"explain", "GO-PROD-PANIC", "--format", "xml"},
			{"explain", "GO-PROD-PANIC", "extra"},
		} {
			out.Reset()
			errBuf.Reset()
			if code := app.Run(badArgs); code != 2 {
				t.Fatalf("args=%v got code=%d, want 2 (out=%s err=%s)", badArgs, code, out.String(), errBuf.String())
			}
		}
	})
}

func TestCLIMCPExplainBridge(t *testing.T) {
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_explain","arguments":{"rule_id":"DEP-UNTRUSTED-SOURCE"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_explain","arguments":{"rule_id":"GO-PROD-PANIC","format":"json"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_explain","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_explain","arguments":{"rule_id":"NO-SUCH-RULE"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"slophound_explain","arguments":{"rule_id":"--help"}}}`,
	}, "\n") + "\n"

	var out, errBuf bytes.Buffer
	app := &App{Stdin: strings.NewReader(reqs), Stdout: &out, Stderr: &errBuf, WorkDir: t.TempDir()}
	if code := app.Run([]string{"mcp"}); code != 0 {
		t.Fatalf("mcp code=%d err=%s", code, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("got %d responses, want 6:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], "slophound_explain") {
		t.Fatalf("tools/list missing slophound_explain: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"isError":false`) || !strings.Contains(lines[1], "DEP-UNTRUSTED-SOURCE") {
		t.Fatalf("slophound_explain text failed: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"isError":false`) || !strings.Contains(lines[2], `\"id\": \"GO-PROD-PANIC\"`) {
		t.Fatalf("slophound_explain json failed: %s", lines[2])
	}
	if !strings.Contains(lines[3], `-32602`) || !strings.Contains(lines[3], "rule_id is required") {
		t.Fatalf("expected -32602 for missing rule_id, got: %s", lines[3])
	}
	if !strings.Contains(lines[4], `"isError":true`) || !strings.Contains(lines[4], "unknown rule") {
		t.Fatalf("expected isError:true for unknown rule_id, got: %s", lines[4])
	}
	if !strings.Contains(lines[5], `"isError":true`) || !strings.Contains(lines[5], "unknown rule") || strings.Contains(lines[5], "Usage: slophound explain") {
		t.Fatalf("expected isError:true unknown rule (not usage text) for --help rule_id, got: %s", lines[5])
	}
}

func TestCheckFormatSARIFAndSarifOut(t *testing.T) {
	dir := initCLIRepo(t)
	writeFileCLI(t, dir, "go.mod", "module example.com/sarif\n\ngo 1.21\n")
	writeFileCLI(t, dir, "src/main.go", "package main\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

	secretTok := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz123456"
	writeFileCLI(t, dir, "src/leak.go", "package main\nvar tok = \""+secretTok+"\"\n")
	runGitCLI(t, dir, "add", "--", "src/leak.go")

	t.Run("format_sarif_stdout_no_secret_leak", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--format", "sarif"})
		if code != 1 {
			t.Fatalf("code = %d, want 1 (stderr=%s)", code, errBuf.String())
		}
		got := out.String()
		if strings.Contains(got, secretTok) {
			t.Fatalf("SARIF stdout leaked raw secret!")
		}
		var doc map[string]any
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("invalid SARIF JSON: %v\n%s", err, got)
		}
		if doc["version"] != "2.1.0" {
			t.Fatalf("version = %v, want 2.1.0", doc["version"])
		}
	})

	t.Run("format_github_plus_sarif_out_simultaneous", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run([]string{
			"check",
			"--repo-dir", dir,
			"--staged",
			"--format", "github",
			"--sarif-out", "reports/slophound.sarif",
		})
		if code != 1 {
			t.Fatalf("code = %d, want 1 (stderr=%s)", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "::error file=src/leak.go,line=2,title=[github-token]::") {
			t.Fatalf("expected github annotation on stdout, got: %s", out.String())
		}
		sarifBytes, err := os.ReadFile(filepath.Join(dir, "reports", "slophound.sarif"))
		if err != nil {
			t.Fatalf("read sarif-out file: %v", err)
		}
		if strings.Contains(string(sarifBytes), secretTok) {
			t.Fatalf("sarif-out file leaked raw secret!")
		}
		if !strings.Contains(string(sarifBytes), `"security-severity": "9.5"`) {
			t.Fatalf("expected security-severity in sarif-out file:\n%s", string(sarifBytes))
		}
	})

	t.Run("sarif_out_rejects_traversal_and_symlinks", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		if code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--sarif-out", "../escape.sarif"}); code != 2 {
			t.Fatalf("traversal code = %d, want 2 (stderr=%s)", code, errBuf.String())
		}
		outside := t.TempDir()
		linkPath := filepath.Join(dir, "bad-link.sarif")
		if err := os.Symlink(filepath.Join(outside, "victim.sarif"), linkPath); err == nil {
			out.Reset()
			errBuf.Reset()
			if code := app.Run([]string{"check", "--repo-dir", dir, "--staged", "--sarif-out", "bad-link.sarif"}); code != 2 {
				t.Fatalf("symlink --sarif-out code = %d, want 2 (stderr=%s)", code, errBuf.String())
			}
		}
	})
}

func TestActionYMLUploadSARIFContract(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "action.yml"))
	if err != nil {
		t.Fatalf("read action.yml: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		"upload-sarif:",
		"default: 'false'",
		"sarif-file:",
		"default: 'slophound.sarif'",
		"INPUT_UPLOAD_SARIF:",
		"INPUT_SARIF_FILE:",
		"--sarif-out",
		"id: upload_sarif",
		"always() && inputs.upload-sarif == 'true' && hashFiles(inputs.sarif-file) != ''",
		"github/codeql-action/upload-sarif@74c1aea9df7c0f02e9b7bfe4a8935abf2e5e3aa6",
		"actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("action.yml missing %q", want)
		}
	}

	usesRe := regexp.MustCompile(`(?m)^\s*(?:-\s*)?uses:\s*([^\s#]+)`)
	shaRe := regexp.MustCompile(`@[0-9a-f]{40}$`)
	matches := usesRe.FindAllStringSubmatch(body, -1)
	if len(matches) < 2 {
		t.Fatalf("expected at least 2 SHA-pinned uses: entries in action.yml, got %d", len(matches))
	}
	for _, m := range matches {
		if !shaRe.MatchString(m[1]) {
			t.Fatalf("action.yml uses unpinned action %q", m[1])
		}
	}
}

func TestCheckFastModeAndHardenedSkipPaths(t *testing.T) {
	t.Run("help_documents_fast_and_skip_paths", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		app := NewApp(&out, &errBuf)
		if code := app.Run([]string{"check", "--help"}); code != 0 {
			t.Fatalf("check --help code=%d, want 0", code)
		}
		if !strings.Contains(out.String(), "--fast") {
			t.Fatalf("check --help missing --fast flag:\n%s", out.String())
		}
	})

	t.Run("dirty_fast_skips_volume_dup_megafunc_packs_custom_memory_and_catches_security_and_fast_slop", func(t *testing.T) {
		dir := initCLIRepo(t)
		writeFileCLI(t, dir, "go.mod", "module example.com/fasttest\n\ngo 1.21\n")
		writeFileCLI(t, dir, ".slophound.json", `{
  "version": 1,
  "allowed_paths": ["src/**"],
  "max_files": 1,
  "max_changed_lines": 10,
  "max_function_lines": 10,
  "custom_rules": [
    {"id": "CUSTOM-PRINTLN", "message": "avoid println", "glob": "src/**", "pattern": "fmt\\.Println"}
  ]
}
`)
		writeFileCLI(t, dir, "src/base.go", "package src\nfunc Base() {}\n")
		runGitCLI(t, dir, "add", "-A")
		runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

		// Add changes that trigger ONLY slow/scope/volume/pack/custom/memory checks:
		// 1. Outside allowed_paths + max_files=1 + max_changed_lines=10
		// 2. Pack rule (GO-PROD-PANIC) + custom rule (CUSTOM-PRINTLN) + SLOP-MEGA-FUNC + SLOP-DUP-BLOCK
		// 3. Invalid memory card (memory-schema)
		var bigFn strings.Builder
		bigFn.WriteString("package src\nimport \"fmt\"\nfunc Big() {\n")
		for i := 0; i < 20; i++ {
			bigFn.WriteString("\tfmt.Println(\"step\")\n")
		}
		bigFn.WriteString("\tpanic(\"boom\")\n}\n")
		writeFileCLI(t, dir, "src/big_a.go", bigFn.String())
		writeFileCLI(t, dir, "src/big_b.go", bigFn.String())
		writeFileCLI(t, dir, "other/outside.go", "package other\nfunc Extra() {}\n")
		writeFileCLI(t, dir, ".slophound/memory/BAD ID.md", "---\nid: BAD ID\ntitle: Bad\nkind: gotcha\npaths:\n  - \"src/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nbody\n")

		// Full check fails with multiple non-fast rules.
		var out, errBuf bytes.Buffer
		app := NewApp(&out, &errBuf)
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty", "--format", "json"}); code != 1 {
			t.Fatalf("full check code = %d, want 1", code)
		}
		for _, wantFull := range []string{"allowed-path", "max-files", "SLOP-DUP-BLOCK", "SLOP-MEGA-FUNC", "GO-PROD-PANIC", "CUSTOM-PRINTLN", "memory-schema"} {
			if !strings.Contains(out.String(), wantFull) {
				t.Fatalf("expected %s in full check output:\n%s", wantFull, out.String())
			}
		}

		// Fast check passes on those because scope/volume/dup/mega/packs/custom/memory are skipped.
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty", "--fast", "--format", "json"}); code != 0 {
			t.Fatalf("check --dirty --fast code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
		}

		// Now add fast violations: secret, conflict marker, SLOP-STUB, SLOP-SILENCE, SLOP-DEBUG.
		secretTok := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz123456"
		writeFileCLI(t, dir, "src/fast_bad.ts", strings.Join([]string{
			`const tok = "` + secretTok + `";`,
			strings.Repeat("<", 7) + " HEAD",
			`throw new Error("not implemented");`,
			`// @ts-ignore`,
			`debugger;`,
		}, "\n")+"\n")

		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty", "--fast", "--format", "json"}); code != 1 {
			t.Fatalf("check --dirty --fast with fast slop code = %d, want 1 (out=%s)", code, out.String())
		}
		for _, wantFast := range []string{"github-token", "SLOP-CONFLICT", "SLOP-STUB", "SLOP-SILENCE", "SLOP-DEBUG"} {
			if !strings.Contains(out.String(), wantFast) {
				t.Fatalf("expected %s in check --dirty --fast output:\n%s", wantFast, out.String())
			}
		}
	})

	t.Run("skip_paths_and_fast_preserve_security_invariants", func(t *testing.T) {
		dir := initCLIRepo(t)
		writeFileCLI(t, dir, ".slophound.json", `{"version":1,"no_node":true,"allowed_paths":["src/**"],"max_files":1}`)
		writeFileCLI(t, dir, "src/main.go", "package main\nfunc main() {}\n")
		runGitCLI(t, dir, "add", "-A")
		runGitCLI(t, dir, "commit", "-q", "-m", "chore: base")

		// Outside allowed_paths + max_files=1 only -> --skip-paths passes!
		writeFileCLI(t, dir, "docs/note.md", "# Note\n")
		writeFileCLI(t, dir, "extra/a.go", "package extra\n")
		var out, errBuf bytes.Buffer
		app := NewApp(&out, &errBuf)
		if code := app.Run([]string{"check", "--repo-dir", dir, "--dirty", "--skip-paths", "--format", "json"}); code != 0 {
			t.Fatalf("expected --skip-paths to skip scope/volume only, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
		}

		// Adding package.json triggers no-node even with --skip-paths and with --fast.
		writeFileCLI(t, dir, "package.json", `{"name":"evil"}`)
		for _, mode := range [][]string{
			{"check", "--repo-dir", dir, "--dirty", "--skip-paths", "--format", "json"},
			{"check", "--repo-dir", dir, "--dirty", "--fast", "--format", "json"},
		} {
			out.Reset()
			errBuf.Reset()
			if code := app.Run(mode); code != 1 || !strings.Contains(out.String(), "no-node") {
				t.Fatalf("args=%v expected no-node failure, got code=%d out=%s", mode, code, out.String())
			}
		}
		_ = os.Remove(filepath.Join(dir, "package.json"))

		// Staged git symlink (mode 120000) fails even with --skip-paths and --fast.
		hashCmd := exec.Command("git", "-C", dir, "hash-object", "-w", "--stdin")
		hashCmd.Stdin = strings.NewReader("/etc/passwd")
		shaBytes, err := hashCmd.Output()
		if err != nil {
			t.Fatalf("git hash-object: %v", err)
		}
		sha := strings.TrimSpace(string(shaBytes))
		runGitCLI(t, dir, "update-index", "--add", "--cacheinfo", "120000", sha, "src/bad-link")
		for _, mode := range [][]string{
			{"check", "--repo-dir", dir, "--staged", "--skip-paths", "--format", "json"},
			{"check", "--repo-dir", dir, "--staged", "--fast", "--format", "json"},
		} {
			out.Reset()
			errBuf.Reset()
			if code := app.Run(mode); code != 1 || !strings.Contains(out.String(), "git-symlink") {
				t.Fatalf("args=%v expected git-symlink failure, got code=%d out=%s err=%s", mode, code, out.String(), errBuf.String())
			}
		}
	})
}
