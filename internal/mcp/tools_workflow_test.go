package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolsListIncludesWorkflowParityAndNewFields(t *testing.T) {
	var out, errBuf bytes.Buffer
	err := ServeStdio(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out, &errBuf, Config{
		Version: "0.5.1-test",
		WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("ServeStdio error: %v", err)
	}

	var resp struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Required   []string       `json:"required"`
					Properties map[string]any `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
		t.Fatalf("unmarshal tools/list response: %v\nraw: %s", err, out.String())
	}

	byName := make(map[string]struct {
		Required   []string
		Properties map[string]any
	}, len(resp.Result.Tools))
	for _, tool := range resp.Result.Tools {
		byName[tool.Name] = struct {
			Required   []string
			Properties map[string]any
		}{
			Required:   tool.InputSchema.Required,
			Properties: tool.InputSchema.Properties,
		}
	}

	expectedProps := map[string][]string{
		"slophound_check":         {"base", "head", "staged", "dirty", "fast", "skip_paths", "packs", "format", "repo_dir"},
		"slophound_review_pack":   {"pr", "repo", "allow_same_user", "force", "max_diff_chars", "max_rounds", "repo_dir"},
		"slophound_review_gate":   {"pr", "repo", "max_rounds", "format", "repo_dir"},
		"slophound_pre_pr":        {"base", "head", "title", "branch", "body_file", "proof", "coverprofile", "lcov", "skip_paths", "format", "repo_dir"},
		"slophound_pr_meta":       {"title", "branch", "body", "body_file", "proof", "base", "head", "range", "repo_dir"},
		"slophound_review_submit": {"pr", "repo", "body", "body_file", "allow_same_user", "auto_track_nits", "max_rounds", "dry_run", "repo_dir"},
		"slophound_claim":         {"issue", "type", "slug", "resume", "local", "repo", "repo_dir"},
		"slophound_plan_unblock":  {"dry_run", "local", "repo", "repo_dir"},
	}
	for toolName, wantKeys := range expectedProps {
		schema, ok := byName[toolName]
		if !ok {
			t.Fatalf("tools/list missing %q", toolName)
		}
		for _, k := range wantKeys {
			if _, exists := schema.Properties[k]; !exists {
				t.Errorf("tool %q missing property %q", toolName, k)
			}
		}
	}

	assertContains := func(tool string, got []string, want string) {
		t.Helper()
		for _, s := range got {
			if s == want {
				return
			}
		}
		t.Errorf("tool %q required=%v missing %q", tool, got, want)
	}
	assertContains("slophound_pr_meta", byName["slophound_pr_meta"].Required, "title")
	assertContains("slophound_review_submit", byName["slophound_review_submit"].Required, "pr")
	assertContains("slophound_claim", byName["slophound_claim"].Required, "issue")
}

func TestWorkflowToolsDispatchRoundTripsAndErrors(t *testing.T) {
	root := t.TempDir()
	inLines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_check","arguments":{"dirty":true,"fast":true}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_review_pack","arguments":{"pr":88,"force":true,"max_diff_chars":12000,"max_rounds":4}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"title":"feat(mcp): parity","skip_paths":true,"format":"json"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat(mcp): parity","body":"## Summary\nCloses #88\n"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":88,"dry_run":true,"body":"review"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"slophound_claim","arguments":{"issue":88,"local":true}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"slophound_plan_unblock","arguments":{"dry_run":true,"local":true}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":0}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"slophound_plan_unblock","arguments":"not-an-object"}}`,
	}

	var out, errBuf bytes.Buffer
	err := ServeStdio(strings.NewReader(strings.Join(inLines, "\n")+"\n"), &out, &errBuf, Config{
		Version: "0.5.1-test",
		WorkDir: root,
		Handlers: ToolHandlers{
			Check: func(args json.RawMessage, workDir string) (string, bool, error) {
				var p struct {
					Dirty bool `json:"dirty"`
					Fast  bool `json:"fast"`
				}
				if uErr := json.Unmarshal(args, &p); uErr != nil {
					return "", false, uErr
				}
				if !p.Dirty || !p.Fast || workDir != root {
					return "bad check args", true, nil
				}
				return "check dirty fast ok", false, nil
			},
			ReviewPack: func(args json.RawMessage, _ string) (string, bool, error) {
				var p struct {
					PR           int  `json:"pr"`
					Force        bool `json:"force"`
					MaxDiffChars int  `json:"max_diff_chars"`
					MaxRounds    int  `json:"max_rounds"`
				}
				_ = json.Unmarshal(args, &p)
				if p.PR != 88 || !p.Force || p.MaxDiffChars != 12000 || p.MaxRounds != 4 {
					return "bad pack args", true, nil
				}
				return "pack force ok", false, nil
			},
			PrePR: func(args json.RawMessage, workDir string) (string, bool, error) {
				if workDir != root || !strings.Contains(string(args), `"skip_paths":true`) {
					return "bad pre_pr", true, nil
				}
				return "pre_pr ok", false, nil
			},
			PRMeta: func(args json.RawMessage, _ string) (string, bool, error) {
				if !strings.Contains(string(args), `"title":"feat(mcp): parity"`) {
					return "bad pr_meta", true, nil
				}
				return "pr_meta ok", false, nil
			},
			ReviewSubmit: func(args json.RawMessage, _ string) (string, bool, error) {
				var p struct {
					PR int `json:"pr"`
				}
				_ = json.Unmarshal(args, &p)
				if p.PR <= 0 {
					return "", false, errors.New("pr must be a positive integer")
				}
				return "review_submit ok", true, nil
			},
			Claim: func(args json.RawMessage, _ string) (string, bool, error) {
				if !strings.Contains(string(args), `"issue":88`) {
					return "bad claim", true, nil
				}
				return "claim ok", false, nil
			},
			PlanUnblock: func(args json.RawMessage, _ string) (string, bool, error) {
				var p map[string]any
				if uErr := json.Unmarshal(args, &p); uErr != nil {
					return "", false, uErr
				}
				return "unblock ok", false, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("ServeStdio error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("got %d responses, want 9:\n%s", len(lines), out.String())
	}
	wantSubstrings := []struct {
		idx int
		sub string
	}{
		{0, "check dirty fast ok"},
		{1, "pack force ok"},
		{2, "pre_pr ok"},
		{3, "pr_meta ok"},
		{4, `"isError":true`},
		{5, "claim ok"},
		{6, "unblock ok"},
	}
	for _, w := range wantSubstrings {
		if !strings.Contains(lines[w.idx], w.sub) {
			t.Errorf("response[%d] = %s, want substring %q", w.idx, lines[w.idx], w.sub)
		}
	}
	for _, errIdx := range []int{7, 8} {
		var r rpcResponse
		if uErr := json.Unmarshal([]byte(lines[errIdx]), &r); uErr != nil {
			t.Fatalf("unmarshal response[%d]: %v", errIdx, uErr)
		}
		if r.Error == nil || r.Error.Code != -32602 {
			t.Errorf("response[%d] expected -32602 error, got %+v", errIdx, r.Error)
		}
	}
}

func TestConfineDirAndFileEdgeCasesWithFSPath(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	nested := filepath.Join(root, "sub", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(root, "sub", "inside.txt")
	if err := os.WriteFile(regularFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}

	if got, err := ConfineDir(".", ""); err != nil || !filepath.IsAbs(got) {
		t.Fatalf("ConfineDir(\".\", \"\") = (%q, %v), want absolute path", got, err)
	}
	if got, err := ConfineFile(".", "tools.go"); err != nil || !filepath.IsAbs(got) {
		t.Fatalf("ConfineFile(\".\", \"tools.go\") = (%q, %v), want absolute path", got, err)
	}
	if got, err := ConfineDir(root, ""); err != nil || got != rootReal {
		t.Fatalf("ConfineDir(empty) = (%q, %v), want %q", got, err, rootReal)
	}
	if got, err := ConfineDir(root, root); err != nil || got != rootReal {
		t.Fatalf("ConfineDir(root) = (%q, %v), want %q", got, err, rootReal)
	}
	if got, err := ConfineDir(root, nested); err != nil || got != filepath.Join(rootReal, "sub", "nested") {
		t.Fatalf("ConfineDir(abs nested) = (%q, %v)", got, err)
	}
	if _, err := ConfineDir(root, "missing-dir"); err == nil {
		t.Fatal("expected error for nonexistent ConfineDir target")
	}
	if _, err := ConfineDir(root, "sub/inside.txt"); err == nil {
		t.Fatal("expected error for regular file passed to ConfineDir")
	}
	if _, err := ConfineDir(root, "sub/../sub"); err == nil {
		t.Fatal("expected error for '..' segment in ConfineDir")
	}

	if got, err := ConfineFile(root, regularFile); err != nil || got != filepath.Join(rootReal, "sub", "inside.txt") {
		t.Fatalf("ConfineFile(abs inside) = (%q, %v)", got, err)
	}
	if _, err := ConfineFile(root, "sub/../sub/inside.txt"); err == nil {
		t.Fatal("expected error for '..' segment in ConfineFile")
	}
	if _, err := ConfineFile(root, "sub/missing.txt"); err == nil {
		t.Fatal("expected error for nonexistent ConfineFile target")
	}

	symDir := filepath.Join(root, "symdir")
	if err := os.Symlink(outside, symDir); err == nil {
		if _, err := ConfineDir(root, "symdir"); err == nil {
			t.Fatal("expected ConfineDir error for symlink directory")
		}
		outFile := filepath.Join(outside, "leak.txt")
		_ = os.WriteFile(outFile, []byte("x"), 0o644)
		if _, err := ConfineFile(root, "symdir/leak.txt"); err == nil {
			t.Fatal("expected ConfineFile error for symlinked parent directory")
		}
	}

	insideLink := filepath.Join(root, "inside-link")
	if err := os.Symlink(filepath.Join(root, "sub"), insideLink); err == nil {
		if _, err := ConfineDir(root, "inside-link/nested"); err == nil {
			t.Fatal("expected ConfineDir error for symlinked intermediate segment")
		}
		if _, err := ConfineFile(root, "inside-link/inside.txt"); err == nil {
			t.Fatal("expected ConfineFile error for symlinked parent segment")
		}
	}
}
