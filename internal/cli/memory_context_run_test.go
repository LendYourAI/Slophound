package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/memory"
)

func TestCLIMemoryCheckContextRunWorkAndMCP(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n.slophound/logs/\n")
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"allowed_paths":["**"],"packs":["go"]}`)
	writeFileCLI(t, repo, "go.mod", "module example.com/clitest\n\ngo 1.21\n")
	writeFileCLI(t, repo, "internal/db/pool.go", "package db\nfunc Open() int { return 1 }\n")
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: seed repo")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	// 1. Propose via CLI using --body-file -
	app.Stdin = strings.NewReader("Always cap max open connections.\n")
	code := app.Run([]string{
		"memory", "propose",
		"--repo-dir", repo,
		"--id", "mem-db-cap",
		"--title", "Bound DB pool size",
		"--kind", "invariant",
		"--paths", "internal/db/**",
		"--evidence", "D-04",
		"--body-file", "-",
	})
	if code != 0 {
		t.Fatalf("memory propose failed rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 2. slophound check passes on valid memory card.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--format", "json"}); code != 0 {
		t.Fatalf("expected check to pass on valid card, got rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 3. Invalid secret card causes slophound check to fail with memory-secret.
	badCard := "---\nid: mem-bad\ntitle: Bad card\nkind: gotcha\npaths:\n  - \"internal/**\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nUse " + "AKIA" + "IOSFODNN7EXAMPLE\n"
	writeFileCLI(t, repo, ".slophound/memory/mem-bad.md", badCard)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--format", "json"}); code != 1 {
		t.Fatalf("expected check failure (rc=1) on secret card, got %d out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "memory-secret") {
		t.Fatalf("expected memory-secret in check output:\n%s", out.String())
	}
	_ = os.Remove(filepath.Join(repo, ".slophound/memory/mem-bad.md"))

	// 4. Context compiler mode (--paths) emits canonical sections; legacy context unchanged.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--paths", "internal/db/**", "--max-tokens", "2000"}); code != 0 {
		t.Fatalf("context compile rc=%d err=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "## Context Pack (`context_pack`)") ||
		!strings.Contains(out.String(), "## Memory Cards (`memory_card`)") ||
		!strings.Contains(out.String(), "## Repo Map (`repo_map`)") ||
		!strings.Contains(out.String(), "func Open() int") {
		t.Fatalf("unexpected compiled context output:\n%s", out.String())
	}

	// 5. memory sync updates AGENTS.md idempotently.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"memory", "sync", "--repo-dir", repo}); code != 0 {
		t.Fatalf("memory sync rc=%d err=%s", code, errBuf.String())
	}
	agentsBytes, err := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if err != nil || !strings.Contains(string(agentsBytes), memory.MemoryMarkerBegin) {
		t.Fatalf("expected memory block in AGENTS.md, err=%v", err)
	}

	// 6. slophound work prepare consumes envelope JSON on stdin.
	out.Reset()
	errBuf.Reset()
	app.Stdin = strings.NewReader(`{"task_id":"T-9","allowed_paths":["internal/db/**"],"untrusted":[{"kind":"context_pack","content":"Pool charter"},{"kind":"checkpoint","content":"Ready"}]}`)
	if code := app.Run([]string{"work", "prepare", "--repo-dir", repo, "--envelope", "-", "--format", "json"}); code != 0 {
		t.Fatalf("work prepare rc=%d err=%s", code, errBuf.String())
	}
	var workCtx map[string]any
	if err := json.Unmarshal(out.Bytes(), &workCtx); err != nil {
		t.Fatalf("work prepare json invalid: %v\n%s", err, out.String())
	}

	// 6b. slophound work verify runs verification_command and writes proof; traversal --envelope fails with exit 2.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	envJSON := `{"task_id":"T-9","verification_command":["` + filepath.ToSlash(exe) + `","-test.run=TestDoesNotMatchAnythingQuickPass"],"untrusted":[]}`
	writeFileCLI(t, repo, "env.json", envJSON)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"work", "verify", "--repo-dir", repo, "--envelope", "env.json", "--proof-out", ".slophound/work-proof.json"}); code != 0 || !strings.HasPrefix(out.String(), "PASS:") {
		t.Fatalf("work verify failed rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if code := app.Run([]string{"work", "prepare", "--repo-dir", repo, "--envelope", "../escape.json"}); code != 2 {
		t.Fatalf("expected exit 2 for --envelope traversal, got %d", code)
	}
	if code := app.Run([]string{"work", "verify", "--repo-dir", repo, "--proof-out="}); code != 2 {
		t.Fatalf("expected exit 2 for empty --proof-out=, got %d", code)
	}

	// 7. slophound run executes command and writes proof.json.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"run", "--repo-dir", repo, "--proof-out", ".slophound/run-proof.json", "--", exe, "-test.run=TestDoesNotMatchAnythingQuickPass"}); code != 0 {
		t.Fatalf("slophound run rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if !strings.HasPrefix(out.String(), "PASS:") {
		t.Fatalf("expected PASS summary from slophound run, got %q", out.String())
	}

	// 8. MCP JSON-RPC round-trips for all 5 new tools (happy paths + confinement rejection).
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_for_paths","arguments":{"paths":["internal/db/**"],"format":"json"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_propose","arguments":{"id":"mem-mcp","title":"MCP card","kind":"gotcha","paths":["internal/db/**"],"body":"Verify via MCP."}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_stale","arguments":{"format":"json"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"context_compile","arguments":{"paths":["internal/db/**"]}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"run_compressed","arguments":{"command":["` + filepath.ToSlash(exe) + `","-test.run=TestDoesNotMatchAnythingQuickPass"],"proof_out":".slophound/mcp-proof.json","scrub_env":true}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"run_compressed","arguments":{"command":["` + filepath.ToSlash(exe) + `","-test.run=TestDoesNotMatchAnythingQuickPass"],"proof_out":"../escape.json"}}}`,
	}, "\n") + "\n"

	var mcpOut, mcpErr bytes.Buffer
	mcpApp := &App{
		Stdin:   strings.NewReader(reqs),
		Stdout:  &mcpOut,
		Stderr:  &mcpErr,
		WorkDir: repo,
	}
	if code := mcpApp.Run([]string{"mcp", "--repo-dir", repo}); code != 0 {
		t.Fatalf("mcp exited %d: %s", code, mcpErr.String())
	}
	lines := strings.Split(strings.TrimSpace(mcpOut.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("expected 7 MCP responses, got %d:\n%s", len(lines), mcpOut.String())
	}
	for _, toolName := range []string{"memory_for_paths", "memory_propose", "memory_stale", "context_compile", "run_compressed"} {
		if !strings.Contains(lines[0], toolName) {
			t.Fatalf("tools/list missing %s: %s", toolName, lines[0])
		}
	}
	if !strings.Contains(lines[1], "mem-db-cap") || !strings.Contains(lines[1], `"isError":false`) {
		t.Fatalf("memory_for_paths failed: %s", lines[1])
	}
	if !strings.Contains(lines[2], "mem-mcp") || !strings.Contains(lines[2], `"isError":false`) {
		t.Fatalf("memory_propose failed: %s", lines[2])
	}
	if !strings.Contains(lines[3], `"isError":false`) {
		t.Fatalf("memory_stale failed: %s", lines[3])
	}
	if !strings.Contains(lines[4], "context_pack") || !strings.Contains(lines[4], `"isError":false`) {
		t.Fatalf("context_compile failed: %s", lines[4])
	}
	if !strings.Contains(lines[5], "PASS:") || !strings.Contains(lines[5], `"isError":false`) {
		t.Fatalf("run_compressed happy path failed: %s", lines[5])
	}
	if _, err := os.Stat(filepath.Join(repo, ".slophound/mcp-proof.json")); err != nil {
		t.Fatalf("expected .slophound/mcp-proof.json from run_compressed: %v", err)
	}
	if !strings.Contains(lines[6], "outside MCP workspace root") {
		t.Fatalf("expected confinement error on ../escape.json, got: %s", lines[6])
	}
}
