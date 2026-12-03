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
		Version: "0.3.0-test",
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
		},
	})
	if err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}

	rawResps := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 9 requests minus 1 notification = 8 responses strictly written to stdout.
	if len(rawResps) != 8 {
		t.Fatalf("got %d responses, want 8:\n%s", len(rawResps), out.String())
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
	if parsed[1].Error != nil || !strings.Contains(rawResps[1], "0.3.0-test") {
		t.Fatalf("expected initialize result with version, got %s", rawResps[1])
	}
	if parsed[2].Error != nil || string(parsed[2].ID) != "2" {
		t.Fatalf("expected ping response id=2 (notification must be silent), got %s", rawResps[2])
	}
	if !strings.Contains(rawResps[3], "slophound_check") || !strings.Contains(rawResps[3], "slophound_review_gate") {
		t.Fatalf("tools/list missing expected tools: %s", rawResps[3])
	}
	if !strings.Contains(rawResps[4], "slophound check: PASS") || !strings.Contains(rawResps[4], `"isError":false`) {
		t.Fatalf("tools/call slophound_check failed: %s", rawResps[4])
	}
	if parsed[5].Error == nil || parsed[5].Error.Code != -32602 || !strings.Contains(parsed[5].Error.Message, "outside MCP workspace root") {
		t.Fatalf("expected -32602 confinement error on ../escape, got %+v", parsed[5].Error)
	}
	if parsed[6].Error == nil || parsed[6].Error.Code != -32602 {
		t.Fatalf("expected -32602 for unknown tool, got %+v", parsed[6].Error)
	}
	if parsed[7].Error == nil || parsed[7].Error.Code != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", parsed[7].Error)
	}
}

func TestConfineDirAcceptsSubdirAndRejectsOutside(t *testing.T) {
	root := t.TempDir()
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
}
