package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeStdioProtocolLifecycleAndErrors(t *testing.T) {
	root := t.TempDir()
	inLines := []string{
		`not json at all`,
		`null`,
		`{}`,
		`[]`,
		`{"jsonrpc":"1.0","method":"ping"}`,
		`{"jsonrpc":"2.0"}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_check","arguments":{"skip_paths":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_doctor","arguments":{"repo_dir":"../escape"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"unknown_tool"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"unknown/method"}`,
	}
	var out, errBuf bytes.Buffer
	err := ServeStdio(strings.NewReader(strings.Join(inLines, "\n")+"\n"), &out, &errBuf, Config{
		Version: "0.3.1-test",
		WorkDir: root,
		Handlers: ToolHandlers{
			Check: func(args json.RawMessage, workDir string) (string, bool, error) {
				return "slophound check: PASS", false, nil
			},
			Status: func(args json.RawMessage, workDir string) (string, bool, error) {
				return "status ok", false, nil
			},
			Doctor: func(args json.RawMessage, workDir string) (string, bool, error) {
				var p struct {
					RepoDir string `json:"repo_dir"`
				}
				_ = json.Unmarshal(args, &p)
				if _, err := ConfineDir(workDir, p.RepoDir); err != nil {
					return "", false, err
				}
				return "doctor ok", false, nil
			},
			ReviewPack: func(args json.RawMessage, workDir string) (string, bool, error) {
				return "pack ok", false, nil
			},
			ReviewGate: func(args json.RawMessage, workDir string) (string, bool, error) {
				return "gate ok", true, nil
			},
			Explain: func(args json.RawMessage, workDir string) (string, bool, error) {
				return "Rule: GO-PROD-PANIC", false, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}

	rawResps := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 14 requests minus 1 notification = 13 responses strictly written to stdout.
	if len(rawResps) != 13 {
		t.Fatalf("got %d responses, want 13:\n%s", len(rawResps), out.String())
	}

	var parsed []rpcResponse
	for i, line := range rawResps {
		var r rpcResponse
		if uErr := json.Unmarshal([]byte(line), &r); uErr != nil {
			t.Fatalf("response[%d] invalid JSON %q: %v", i, line, uErr)
		}
		parsed = append(parsed, r)
	}

	if parsed[0].Error == nil || parsed[0].Error.Code != -32700 {
		t.Fatalf("expected -32700 parse error for malformed JSON, got %+v", parsed[0].Error)
	}
	for idx := 1; idx <= 5; idx++ {
		if parsed[idx].Error == nil || parsed[idx].Error.Code != -32600 {
			t.Fatalf("expected -32600 invalid request at idx=%d, got %+v", idx, parsed[idx].Error)
		}
	}
	if parsed[6].Error != nil || !strings.Contains(rawResps[6], "0.3.1-test") {
		t.Fatalf("expected initialize result with version, got %s", rawResps[6])
	}
	if parsed[7].Error != nil || string(parsed[7].ID) != "2" {
		t.Fatalf("expected ping response id=2 (notification must be silent), got %s", rawResps[7])
	}
	if !strings.Contains(rawResps[8], "slophound_check") || !strings.Contains(rawResps[8], "slophound_context") || !strings.Contains(rawResps[8], "slophound_review_gate") || !strings.Contains(rawResps[8], "slophound_plan_check") || !strings.Contains(rawResps[8], "slophound_plan_preview") || !strings.Contains(rawResps[8], "slophound_explain") || !strings.Contains(rawResps[8], "slophound_audit") {
		t.Fatalf("tools/list missing expected tools: %s", rawResps[8])
	}
	if !strings.Contains(rawResps[9], "slophound check: PASS") || !strings.Contains(rawResps[9], `"isError":false`) {
		t.Fatalf("tools/call slophound_check failed: %s", rawResps[9])
	}
	if parsed[10].Error == nil || parsed[10].Error.Code != -32602 || !strings.Contains(parsed[10].Error.Message, "outside MCP workspace root") {
		t.Fatalf("expected -32602 confinement error on ../escape, got %+v", parsed[10].Error)
	}
	if parsed[11].Error == nil || parsed[11].Error.Code != -32602 {
		t.Fatalf("expected -32602 for unknown tool, got %+v", parsed[11].Error)
	}
	if parsed[12].Error == nil || parsed[12].Error.Code != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", parsed[12].Error)
	}
}

func TestServeStdioExplainToolDispatch(t *testing.T) {
	inLines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_explain","arguments":{"rule_id":"GO-PROD-PANIC"}}}`,
	}
	var out, errBuf bytes.Buffer
	err := ServeStdio(strings.NewReader(strings.Join(inLines, "\n")+"\n"), &out, &errBuf, Config{
		Version: "0.4.1-test",
		WorkDir: t.TempDir(),
		Handlers: ToolHandlers{
			Explain: func(args json.RawMessage, _ string) (string, bool, error) {
				var p struct {
					RuleID string `json:"rule_id"`
				}
				_ = json.Unmarshal(args, &p)
				return "explained:" + p.RuleID, false, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `"isError":false`) || !strings.Contains(got, "explained:GO-PROD-PANIC") {
		t.Fatalf("unexpected slophound_explain response: %s", got)
	}
}

func TestServeStdioAuditToolDispatch(t *testing.T) {
	inLines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_audit","arguments":{"no_baseline":true}}}`,
	}
	var out, errBuf bytes.Buffer
	err := ServeStdio(strings.NewReader(strings.Join(inLines, "\n")+"\n"), &out, &errBuf, Config{
		Version: "0.4.1-test",
		WorkDir: t.TempDir(),
		Handlers: ToolHandlers{
			Audit: func(args json.RawMessage, _ string) (string, bool, error) {
				var p struct {
					NoBaseline bool `json:"no_baseline"`
				}
				_ = json.Unmarshal(args, &p)
				if !p.NoBaseline {
					return "missing no_baseline", true, nil
				}
				return `{"score":100,"ok":true}`, false, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `"isError":false`) || !strings.Contains(got, "100") {
		t.Fatalf("unexpected slophound_audit response: %s", got)
	}
}

func TestConfineDirAcceptsSubdirAndRejectsOutside(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	sub := filepath.Join(root, "subrepo")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ConfineDir(root, "subrepo")
	if err != nil || !strings.HasSuffix(got, "subrepo") {
		t.Fatalf("ConfineDir(subrepo) = (%q, %v)", got, err)
	}
	if _, err := ConfineDir(root, "../"); err == nil {
		t.Fatalf("expected error for parent traversal")
	}
	if _, err := ConfineDir(root, outside); err == nil {
		t.Fatalf("expected error for outside absolute path %q", outside)
	}
	linkPath := filepath.Join(root, "escape-link")
	if err := os.Symlink(outside, linkPath); err == nil {
		if _, err := ConfineDir(root, "escape-link"); err == nil {
			t.Fatalf("expected error for symlink escaping root")
		}
	}
}

func TestConfineFileAcceptsRegularFileAndRejectsEscapesAndDirs(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outFile := filepath.Join(outside, "secret.json")
	if err := os.WriteFile(outFile, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "plans")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	planFile := filepath.Join(sub, "slices.json")
	if err := os.WriteFile(planFile, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ConfineFile(root, "plans/slices.json")
	if err != nil || !strings.HasSuffix(got, filepath.Join("plans", "slices.json")) {
		t.Fatalf("ConfineFile(plans/slices.json) = (%q, %v)", got, err)
	}
	for _, bad := range []string{"", ".", "plans", "../secret.json", outFile} {
		if _, err := ConfineFile(root, bad); err == nil {
			t.Fatalf("ConfineFile(%q) expected error, got nil", bad)
		}
	}
	linkFile := filepath.Join(root, "escape-file.json")
	if err := os.Symlink(outFile, linkFile); err == nil {
		if _, err := ConfineFile(root, "escape-file.json"); err == nil {
			t.Fatalf("expected ConfineFile error for symlink escaping root")
		}
	}
}

func TestConfineOutFileValidAndRejectsEscapesAndSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	subDir := filepath.Join(root, "artifacts")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := ConfineOutFile(root, ".slophound/proof.json")
	if err != nil || !strings.HasSuffix(got, filepath.Join(".slophound", "proof.json")) {
		t.Fatalf("ConfineOutFile valid failed: (%q, %v)", got, err)
	}
	for _, bad := range []string{"", ".", "artifacts", "../escape.json", filepath.Join(outside, "proof.json")} {
		if _, err := ConfineOutFile(root, bad); err == nil {
			t.Fatalf("ConfineOutFile(%q) expected error, got nil", bad)
		}
	}

	symDir := filepath.Join(root, "sym-dir")
	if err := os.Symlink(outside, symDir); err == nil {
		if _, err := ConfineOutFile(root, "sym-dir/proof.json"); err == nil {
			t.Fatalf("expected ConfineOutFile error for symlinked parent directory")
		}
	}
	outFile := filepath.Join(outside, "target.json")
	_ = os.WriteFile(outFile, []byte("{}"), 0o644)
	symFile := filepath.Join(root, "sym-proof.json")
	if err := os.Symlink(outFile, symFile); err == nil {
		if _, err := ConfineOutFile(root, "sym-proof.json"); err == nil {
			t.Fatalf("expected ConfineOutFile error for symlinked target file")
		}
	}
}
