package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

type workflowMCPMockRunner struct {
	mu             sync.Mutex
	calls          []string
	prReviews      string
	trackedComment string
}

func (m *workflowMCPMockRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		return board.ExecRunner{}.Run(dir, stdin, name, args...)
	}
	joined := name + " " + strings.Join(args, " ")
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, joined)
	switch {
	case strings.Contains(joined, "gh api user"):
		return []byte(`{"login":"reviewer-bot"}`), nil, nil
	case strings.Contains(joined, "gh pr view 34") && strings.Contains(joined, "reviews,comments"):
		if m.prReviews != "" {
			if m.trackedComment != "" {
				return []byte(strings.Replace(m.prReviews, `"comments":[]`, `"comments":[{"body":`+mustJSONString(m.trackedComment)+`,"createdAt":"2026-12-02T01:05:00Z"}]`, 1)), nil, nil
			}
			return []byte(m.prReviews), nil, nil
		}
		return []byte(`{"number":34,"url":"https://github.com/acme/demo/pull/34","body":"Closes #88","baseRefName":"main","headRefOid":"abcdef1234567","labels":[],"reviews":[{"submittedAt":"2026-12-02T01:00:00Z","state":"CHANGES_REQUESTED","body":"## Independent AI PR Review\n\n**Review Round:** 1\n**Checked Head:** abcdef1234567\n**Verdict:** ` + "`REQUEST_CHANGES`" + `\n\n### Findings\n- [DEFECT] Bug.\n","commit":{"oid":"abcdef1234567"}}],"comments":[]}`), nil, nil
	case strings.Contains(joined, "gh pr view 34"):
		return []byte(`{"number":34,"title":"feat(mcp): workflow","body":"## Summary\nCloses #88\nAdd MCP workflow parity.\n\n## Verification\nRAN: go test\nRESULT: pass\nTESTS: pass\nSEEDS: none\nNOT RUN: none\n","author":{"login":"author-dev"},"baseRefName":"main","headRefName":"feat/88-mcp-workflow-parity","headRefOid":"abcdef1234567","labels":[{"name":"status:needs-review"}],"reviews":[{"submittedAt":"2026-12-02T01:00:00Z","state":"CHANGES_REQUESTED","body":"## Independent AI PR Review\n\n**Review Round:** 1\n**Checked Head:** abcdef1234567\n**Verdict:** ` + "`REQUEST_CHANGES`" + `\n\n### Findings\n- [DEFECT] Bug.\n","commit":{"oid":"abcdef1234567"}}],"comments":[]}`), nil, nil
	case strings.Contains(joined, "gh pr diff 34"):
		return []byte("diff --git a/main.go b/main.go\n+package main\n+func LongLineForTruncationTest() string { return \"abcdefghijklmnopqrstuvwxyz0123456789\" }\n"), nil, nil
	case strings.Contains(joined, "gh issue view 88"):
		return []byte(`{"number":88,"title":"feat(mcp): parity","body":"## Objective\nExpose workflow tools.","labels":[{"name":"status:needs-review"}]}`), nil, nil
	case strings.Contains(joined, "gh issue create"):
		return []byte("https://github.com/acme/demo/issues/99\n"), nil, nil
	case strings.Contains(joined, "gh pr comment"):
		if strings.Contains(string(stdin), "Tracked-In:") {
			m.trackedComment = string(stdin)
		}
		return []byte("ok"), nil, nil
	case strings.Contains(joined, "gh pr review 34"),
		strings.Contains(joined, "gh pr edit"),
		strings.Contains(joined, "gh issue edit"):
		return []byte("ok"), nil, nil
	default:
		return []byte("{}"), nil, nil
	}
}

type rpcTestResp struct {
	ID     json.RawMessage `json:"id"`
	Result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func runCLIMCPRequests(t *testing.T, workDir string, runner board.Runner, reqs []string) []rpcTestResp {
	t.Helper()
	var out, errBuf bytes.Buffer
	app := &App{
		Stdin:   strings.NewReader(strings.Join(reqs, "\n") + "\n"),
		Stdout:  &out,
		Stderr:  &errBuf,
		Runner:  runner,
		Now:     func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) },
		WorkDir: workDir,
	}
	if code := app.Run([]string{"mcp"}); code != 0 {
		t.Fatalf("mcp exited %d: %s", code, errBuf.String())
	}
	rawLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(rawLines) != len(reqs) {
		t.Fatalf("got %d responses, want %d:\n%s", len(rawLines), len(reqs), out.String())
	}
	resps := make([]rpcTestResp, len(rawLines))
	for i, line := range rawLines {
		if err := json.Unmarshal([]byte(line), &resps[i]); err != nil {
			t.Fatalf("unmarshal response[%d] %q: %v", i, line, err)
		}
	}
	return resps
}

func respText(r rpcTestResp) string {
	if len(r.Result.Content) == 0 {
		return ""
	}
	return r.Result.Content[0].Text
}

func TestCLIMCPWorkflowCheckAndReviewBridges(t *testing.T) {
	dir := initCLIRepo(t)
	runGitCLI(t, dir, "remote", "add", "origin", "https://github.com/acme/demo.git")

	subRepo := filepath.Join(dir, "sub")
	writeFileCLI(t, subRepo, ".slophound.json", `{"version":1,"review":{"max_rounds":1}}`+"\n")
	writeFileCLI(t, dir, "dirty.go", "package main\nfunc DirtyBad() { panic(\"boom\") }\n")
	writeFileCLI(t, dir, "dirty_fast.ts", "export function f() { throw new Error(\"not implemented\"); }\n")

	runner := &workflowMCPMockRunner{}
	resps := runCLIMCPRequests(t, dir, runner, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_check","arguments":{"dirty":true,"fast":true}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_check","arguments":{"staged":true,"dirty":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_review_pack","arguments":{"pr":34,"max_rounds":1}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_review_pack","arguments":{"pr":34,"max_rounds":1,"force":true,"max_diff_chars":30}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_review_pack","arguments":{"pr":34,"max_diff_chars":0}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"slophound_review_gate","arguments":{"pr":34,"repo_dir":"sub"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"slophound_review_gate","arguments":{"pr":34,"max_rounds":3}}}`,
	})

	if !resps[0].Result.IsError || !strings.Contains(respText(resps[0]), "SLOP-STUB") || strings.Contains(respText(resps[0]), "GO-PROD-PANIC") {
		t.Fatalf("expected dirty+fast check to catch SLOP-STUB and skip GO-PROD-PANIC, got: %+v", resps[0])
	}
	if resps[1].Error == nil || resps[1].Error.Code != -32602 || !strings.Contains(resps[1].Error.Message, "staged and dirty") {
		t.Fatalf("expected -32602 for staged+dirty, got: %+v", resps[1])
	}
	if !resps[2].Result.IsError || !strings.Contains(respText(resps[2]), "CIRCUIT-BREAKER") {
		t.Fatalf("expected review_pack max_rounds=1 to hit CIRCUIT-BREAKER, got: %+v", resps[2])
	}
	if resps[3].Result.IsError || !strings.Contains(respText(resps[3]), "truncated") {
		t.Fatalf("expected review_pack force+max_diff_chars=30 to succeed and truncate diff, got: %+v", resps[3])
	}
	if resps[4].Error == nil || resps[4].Error.Code != -32602 {
		t.Fatalf("expected -32602 for max_diff_chars=0, got: %+v", resps[4])
	}
	if !resps[5].Result.IsError || !strings.Contains(respText(resps[5]), "CIRCUIT-BREAKER") {
		t.Fatalf("expected review_gate with repo_dir=sub (max_rounds=1) to hit CIRCUIT-BREAKER, got: %+v", resps[5])
	}
	if !resps[6].Result.IsError || !strings.Contains(respText(resps[6]), "REQUEST-CHANGES") {
		t.Fatalf("expected review_gate with max_rounds=3 to report REQUEST-CHANGES, got: %+v", resps[6])
	}
}

func TestCLIMCPWorkflowPrePRAndPRMetaBridges(t *testing.T) {
	dir := initPrePRGitRepo(t)
	writeFileCLI(t, dir, "pkg/calc.go", "package pkg\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n\nfunc Sub(a, b int) int {\n\treturn a - b\n}\n")
	writeFileCLI(t, dir, "web/app.ts", "export function greet() {\n  return 'hi'\n}\n")
	runGitCLI(t, dir, "add", "-A")
	runGitCLI(t, dir, "commit", "-q", "-m", "feat: add sub and greet")

	writeFileCLI(t, dir, "cov-zero.out", "mode: set\ngithub.com/acme/demo/pkg/calc.go:7.22,9.2 1 0\n")
	writeFileCLI(t, dir, "cov-pass.out", "mode: set\ngithub.com/acme/demo/pkg/calc.go:7.22,9.2 1 1\n")
	writeFileCLI(t, dir, "lcov-pass.info", "SF:web/app.ts\nDA:1,1\nDA:2,1\nend_of_record\n")
	writeFileCLI(t, dir, "proof.json", `{"command":"go test ./...","exit_code":0,"summary":"ok pkg 0.1s","stdout_sha256":"abc123def456","duration_ms":42}`+"\n")
	validBody := "## Summary\nCloses #88\nAdd workflow parity.\n\n## Verification\nRAN: go test ./...\nRESULT: pass\nTESTS: ok\nSEEDS: none\nNOT RUN: none\n"
	writeFileCLI(t, dir, "body.md", validBody)

	resps := runCLIMCPRequests(t, dir, &workflowMCPMockRunner{}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"base":"main","head":"HEAD","coverprofile":"cov-zero.out","skip_paths":true}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"base":"main","head":"HEAD","title":"feat(mcp): parity","branch":"feat/88-mcp-parity","body_file":"body.md","proof":"proof.json","coverprofile":"cov-pass.out","lcov":"lcov-pass.info","skip_paths":true,"format":"json"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat(mcp): parity","branch":"feat/88-mcp-parity","body":` + mustJSON(t, validBody) + `}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat(mcp): parity","branch":"feat/88-mcp-parity","body_file":"body.md"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat(mcp): parity","branch":"feat/88-mcp-parity","body":"## Summary\nCloses #88\nSynthesize verification.\n","proof":"proof.json"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat(mcp): parity","body":"x","body_file":"body.md"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat(mcp): parity"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"body":"x"}}}`,
	})

	if !resps[0].Result.IsError || !strings.Contains(respText(resps[0]), "[DIFF-COV]") {
		t.Fatalf("expected pre_pr 0%% diff coverage failure, got: %+v", resps[0])
	}
	if resps[1].Result.IsError || !strings.Contains(respText(resps[1]), `"ok": true`) {
		t.Fatalf("expected pre_pr json pass, got: %+v", resps[1])
	}
	if resps[2].Result.IsError || !strings.Contains(respText(resps[2]), "validation passed") {
		t.Fatalf("expected pr_meta inline body pass, got: %+v", resps[2])
	}
	if resps[3].Result.IsError || !strings.Contains(respText(resps[3]), "validation passed") {
		t.Fatalf("expected pr_meta body_file pass, got: %+v", resps[3])
	}
	if resps[4].Result.IsError || !strings.Contains(respText(resps[4]), "validation passed") {
		t.Fatalf("expected pr_meta proof pass, got: %+v", resps[4])
	}
	for _, idx := range []int{5, 6, 7} {
		if resps[idx].Error == nil || resps[idx].Error.Code != -32602 {
			t.Fatalf("expected -32602 at idx=%d, got: %+v", idx, resps[idx])
		}
	}
}

func TestCLIMCPWorkflowReviewSubmitClaimAndUnblockBridges(t *testing.T) {
	dir := initCLIRepo(t)
	runGitCLI(t, dir, "remote", "add", "origin", "https://github.com/acme/demo.git")

	reviewClean := "## Independent AI PR Review\n\n**Review Round:** 1\n**Checked Head:** abcdef1234567\n**Verdict:** `APPROVE`\n\n### Findings\nNone.\n"
	reviewWithNIT := "## Independent AI PR Review\n\n**Review Round:** 1\n**Checked Head:** abcdef1234567\n**Verdict:** `APPROVE`\n\n### Findings\n- [NIT] Consider renaming helper.\n"
	writeFileCLI(t, dir, "review.md", reviewWithNIT)

	lb := board.LocalBoard{
		Version: 1,
		Items: []board.LocalBoardItem{
			{Number: 1, Title: "prereq", Status: board.LocalStatusDone, Labels: []string{board.LocalStatusDone}},
			{Number: 2, Title: "blocked task", Body: "### Task Dependencies\n- #1\n", Status: board.LocalStatusBlocked, Labels: []string{board.LocalStatusBlocked}},
			{Number: 88, Title: "feat(mcp): parity", Status: board.LocalStatusReady, Labels: []string{board.LocalStatusReady}},
		},
	}
	if err := board.SaveLocalBoard(dir, lb); err != nil {
		t.Fatal(err)
	}

	approvedPayload := `{"number":34,"url":"https://github.com/acme/demo/pull/34","body":"Closes #88","baseRefName":"main","headRefOid":"abcdef1234567","labels":[],"reviews":[{"submittedAt":"2026-12-02T01:00:00Z","state":"APPROVED","body":` + mustJSON(t, reviewWithNIT) + `,"commit":{"oid":"abcdef1234567"}}],"comments":[]}`
	runner := &workflowMCPMockRunner{prReviews: approvedPayload}

	resps := runCLIMCPRequests(t, dir, runner, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":34,"dry_run":true,"body":` + mustJSON(t, reviewClean) + `}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":34,"body_file":"review.md","auto_track_nits":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":0,"body":"x"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":34,"body":"x","body_file":"review.md"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":34}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"slophound_plan_unblock","arguments":{"local":true,"dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"slophound_plan_unblock","arguments":{"local":true}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"slophound_claim","arguments":{"issue":88,"local":true,"type":"feat","slug":"mcp-claim-test"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"slophound_claim","arguments":{"issue":0}}}`,
	})

	if resps[0].Result.IsError || !strings.Contains(respText(resps[0]), "[dry-run]") {
		t.Fatalf("expected review_submit dry_run pass, got: %+v", resps[0])
	}
	if resps[1].Result.IsError || !strings.Contains(respText(resps[1]), "auto-tracked 1 NIT") {
		t.Fatalf("expected review_submit auto_track_nits pass, got: %+v", resps[1])
	}
	for _, idx := range []int{2, 3, 4, 8} {
		if resps[idx].Error == nil || resps[idx].Error.Code != -32602 {
			t.Fatalf("expected -32602 at idx=%d, got: %+v", idx, resps[idx])
		}
	}
	if resps[5].Result.IsError || !strings.Contains(respText(resps[5]), "[dry-run] would unblock #2") {
		t.Fatalf("expected plan_unblock dry_run output, got: %+v", resps[5])
	}
	if resps[6].Result.IsError || !strings.Contains(respText(resps[6]), "#2 -> status:ready") {
		t.Fatalf("expected plan_unblock promotion output, got: %+v", resps[6])
	}
	if resps[7].Result.IsError || !strings.Contains(respText(resps[7]), "feat/88-mcp-claim-test") {
		t.Fatalf("expected claim branch creation, got: %+v", resps[7])
	}
}

func TestCLIMCPWorkflowFileConfinementAndStdinErrors(t *testing.T) {
	dir := initCLIRepo(t)
	outside := t.TempDir()
	outFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	symFile := filepath.Join(dir, "sym-proof.json")
	symErr := os.Symlink(outFile, symFile)

	reqs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"body_file":"-"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"proof":"-"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat: x","body_file":"-"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"slophound_pr_meta","arguments":{"title":"feat: x","proof":"-"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slophound_review_submit","arguments":{"pr":34,"body_file":"-"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"coverprofile":"../escape.out"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"lcov":"../escape.lcov"}}}`,
	}
	if symErr == nil {
		reqs = append(reqs, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"slophound_pre_pr","arguments":{"proof":"sym-proof.json"}}}`)
	}

	resps := runCLIMCPRequests(t, dir, &workflowMCPMockRunner{}, reqs)
	for i, r := range resps {
		if r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("req[%d] expected -32602, got %+v", i, r)
		}
	}
	for _, idx := range []int{0, 1, 3} {
		if !strings.Contains(resps[idx].Error.Message, "stdin path is not allowed") {
			t.Errorf("req[%d] message=%q, want 'stdin path is not allowed'", idx, resps[idx].Error.Message)
		}
	}
	for _, idx := range []int{2, 4} {
		if !strings.Contains(resps[idx].Error.Message, "pass inline body instead") {
			t.Errorf("req[%d] message=%q, want 'pass inline body instead'", idx, resps[idx].Error.Message)
		}
	}
	for _, idx := range []int{5, 6} {
		if !strings.Contains(resps[idx].Error.Message, "outside MCP workspace root") {
			t.Errorf("req[%d] message=%q, want 'outside MCP workspace root'", idx, resps[idx].Error.Message)
		}
	}
	if symErr == nil && !strings.Contains(resps[7].Error.Message, "outside MCP workspace root") {
		t.Errorf("symlink req message=%q, want 'outside MCP workspace root'", resps[7].Error.Message)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
