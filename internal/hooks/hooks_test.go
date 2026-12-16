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
      },
      {
        "matcher": "Bash",
        "hooks": [{"type": "command", "command": "slophound check --staged --skip-paths"}]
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
	if strings.Contains(settingsStr, "slophound check --staged --skip-paths") {
		t.Fatalf("legacy PreToolUse slophound command should be stripped on install:\n%s", settingsStr)
	}
	if !strings.Contains(settingsStr, `"PostToolUse"`) || !strings.Contains(settingsStr, `"Edit|Write"`) ||
		!strings.Contains(settingsStr, `"slophound check --dirty --fast"`) || strings.Count(settingsStr, "slophound check --dirty") != 2 {
		t.Fatalf("expected PostToolUse (Edit|Write) --dirty --fast & Stop --dirty:\n%s", settingsStr)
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

	// Status JSON surfaces claude_hooks, mcp_json, and cursor_mcp booleans cleanly.
	out.Reset()
	errBuf.Reset()
	_ = RunCLI([]string{"status", "--repo-dir", repo, "--format", "json"}, &out, &errBuf)
	var stRep StatusReport
	if uErr := json.Unmarshal(out.Bytes(), &stRep); uErr != nil {
		t.Fatalf("status JSON invalid: %v", uErr)
	}
	if !stRep.ClaudeHooks || !stRep.MCPJSON || !stRep.CursorMCP {
		t.Fatalf("expected IDE hook booleans true in status JSON, got %+v", stRep)
	}

	// Uninstall --claude --cursor preserves user hooks & servers, and strips legacy PreToolUse entries too.
	legacySettings := `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"echo user-pre"}]},{"matcher":"Bash","hooks":[{"type":"command","command":"slophound check --staged --skip-paths"}]}],"PostToolUse":[{"matcher":"Edit|Write","hooks":[{"type":"command","command":"slophound check --dirty"}]}],"Stop":[{"hooks":[{"type":"command","command":"slophound check --dirty"}]}]}}`
	if err := os.WriteFile(filepath.Join(repo, ".claude", "settings.json"), []byte(legacySettings), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunCLI([]string{"uninstall", "--claude", "--cursor", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("uninstall rc=%d err=%s", rc, errBuf.String())
	}
	afterSettings, _ := os.ReadFile(filepath.Join(repo, ".claude", "settings.json"))
	if !strings.Contains(string(afterSettings), "echo user-pre") || strings.Contains(string(afterSettings), "slophound check") {
		t.Fatalf("uninstall --claude did not cleanly preserve user & strip slophound (including legacy PreToolUse):\n%s", string(afterSettings))
	}
	afterMCP, _ := os.ReadFile(filepath.Join(repo, ".mcp.json"))
	if !strings.Contains(string(afterMCP), "other-mcp") || strings.Contains(string(afterMCP), `"slophound"`) {
		t.Fatalf("uninstall --claude failed on .mcp.json:\n%s", string(afterMCP))
	}
	afterCursor, _ := os.ReadFile(filepath.Join(repo, ".cursor", "mcp.json"))
	if strings.Contains(string(afterCursor), "mcpServers") {
		t.Fatalf("expected empty mcpServers key pruned from .cursor/mcp.json:\n%s", string(afterCursor))
	}

	// Sibling user command in the same entry array must survive install + uninstall cleanly, and unchanged settings must not rewrite.
	mixedSettings := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo sibling-stop"},{"type":"command","command":"slophound check --skip-paths"}]}]}}`
	settingsPath := filepath.Join(repo, ".claude", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(mixedSettings), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunCLI([]string{"install", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("install over mixed entry rc=%d err=%s", rc, errBuf.String())
	}
	mixedAfterInstall, _ := os.ReadFile(settingsPath)
	if !strings.Contains(string(mixedAfterInstall), "echo sibling-stop") || strings.Count(string(mixedAfterInstall), "slophound check --dirty") != 2 {
		t.Fatalf("sibling stop hook clobbered on install:\n%s", string(mixedAfterInstall))
	}
	if rc := RunCLI([]string{"uninstall", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("uninstall mixed rc=%d err=%s", rc, errBuf.String())
	}
	mixedAfterUninstall, _ := os.ReadFile(settingsPath)
	if !strings.Contains(string(mixedAfterUninstall), "echo sibling-stop") || strings.Contains(string(mixedAfterUninstall), "slophound check") {
		t.Fatalf("sibling stop hook lost on uninstall:\n%s", string(mixedAfterUninstall))
	}

	// Second uninstall when unchanged does not modify settings file bytes.
	if err := os.WriteFile(settingsPath, []byte("{\n  \"custom\": 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunCLI([]string{"uninstall", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("noop uninstall rc=%d err=%s", rc, errBuf.String())
	}
	unchangedBytes, _ := os.ReadFile(settingsPath)
	if string(unchangedBytes) != "{\n  \"custom\": 1\n}\n" {
		t.Fatalf("expected unchanged settings file not to be reformatted/rewritten, got:\n%s", string(unchangedBytes))
	}

	// Malformed .mcp.json must NOT leave .claude/settings.json partially mutated on InstallClaude failure.
	beforePartial, _ := os.ReadFile(settingsPath)
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunCLI([]string{"install", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
		t.Fatalf("expected exit 2 on malformed .mcp.json, got %d", rc)
	}
	afterPartial, _ := os.ReadFile(settingsPath)
	if string(afterPartial) != string(beforePartial) {
		t.Fatalf(".claude/settings.json was partially mutated despite .mcp.json error")
	}

	// Restore valid .mcp.json; malformed .claude/settings.json must fail `hook status` cleanly (exit 2).
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{bad`), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunCLI([]string{"status", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
		t.Fatalf("expected exit 2 on malformed .claude/settings.json during status, got %d", rc)
	}

	// Symlink .claude dir and symlink .cursor dir refuse writes cleanly.
	outside := t.TempDir()
	_ = os.RemoveAll(filepath.Join(repo, ".claude"))
	if err := os.Symlink(outside, filepath.Join(repo, ".claude")); err == nil {
		if rc := RunCLI([]string{"install", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
			t.Fatalf("expected exit 2 on symlink .claude, got %d", rc)
		}
		if rc := RunCLI([]string{"status", "--repo-dir", repo}, &out, &errBuf); rc != 2 {
			t.Fatalf("expected exit 2 on symlink .claude status, got %d", rc)
		}
		_ = os.Remove(filepath.Join(repo, ".claude"))
	}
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

func TestHookInstallVSCodeGeminiAndAll(t *testing.T) {
	repo := initHookRepo(t)
	_ = os.MkdirAll(filepath.Join(repo, ".vscode"), 0o755)
	_ = os.MkdirAll(filepath.Join(repo, ".gemini"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".vscode", "mcp.json"), []byte(`{"inputs":[],"servers":{"other":{"type":"stdio","command":"other"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".gemini", "settings.json"), []byte(`{"theme":"dark","mcpServers":{"other":{"command":"gem"}}}`), 0o644)

	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"install", "--copilot", "--gemini", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("install --copilot --gemini rc=%d err=%s", rc, errBuf.String())
	}

	vsRaw, _ := os.ReadFile(filepath.Join(repo, ".vscode", "mcp.json"))
	if !strings.Contains(string(vsRaw), `"other"`) || !strings.Contains(string(vsRaw), `"slophound"`) || !strings.Contains(string(vsRaw), `"inputs"`) {
		t.Fatalf("unexpected .vscode/mcp.json:\n%s", string(vsRaw))
	}
	gemRaw, _ := os.ReadFile(filepath.Join(repo, ".gemini", "settings.json"))
	if !strings.Contains(string(gemRaw), `"dark"`) || !strings.Contains(string(gemRaw), `"other"`) || !strings.Contains(string(gemRaw), `"slophound"`) {
		t.Fatalf("unexpected .gemini/settings.json:\n%s", string(gemRaw))
	}

	st, err := InspectAllIDEHooks(repo)
	if err != nil || !st.VSCodeMCP || !st.GeminiMCP {
		t.Fatalf("InspectAllIDEHooks = %+v, err=%v", st, err)
	}

	// Uninstall --vscode --gemini removes only slophound entries.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"uninstall", "--vscode", "--gemini", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("uninstall --vscode --gemini rc=%d err=%s", rc, errBuf.String())
	}
	vsAfter, _ := os.ReadFile(filepath.Join(repo, ".vscode", "mcp.json"))
	if !strings.Contains(string(vsAfter), `"other"`) || strings.Contains(string(vsAfter), `"slophound"`) {
		t.Fatalf("unexpected .vscode/mcp.json after uninstall:\n%s", string(vsAfter))
	}
	gemAfter, _ := os.ReadFile(filepath.Join(repo, ".gemini", "settings.json"))
	if !strings.Contains(string(gemAfter), `"other"`) || strings.Contains(string(gemAfter), `"slophound"`) {
		t.Fatalf("unexpected .gemini/settings.json after uninstall:\n%s", string(gemAfter))
	}

	// --all installs git + claude + cursor + vscode + gemini.
	if rc := RunCLI([]string{"install", "--all", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("install --all rc=%d err=%s", rc, errBuf.String())
	}
	out.Reset()
	if rc := RunCLI([]string{"status", "--repo-dir", repo, "--format", "json"}, &out, &errBuf); rc != 0 {
		t.Fatalf("status --format json rc=%d err=%s", rc, errBuf.String())
	}
	var rep StatusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("status JSON invalid: %v", err)
	}
	if !rep.AllActive || !rep.ClaudeHooks || !rep.MCPJSON || !rep.CursorMCP || !rep.VSCodeMCP || !rep.GeminiMCP {
		t.Fatalf("expected all hook statuses true after --all, got %+v", rep)
	}
}

func TestInstallClaudeUpgradesLegacyPostToolUseToFast(t *testing.T) {
	repo := initHookRepo(t)
	settingsPath := filepath.Join(repo, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{
  "hooks": {
    "PostToolUse": [
      {
        "matcher": "Edit|Write",
        "hooks": [
          {"type": "command", "command": "echo user-post"},
          {"type": "command", "command": "slophound check --dirty"}
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {"type": "command", "command": "slophound check --dirty"}
        ]
      }
    ]
  }
}
`
	if err := os.WriteFile(settingsPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"install", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("install --claude rc=%d err=%s", rc, errBuf.String())
	}
	// Re-run idempotently to ensure no duplicate PostToolUse entries.
	if rc := RunCLI([]string{"install", "--claude", "--repo-dir", repo}, &out, &errBuf); rc != 0 {
		t.Fatalf("re-install --claude rc=%d err=%s", rc, errBuf.String())
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks struct {
			PostToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PostToolUse"`
			Stop []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"Stop"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal settings: %v\n%s", err, string(raw))
	}
	if len(doc.Hooks.PostToolUse) != 2 {
		t.Fatalf("expected 2 PostToolUse entries (upgraded slophound + preserved user), got %d:\n%s", len(doc.Hooks.PostToolUse), string(raw))
	}
	var sawFast, sawUser, sawLegacyPost bool
	for _, entry := range doc.Hooks.PostToolUse {
		for _, h := range entry.Hooks {
			switch h.Command {
			case "slophound check --dirty --fast":
				sawFast = true
			case "slophound check --dirty":
				sawLegacyPost = true
			case "echo user-post":
				sawUser = true
			}
		}
	}
	if !sawFast || !sawUser || sawLegacyPost {
		t.Fatalf("expected upgraded --dirty --fast + preserved echo user-post and zero legacy PostToolUse:\n%s", string(raw))
	}
	if len(doc.Hooks.Stop) != 1 || len(doc.Hooks.Stop[0].Hooks) != 1 || doc.Hooks.Stop[0].Hooks[0].Command != "slophound check --dirty" {
		t.Fatalf("expected Stop hook to remain slophound check --dirty:\n%s", string(raw))
	}
}
