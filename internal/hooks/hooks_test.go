package hooks

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func initHookRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "-C", dir, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}
	return dir
}

func TestHookInstallPreservesUserScriptIdempotentAndUninstall(t *testing.T) {
	repo := initHookRepo(t)
	preCommit := filepath.Join(repo, ".git", "hooks", "pre-commit")
	prePush := filepath.Join(repo, ".git", "hooks", "pre-push")

	// Status before install -> exit 1.
	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"status", "--repo-dir", repo}, &out, &errBuf); rc != 1 {
		t.Fatalf("initial status rc=%d, want 1", rc)
	}

	// Write existing user pre-commit hook.
	userScript := "#!/bin/sh\necho \"custom user pre-commit\"\n"
	if err := os.WriteFile(preCommit, []byte(userScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Install hooks.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"install", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("install rc=%d err=%s", rc, errBuf.String())
	}

	pcBytes, err := os.ReadFile(preCommit)
	if err != nil {
		t.Fatal(err)
	}
	pcStr := string(pcBytes)
	if !strings.Contains(pcStr, "custom user pre-commit") || !strings.Contains(pcStr, "slophound check --staged") || !strings.Contains(pcStr, markerBegin) {
		t.Fatalf("pre-commit missing user or managed block:\n%s", pcStr)
	}

	ppBytes, err := os.ReadFile(prePush)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ppBytes), "slophound check") {
		t.Fatalf("pre-push missing slophound check:\n%s", string(ppBytes))
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(prePush)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("expected executable mode on pre-push, got %v", info.Mode())
		}
	}

	// Idempotent re-install does not duplicate markers.
	if rc := RunCLI([]string{"install", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("re-install rc=%d err=%s", rc, errBuf.String())
	}
	pcAfter, _ := os.ReadFile(preCommit)
	if strings.Count(string(pcAfter), markerBegin) != 1 {
		t.Fatalf("duplicate marker block on re-install:\n%s", string(pcAfter))
	}

	// Status JSON returns 0 and all_active=true.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"status", "--repo-dir", repo, "--format", "json"}, &out, &errBuf); rc != 0 {
		t.Fatalf("status rc=%d err=%s", rc, errBuf.String())
	}
	var rep StatusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid status JSON: %v", err)
	}
	if !rep.AllActive || len(rep.Hooks) != 2 {
		t.Fatalf("unexpected status report: %+v", rep)
	}

	// Uninstall removes empty pre-push file and preserves user pre-commit content.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"uninstall", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("uninstall rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(prePush); !os.IsNotExist(err) {
		t.Fatalf("expected empty pre-push to be removed, err=%v", err)
	}
	pcRestored, err := os.ReadFile(preCommit)
	if err != nil {
		t.Fatalf("expected pre-commit with user script to remain: %v", err)
	}
	if strings.Contains(string(pcRestored), markerBegin) || !strings.Contains(string(pcRestored), "custom user pre-commit") {
		t.Fatalf("unexpected pre-commit after uninstall:\n%s", string(pcRestored))
	}

	// Status after uninstall -> exit 1.
	if rc := RunCLI([]string{"status", "--repo-dir", repo}, &out, &errBuf); rc != 1 {
		t.Fatalf("post-uninstall status rc=%d, want 1", rc)
	}
}

func TestHookRejectsSymlinkHooksDir(t *testing.T) {
	repo := initHookRepo(t)
	outside := t.TempDir()
	hooksDir := filepath.Join(repo, ".git", "hooks")
	_ = os.RemoveAll(hooksDir)
	if err := os.Symlink(outside, hooksDir); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}

	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"install", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
		t.Fatalf("expected exit 2 on symlink .git/hooks, got %d (err=%s)", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(outside, "pre-commit")); !os.IsNotExist(err) {
		t.Fatalf("hook write escaped through symlink")
	}
}

func TestHookInstallClaudeAndCursorPreservesExistingIdempotentAndUninstall(t *testing.T) {
	repo := initHookRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	existingSettings := `{
  "permissions": {
    "allow": ["Read"]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Read",
        "hooks": [{"type": "command", "command": "echo user-pre"}]
      }
    ],
    "Notification": [
      {
        "hooks": [{"type": "command", "command": "echo notify"}]
      }
    ]
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, ".claude", "settings.json"), []byte(existingSettings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(`{"mcpServers":{"other":{"command":"other-mcp"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"install", "--claude", "--cursor", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("install --claude --cursor rc=%d err=%s", rc, errBuf.String())
	}
	// Re-run idempotently.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"install", "--claude", "--cursor", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("second install rc=%d err=%s", rc, errBuf.String())
	}

	settingsBytes, err := os.ReadFile(filepath.Join(repo, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	settingsStr := string(settingsBytes)
	if !strings.Contains(settingsStr, "echo user-pre") || !strings.Contains(settingsStr, "echo notify") {
		t.Fatalf("existing user settings/hooks lost:\n%s", settingsStr)
	}
	if strings.Count(settingsStr, claudePreToolCmd) != 1 || strings.Count(settingsStr, claudeStopCmd) != 1 {
		t.Fatalf("expected exactly one managed PreToolUse & Stop command:\n%s", settingsStr)
	}

	mcpBytes, err := os.ReadFile(filepath.Join(repo, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mcpBytes), "other-mcp") || !strings.Contains(string(mcpBytes), `"slophound"`) {
		t.Fatalf(".mcp.json missing preserved or slophound server:\n%s", string(mcpBytes))
	}

	cursorBytes, err := os.ReadFile(filepath.Join(repo, ".cursor", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cursorBytes), `"slophound"`) {
		t.Fatalf(".cursor/mcp.json missing slophound server:\n%s", string(cursorBytes))
	}

	claudeOK, mcpOK, cursorOK, err := InspectIDEHooks(repo)
	if err != nil || !claudeOK || !mcpOK || !cursorOK {
		t.Fatalf("InspectIDEHooks = (%v,%v,%v,%v), want all true", claudeOK, mcpOK, cursorOK, err)
	}

	// Uninstall --claude --cursor preserves user hooks & servers.
	if rc := RunCLI([]string{"uninstall", "--claude", "--cursor", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("uninstall rc=%d err=%s", rc, errBuf.String())
	}
	afterSettings, _ := os.ReadFile(filepath.Join(repo, ".claude", "settings.json"))
	if !strings.Contains(string(afterSettings), "echo user-pre") || strings.Contains(string(afterSettings), claudeStopCmd) {
		t.Fatalf("uninstall --claude did not cleanly preserve user & strip slophound:\n%s", string(afterSettings))
	}
	afterMCP, _ := os.ReadFile(filepath.Join(repo, ".mcp.json"))
	if !strings.Contains(string(afterMCP), "other-mcp") || strings.Contains(string(afterMCP), `"slophound"`) {
		t.Fatalf("uninstall --claude failed on .mcp.json:\n%s", string(afterMCP))
	}

	// Malformed JSON refuses to overwrite and returns exit 2.
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunCLI([]string{"install", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
		t.Fatalf("expected exit 2 on malformed .mcp.json, got %d", rc)
	}

	// Symlink .cursor dir refuses to write outside repo.
	outside := t.TempDir()
	_ = os.RemoveAll(filepath.Join(repo, ".cursor"))
	if err := os.Symlink(outside, filepath.Join(repo, ".cursor")); err == nil {
		if rc := RunCLI([]string{"install", "--cursor", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
			t.Fatalf("expected exit 2 on symlink .cursor, got %d", rc)
		}
		if _, err := os.Stat(filepath.Join(outside, "mcp.json")); !os.IsNotExist(err) {
			t.Fatalf("cursor mcp.json escaped through symlink")
		}
	}
}
