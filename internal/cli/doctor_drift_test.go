package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckMinVersionEnforcement(t *testing.T) {
	origVersion := Version
	defer func() { Version = origVersion }()

	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"min_version":"0.5.0-alpha","allowed_paths":["src/**"]}`)
	writeFileCLI(t, repo, "src/main.go", "package main\n")
	runGitCLI(t, repo, "add", "--", ".slophound.json", "src/main.go")
	runGitCLI(t, repo, "commit", "-m", "chore: seed")

	writeFileCLI(t, repo, "src/main.go", "package main\n\nfunc ok() {}\n")
	runGitCLI(t, repo, "add", "--", "src/main.go")

	// Below min_version fails check with min-version finding.
	Version = "0.3.1"
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	code := app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "json"})
	if code != 1 {
		t.Fatalf("check code = %d, want 1 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var rep Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal check report: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].RuleID != "min-version" {
		t.Fatalf("expected min-version finding, got %+v", rep.Findings)
	}

	// Satisfying min_version passes check.
	Version = "0.5.0-alpha"
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "json"})
	if code != 0 {
		t.Fatalf("check code = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}

	// "dev" version bypasses min_version.
	Version = "dev"
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"check", "--repo-dir", repo, "--staged", "--format", "json"})
	if code != 0 {
		t.Fatalf("dev check code = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
}

func TestDoctorMinVersionAndManifestDrift(t *testing.T) {
	origVersion := Version
	defer func() { Version = origVersion }()

	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"min_version":"0.5.0-alpha"}`)
	writeFileCLI(t, repo, ".agents/.slophound-manifest.json", `{"version":1,"slophound_version":"0.3.1"}`)

	// Below min_version -> doctor fails (exit 1) with upgrade hint, and manifest drift warns with sync hint.
	Version = "0.3.0"
	var out, errBuf bytes.Buffer
	app := &App{
		Stdout: &out,
		Stderr: &errBuf,
		Runner: doctorMockRunner{},
	}
	code := app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"})
	if code != 1 {
		t.Fatalf("doctor code = %d, want 1 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	var rep DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	if rep.OK {
		t.Fatalf("expected doctor OK=false when below min_version")
	}
	var sawMinFail, sawDriftWarn bool
	for _, c := range rep.Checks {
		if c.Name == "min_version" && c.Status == "fail" && strings.Contains(c.Hint, "slophound upgrade") {
			sawMinFail = true
		}
		if c.Name == "manifest_drift" && c.Status == "warn" && strings.Contains(c.Hint, "slophound sync") {
			sawDriftWarn = true
		}
	}
	if !sawMinFail {
		t.Fatalf("expected failing min_version check with upgrade hint in %+v", rep.Checks)
	}
	if !sawDriftWarn {
		t.Fatalf("expected warning manifest_drift check with sync hint in %+v", rep.Checks)
	}

	// Matching min_version with stale manifest -> doctor passes (exit 0) with manifest_drift warn.
	Version = "0.5.0-alpha"
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"})
	if code != 0 {
		t.Fatalf("doctor code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	sawDriftWarn = false
	sawMinOK := false
	for _, c := range rep.Checks {
		if c.Name == "min_version" && c.Status == "ok" {
			sawMinOK = true
		}
		if c.Name == "manifest_drift" && c.Status == "warn" {
			sawDriftWarn = true
		}
	}
	if !sawMinOK || !sawDriftWarn {
		t.Fatalf("expected min_version ok + manifest_drift warn in %+v", rep.Checks)
	}

	// Matching manifest -> manifest_drift ok.
	if err := os.WriteFile(filepath.Join(repo, ".agents", ".slophound-manifest.json"), []byte(`{"version":1,"slophound_version":"0.5.0-alpha"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"})
	if code != 0 {
		t.Fatalf("doctor code = %d, want 0", code)
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	for _, c := range rep.Checks {
		if c.Name == "manifest_drift" && c.Status != "ok" {
			t.Fatalf("expected manifest_drift ok, got %+v", c)
		}
	}

	// Dev build bypasses both checks.
	Version = "dev"
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"min_version":"9.9.9"}`)
	out.Reset()
	errBuf.Reset()
	code = app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"})
	if code != 0 {
		t.Fatalf("dev doctor code = %d, want 0 (out=%s)", code, out.String())
	}
}

func TestCLIUpgradeFlagsAndHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	if code := app.Run([]string{"self-update", "--help"}); code != 0 {
		t.Fatalf("self-update --help code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "--check") || !strings.Contains(out.String(), "--sync") {
		t.Fatalf("upgrade usage missing expected flags: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"upgrade", "--version", "../evil"}); code != 2 {
		t.Fatalf("upgrade invalid version code = %d, want 2 (stderr=%s)", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"upgrade", "--unknown"}); code != 2 {
		t.Fatalf("upgrade unknown flag code = %d, want 2", code)
	}
}

func TestDoctorClaudeHookFastDriftWarning(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".slophound.json", `{"version":1}`)
	writeFileCLI(t, repo, ".mcp.json", `{"mcpServers":{"slophound":{"command":"slophound","args":["mcp"]}}}`)

	// Legacy PostToolUse running "slophound check --dirty" without --fast emits claude_hook_drift warn.
	legacySettings := `{
  "hooks": {
    "PostToolUse": [
      {"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "slophound check --dirty"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "slophound check --dirty"}]}
    ]
  }
}`
	writeFileCLI(t, repo, ".claude/settings.json", legacySettings)

	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf, Runner: doctorMockRunner{}}
	if code := app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"}); code != 0 {
		t.Fatalf("doctor code = %d, want 0 (err=%s)", code, errBuf.String())
	}
	var rep DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	sawDrift := false
	for _, c := range rep.Checks {
		if c.Name == "claude_hook_drift" && c.Status == "warn" && strings.Contains(c.Hint, "slophound hook install --claude") {
			sawDrift = true
		}
	}
	if !sawDrift {
		t.Fatalf("expected claude_hook_drift warning with hook install --claude hint, got %+v", rep.Checks)
	}

	// Upgraded PostToolUse running "slophound check --dirty --fast" clears the drift warning.
	fastSettings := `{
  "hooks": {
    "PostToolUse": [
      {"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "slophound check --dirty --fast"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "slophound check --dirty"}]}
    ]
  }
}`
	writeFileCLI(t, repo, ".claude/settings.json", fastSettings)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"doctor", "--repo-dir", repo, "--format", "json"}); code != 0 {
		t.Fatalf("doctor code = %d, want 0", code)
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	for _, c := range rep.Checks {
		if c.Name == "claude_hook_drift" {
			t.Fatalf("expected no claude_hook_drift when --fast is configured, got %+v", c)
		}
	}
}
