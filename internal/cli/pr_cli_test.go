package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
)

type mockPRRunner struct {
	mu           sync.Mutex
	realExec     board.ExecRunner
	remoteURL    string
	openPRs      []prViewPayload
	pr           prViewPayload
	reviews      []map[string]any
	comments     []map[string]any
	issues       map[int]board.Issue
	blocked      []board.Issue
	createPRURL  string
	createIssURL string
	ghCalls      [][]string
	ghStdins     []string
	gitWrites    [][]string
	failCreate   bool
}

func (m *mockPRRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		if len(args) >= 3 && args[0] == "-C" {
			sub := args[2]
			if sub == "remote" && m.remoteURL != "" {
				return []byte(m.remoteURL + "\n"), nil, nil
			}
			if sub == "branch" {
				m.mu.Lock()
				m.gitWrites = append(m.gitWrites, append([]string(nil), args...))
				m.mu.Unlock()
			}
		}
		return m.realExec.Run(dir, stdin, name, args...)
	}
	if name != "gh" {
		return nil, nil, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.ghCalls = append(m.ghCalls, append([]string(nil), args...))
	m.ghStdins = append(m.ghStdins, string(stdin))

	if len(args) >= 2 && args[0] == "pr" && args[1] == "list" {
		out, _ := json.Marshal(m.openPRs)
		return out, nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "create" {
		if m.failCreate {
			return nil, []byte("simulated gh pr create failure"), errors.New("exit 1")
		}
		u := m.createPRURL
		if u == "" {
			u = "https://github.com/acme/demo/pull/42"
		}
		return []byte(u + "\n"), nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
		payload := map[string]any{
			"number":            m.pr.Number,
			"url":               m.pr.URL,
			"title":             m.pr.Title,
			"body":              m.pr.Body,
			"isDraft":           m.pr.IsDraft,
			"headRefName":       m.pr.HeadRefName,
			"headRefOid":        m.pr.HeadRefOid,
			"baseRefName":       m.pr.BaseRefName,
			"labels":            m.pr.Labels,
			"reviews":           m.reviews,
			"comments":          m.comments,
			"statusCheckRollup": m.pr.StatusCheckRollup,
		}
		out, _ := json.Marshal(payload)
		return out, nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "edit" {
		for i, a := range args {
			if a == "--body-file" {
				m.pr.Body = string(stdin)
			}
			if a == "--title" && i+1 < len(args) {
				m.pr.Title = args[i+1]
			}
		}
		return nil, nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "ready" {
		m.pr.IsDraft = false
		return nil, nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "comment" {
		m.comments = append(m.comments, map[string]any{
			"author":    map[string]any{"login": "reviewer"},
			"body":      string(stdin),
			"createdAt": "2026-12-16T12:00:00Z",
		})
		return nil, nil, nil
	}
	if len(args) >= 2 && args[0] == "issue" && args[1] == "create" {
		u := m.createIssURL
		if u == "" {
			u = "https://github.com/acme/demo/issues/999"
		}
		return []byte(u + "\n"), nil, nil
	}
	if len(args) >= 2 && args[0] == "issue" && args[1] == "list" {
		out, _ := json.Marshal(m.blocked)
		return out, nil, nil
	}
	if len(args) >= 2 && args[0] == "issue" && args[1] == "view" {
		num := lastArgInt(args)
		if iss, ok := m.issues[num]; ok {
			out, _ := json.Marshal(iss)
			return out, nil, nil
		}
		return []byte(`{"state":"OPEN","labels":[]}`), nil, nil
	}
	return nil, nil, nil
}

func lastArgInt(args []string) int {
	for i := len(args) - 1; i >= 0; i-- {
		if n, err := strconv.Atoi(strings.TrimSpace(args[i])); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func (m *mockPRRunner) hasGHPrefix(prefix string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.ghCalls {
		if strings.HasPrefix(strings.Join(c, " "), prefix) {
			return true
		}
	}
	return false
}

func (m *mockPRRunner) hasMutatingGHCall() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.ghCalls {
		if len(c) >= 2 && ((c[0] == "pr" && (c[1] == "create" || c[1] == "edit" || c[1] == "ready" || c[1] == "merge" || c[1] == "comment")) ||
			(c[0] == "issue" && (c[1] == "create" || c[1] == "edit" || c[1] == "comment"))) {
			return true
		}
	}
	return false
}

func (m *mockPRRunner) allDirectGHCallsHaveTerminator() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.ghCalls {
		if len(c) < 3 || c[2] != "--repo" {
			continue
		}
		if c[0] == "issue" && (c[1] == "create" || c[1] == "list") {
			continue
		}
		hasTerm := false
		for _, tok := range c {
			if tok == "--" {
				hasTerm = true
				break
			}
		}
		if !hasTerm {
			return false
		}
	}
	return true
}

func setupPRTestRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := initPrePRGitRepo(t)
	runGitCLI(t, repo, "remote", "add", "origin", "https://github.com/acme/demo.git")
	writeRepoText(t, filepath.Join(repo, "pkg", "calc.go"), "package pkg\n\nfunc Add(a, b int) int { return a + b }\nfunc Sub(a, b int) int { return a - b }\n")
	runGitCLI(t, repo, "add", "--", "pkg/calc.go")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: add sub")

	proofDir := filepath.Join(repo, ".slophound")
	proofPath := filepath.Join(proofDir, "proof.json")
	writeRepoText(t, proofPath, `{"command":"go test ./...","exit_code":0,"stdout_sha256":"deadbeef","summary":"PASS: 4 passed (12ms)","duration_ms":12}`)
	return repo, ".slophound/proof.json"
}

func TestPRCLIUsageAndFlagErrors(t *testing.T) {
	repo, _ := setupPRTestRepo(t)
	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf, Runner: &mockPRRunner{remoteURL: "https://github.com/acme/demo.git"}}

	for _, argv := range [][]string{
		{"pr", "--help"},
		{"pr", "open", "--help"},
		{"pr", "ready", "--help"},
		{"pr", "sync-body", "--help"},
		{"pr", "merge", "--help"},
	} {
		out.Reset()
		errBuf.Reset()
		if rc := app.Run(argv); rc != 0 {
			t.Fatalf("%v rc=%d, want 0 (stderr=%s)", argv, rc, errBuf.String())
		}
	}

	badCases := [][]string{
		{"pr"},
		{"pr", "bogus"},
		{"pr", "open"},
		{"pr", "open", "--title="},
		{"pr", "open", "--title", "feat: x", "--repo-dir", repo},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "--body-file", "x.md"},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "--proof="},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "--format=yaml"},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "--unknown"},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "extra-pos"},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "--base", "-bad"},
		{"pr", "open", "--title", "feat: x", "--body", "hi", "--head", "-bad"},
		{"pr", "ready"},
		{"pr", "ready", "not-a-pr"},
		{"pr", "ready", "42", "--proof="},
		{"pr", "ready", "42", "--format=toml"},
		{"pr", "ready", "42", "--unknown"},
		{"pr", "ready", "42", "extra"},
		{"pr", "sync-body"},
		{"pr", "sync-body", "abc"},
		{"pr", "sync-body", "42", "--ran="},
		{"pr", "sync-body", "42", "--format=xml"},
		{"pr", "merge"},
		{"pr", "merge", "0"},
		{"pr", "merge", "42", "--repo="},
		{"pr", "merge", "42", "--format=csv"},
		{"pr", "merge", "42", "--unknown"},
	}
	for _, argv := range badCases {
		out.Reset()
		errBuf.Reset()
		if rc := app.Run(argv); rc != 2 {
			t.Fatalf("%v rc=%d, want 2 (out=%s err=%s)", argv, rc, out.String(), errBuf.String())
		}
	}

	// Detached HEAD without --head fails with exit 2.
	runGitCLI(t, repo, "checkout", "--detach", "-q")
	out.Reset()
	errBuf.Reset()
	if rc := app.Run([]string{"pr", "open", "--repo-dir", repo, "--title", "feat: x", "--body", "## Summary\nX\nCloses #1"}); rc != 2 || !strings.Contains(errBuf.String(), "detached HEAD") {
		t.Fatalf("expected detached HEAD rc=2, got rc=%d err=%s", rc, errBuf.String())
	}
}

func TestPROpenProofConfinementAndSecurity(t *testing.T) {
	repo, proofRel := setupPRTestRepo(t)
	outsideDir := t.TempDir()
	outsideProof := filepath.Join(outsideDir, "proof.json")
	writeRepoText(t, outsideProof, `{"command":"go test","exit_code":0,"stdout_sha256":"aa","summary":"ok","duration_ms":1}`)

	runner := &mockPRRunner{
		remoteURL: "https://github.com/acme/demo.git",
		issues: map[int]board.Issue{
			87: {Number: 87, State: "OPEN", Labels: []board.Label{{Name: "status:in-progress"}, {Name: "status:ready"}}},
		},
	}
	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf, Runner: runner}

	// Proof path traversal and symlink confinement rejected with exit 2.
	for _, badProof := range []string{"../proof.json", outsideProof} {
		out.Reset()
		errBuf.Reset()
		rc := app.Run([]string{"pr", "open", "--repo-dir", repo, "--title", "feat(pr): add sub", "--body", "## Summary\nAdd sub.\n\nCloses #87", "--proof", badProof})
		if rc != 2 {
			t.Fatalf("expected exit 2 for unconfined --proof %q, got %d (err=%s)", badProof, rc, errBuf.String())
		}
	}
	symProof := filepath.Join(repo, "sym-proof.json")
	if err := os.Symlink(outsideProof, symProof); err == nil {
		out.Reset()
		errBuf.Reset()
		if rc := app.Run([]string{"pr", "open", "--repo-dir", repo, "--title", "feat(pr): add sub", "--body", "## Summary\nAdd sub.\n\nCloses #87", "--proof", "sym-proof.json"}); rc != 2 {
			t.Fatalf("expected exit 2 for symlink --proof, got %d", rc)
		}
		_ = os.Remove(symProof)
	}

	// Secret in body must be rejected BEFORE any gh mutation.
	out.Reset()
	errBuf.Reset()
	rc := app.Run([]string{
		"pr", "open", "--repo-dir", repo,
		"--title", "feat(pr): add sub",
		"--body", "## Summary\nLeaked token github_pat_" + "1234567890abcdefghijklmno\n\nCloses #87",
		"--proof", proofRel,
	})
	if rc != 1 || !strings.Contains(errBuf.String(), "secret detected") || runner.hasMutatingGHCall() {
		t.Fatalf("expected secret refusal rc=1 without gh mutation, got rc=%d err=%s calls=%v", rc, errBuf.String(), runner.ghCalls)
	}

	// Dry-run validates without mutating gh.
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{
		"pr", "open", "--repo-dir", repo,
		"--title", "feat(pr): add sub",
		"--body", "## Summary\nAdd sub helper.\n\nCloses #87",
		"--proof", proofRel,
		"--dry-run", "--format", "json",
	})
	if rc != 0 || runner.hasMutatingGHCall() {
		t.Fatalf("dry-run failed rc=%d err=%s calls=%v", rc, errBuf.String(), runner.ghCalls)
	}
	var dryRes PROpenResult
	if err := json.Unmarshal(out.Bytes(), &dryRes); err != nil || !dryRes.OK || !dryRes.DryRun || dryRes.TargetLabel != "status:needs-review" {
		t.Fatalf("unexpected dry-run JSON: err=%v res=%+v", err, dryRes)
	}

	// Happy path creates PR, populates ## Verification, and syncs PR + issue #87 labels.
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{
		"pr", "open", "--repo-dir", repo,
		"--title", "feat(pr): add sub",
		"--body", "## Summary\nAdd sub helper.\n\nCloses #87",
		"--proof", proofRel,
		"--format", "json",
	})
	if rc != 0 {
		t.Fatalf("happy path rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
	var openRes PROpenResult
	if err := json.Unmarshal(out.Bytes(), &openRes); err != nil || !openRes.OK || openRes.Action != "created" || openRes.PRNumber != 42 {
		t.Fatalf("unexpected open JSON: err=%v res=%+v", err, openRes)
	}
	if !runner.hasGHPrefix("pr create --repo acme/demo") || !runner.hasGHPrefix("pr edit --repo acme/demo --add-label status:needs-review -- 42") {
		t.Fatalf("missing expected gh pr create/edit calls: %v", runner.ghCalls)
	}
	if !runner.hasGHPrefix("issue edit --repo acme/demo --remove-label status:ready --remove-label status:in-progress --add-label status:needs-review -- 87") {
		t.Fatalf("missing expected issue label sync call: %v", runner.ghCalls)
	}
	if !runner.allDirectGHCallsHaveTerminator() {
		t.Fatalf("all direct gh calls must use '--' terminator: %v", runner.ghCalls)
	}
	createdBody := runner.ghStdins[1]
	if !strings.Contains(createdBody, "RAN: go test ./...") || !strings.Contains(createdBody, "SEEDS: none") || !strings.Contains(createdBody, "NOT RUN: none") {
		t.Fatalf("created PR body missing synthesized ## Verification:\n%s", createdBody)
	}

	// Draft open skips status:needs-review label sync; updating existing open PR uses gh pr edit.
	runner.ghCalls = nil
	runner.ghStdins = nil
	runner.openPRs = []prViewPayload{{Number: 42, URL: "https://github.com/acme/demo/pull/42", Labels: []board.Label{{Name: "status:in-progress"}}}}
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{
		"pr", "open", "--repo-dir", repo,
		"--title", "feat(pr): add sub wip",
		"--body", "## Summary\nWIP.\n\nRefs #87",
		"--proof", proofRel, "--draft",
	})
	if rc != 0 || !strings.Contains(out.String(), "UPDATED | pr=#42") {
		t.Fatalf("draft update rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
	if runner.hasGHPrefix("issue edit") {
		t.Fatalf("draft open must not sync issue labels: %v", runner.ghCalls)
	}
}

func TestPRSyncBodyAndReady(t *testing.T) {
	repo, proofRel := setupPRTestRepo(t)
	runner := &mockPRRunner{
		remoteURL: "https://github.com/acme/demo.git",
		pr: prViewPayload{
			Number:      42,
			URL:         "https://github.com/acme/demo/pull/42",
			Title:       "feat(pr): add sub",
			IsDraft:     true,
			HeadRefName: "feat/85-prepr-gate",
			BaseRefName: "main",
			Labels:      []board.Label{{Name: "status:in-progress"}},
			Body: "## Summary\nAdd sub.\n\nCloses #87\n\n## Verification\nRAN: old\nRESULT: old\nTESTS: old\nSEEDS: 123\nNOT RUN: e2e\n\n## Notes\nKeep me.\n",
		},
		issues: map[int]board.Issue{
			87: {Number: 87, State: "OPEN", Labels: []board.Label{{Name: "status:in-progress"}}},
		},
	}
	var out, errBuf bytes.Buffer
	app := &App{Stdout: &out, Stderr: &errBuf, Runner: runner}

	// sync-body --dry-run does not mutate gh and defaults SEEDS/NOT RUN to none when --proof replaces section.
	rc := app.Run([]string{"pr", "sync-body", "42", "--repo-dir", repo, "--proof", proofRel, "--dry-run", "--format", "json"})
	if rc != 0 || runner.hasMutatingGHCall() {
		t.Fatalf("sync-body dry-run rc=%d err=%s calls=%v", rc, errBuf.String(), runner.ghCalls)
	}
	var syncRes PRSyncBodyResult
	if err := json.Unmarshal(out.Bytes(), &syncRes); err != nil || !syncRes.OK || !syncRes.DryRun {
		t.Fatalf("unexpected sync-body dry-run JSON: err=%v res=%+v", err, syncRes)
	}
	if !strings.Contains(syncRes.Body, "RAN: go test ./...") || !strings.Contains(syncRes.Body, "SEEDS: none") || !strings.Contains(syncRes.Body, "NOT RUN: none") || !strings.Contains(syncRes.Body, "## Notes\nKeep me.") {
		t.Fatalf("sync-body did not cleanly replace ## Verification while preserving ## Notes:\n%s", syncRes.Body)
	}

	// sync-body rejects secret in explicit flag before gh pr edit.
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{"pr", "sync-body", "42", "--repo-dir", repo, "--tests", "AKIA" + "IOSFODNN7EXAMPLE"})
	if rc != 1 || !strings.Contains(errBuf.String(), "secret detected") || runner.hasMutatingGHCall() {
		t.Fatalf("expected secret refusal rc=1, got rc=%d err=%s calls=%v", rc, errBuf.String(), runner.ghCalls)
	}

	// pr ready with --proof refreshes body, marks draft ready, and syncs PR + issue #87 labels.
	runner.ghCalls = nil
	out.Reset()
	errBuf.Reset()
	rc = app.Run([]string{"pr", "ready", "42", "--repo-dir", repo, "--proof", proofRel, "--format", "json"})
	if rc != 0 {
		t.Fatalf("pr ready rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
	var readyRes PRReadyResult
	if err := json.Unmarshal(out.Bytes(), &readyRes); err != nil || !readyRes.OK || !readyRes.WasDraft || !readyRes.BodySynced {
		t.Fatalf("unexpected pr ready JSON: err=%v res=%+v", err, readyRes)
	}
	if !runner.hasGHPrefix("pr edit --repo acme/demo --body-file - -- 42") ||
		!runner.hasGHPrefix("pr ready --repo acme/demo -- 42") ||
		!runner.hasGHPrefix("pr edit --repo acme/demo --remove-label status:in-progress --add-label status:needs-review -- 42") ||
		!runner.hasGHPrefix("issue edit --repo acme/demo --remove-label status:in-progress --add-label status:needs-review -- 87") {
		t.Fatalf("missing expected pr ready gh calls: %v", runner.ghCalls)
	}
	if !runner.allDirectGHCallsHaveTerminator() {
		t.Fatalf("all direct gh calls must use '--': %v", runner.ghCalls)
	}
}

func TestPRMergeGatesAutoTrackNITsAndUnblock(t *testing.T) {
	repo, _ := setupPRTestRepo(t)
	headSHA := strings.TrimSpace(runGitOutputCLI(t, repo, "rev-parse", "HEAD"))

	basePR := func() prViewPayload {
		return prViewPayload{
			Number:      42,
			URL:         "https://github.com/acme/demo/pull/42",
			Title:       "feat(pr): add sub",
			Body:        "## Summary\nAdd sub.\n\nCloses #87\n",
			HeadRefName: "feat/85-prepr-gate",
			HeadRefOid:  headSHA,
			BaseRefName: "main",
			Labels:      []board.Label{{Name: "status:approved"}},
			StatusCheckRollup: []prStatusItem{
				{Typename: "CheckRun", Name: "go-test", Status: "COMPLETED", Conclusion: "SUCCESS"},
				{Typename: "StatusContext", Context: "ci/lint", State: "SUCCESS"},
			},
		}
	}
	approveReview := func(body string) map[string]any {
		return map[string]any{
			"author":      map[string]any{"login": "reviewer"},
			"body":        body,
			"state":       "APPROVED",
			"submittedAt": "2026-12-16T10:00:00Z",
			"commit":      map[string]any{"oid": headSHA},
		}
	}

	var out, errBuf bytes.Buffer
	runner := &mockPRRunner{remoteURL: "https://github.com/acme/demo.git", pr: basePR()}
	app := &App{Stdout: &out, Stderr: &errBuf, Runner: runner}

	// 1. status:blocked-human -> exit 3.
	runner.pr.Labels = []board.Label{{Name: "status:blocked-human"}}
	if rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo}); rc != 3 || runner.hasMutatingGHCall() {
		t.Fatalf("expected exit 3 on status:blocked-human, got rc=%d calls=%v", rc, runner.ghCalls)
	}

	// 2. isDraft -> exit 1.
	runner.pr = basePR()
	runner.pr.IsDraft = true
	if rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo}); rc != 1 || runner.hasMutatingGHCall() {
		t.Fatalf("expected exit 1 on draft PR, got rc=%d", rc)
	}

	// 3. Failing CheckRun & Pending StatusContext -> exit 1.
	for _, checks := range [][]prStatusItem{
		{{Typename: "CheckRun", Name: "go-test", Status: "COMPLETED", Conclusion: "FAILURE"}},
		{{Typename: "CheckRun", Name: "go-test", Status: "IN_PROGRESS"}},
		{{Typename: "StatusContext", Context: "ci/lint", State: "PENDING"}},
		{{Typename: "StatusContext", Context: "ci/lint", State: "ERROR"}},
	} {
		runner.pr = basePR()
		runner.pr.StatusCheckRollup = checks
		errBuf.Reset()
		if rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo}); rc != 1 || runner.hasMutatingGHCall() {
			t.Fatalf("expected exit 1 for CI %+v, got rc=%d", checks, rc)
		}
	}

	// 4. review-gate FAIL (no review) -> exit 1.
	runner.pr = basePR()
	if rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo}); rc != 1 || runner.hasMutatingGHCall() {
		t.Fatalf("expected exit 1 on NO-REVIEW, got rc=%d", rc)
	}

	// 5. UNTRACKED-NITS fails without --auto-track-nits, passes with --auto-track-nits, runs unblock, and deletes branch when not checked out.
	nitReview := "## Independent AI PR Review\n\n**Checked Head:** `" + headSHA + "`\n**Verdict:** `APPROVE`\n\n### Findings\n- [NIT] rename helper\n"
	runner.pr = basePR()
	runner.reviews = []map[string]any{approveReview(nitReview)}
	runner.blocked = []board.Issue{{
		Number: 88,
		Title:  "Wave 4",
		Body:   "### Task Dependencies\n- #87\n",
		Labels: []board.Label{{Name: "status:blocked"}},
	}}
	runner.issues = map[int]board.Issue{
		87: {Number: 87, State: "CLOSED"},
	}

	if rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo}); rc != 1 {
		t.Fatalf("expected exit 1 for UNTRACKED-NITS without flag, got rc=%d", rc)
	}

	// Dry-run with --auto-track-nits exits 0 without mutating GitHub.
	out.Reset()
	errBuf.Reset()
	runner.ghCalls = nil
	if rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo, "--auto-track-nits", "--dry-run", "--format", "json"}); rc != 0 || runner.hasMutatingGHCall() {
		t.Fatalf("dry-run auto-track-nits rc=%d err=%s calls=%v", rc, errBuf.String(), runner.ghCalls)
	}

	// Check out main so feat/85-prepr-gate is eligible for safe local branch deletion.
	runGitCLI(t, repo, "checkout", "-q", "main")
	out.Reset()
	errBuf.Reset()
	runner.ghCalls = nil
	rc := app.Run([]string{"pr", "merge", "42", "--repo-dir", repo, "--auto-track-nits", "--format", "json"})
	if rc != 0 {
		t.Fatalf("pr merge happy path rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
	var mergeRes PRMergeResult
	if err := json.Unmarshal(out.Bytes(), &mergeRes); err != nil {
		t.Fatalf("parse merge JSON: %v\n%s", err, out.String())
	}
	if !mergeRes.OK || !mergeRes.Merged || !mergeRes.LocalBranchDeleted || len(mergeRes.UnblockedIssues) != 1 || mergeRes.UnblockedIssues[0] != 88 || mergeRes.TrackedNITIssue != 999 {
		t.Fatalf("unexpected merge result: %+v", mergeRes)
	}
	if !runner.hasGHPrefix("pr merge --repo acme/demo --squash --delete-branch -- 42") {
		t.Fatalf("missing expected gh pr merge call: %v", runner.ghCalls)
	}
	if !runner.allDirectGHCallsHaveTerminator() {
		t.Fatalf("all direct gh calls must use '--': %v", runner.ghCalls)
	}

	// 6. --no-delete-branch keeps remote & local branch and skips git branch -D; REBASE-EQUIVALENT passes via .slophound.json.
	runGitCLI(t, repo, "checkout", "-q", "-b", "feat/89-rebase")
	writeRepoText(t, filepath.Join(repo, ".slophound.json"), `{"version":1,"packs":["go"],"review":{"allow_rebase_carryover":true,"max_rounds":3}}`)
	writeRepoText(t, filepath.Join(repo, "pkg", "extra.go"), "package pkg\n\nfunc Extra() int { return 7 }\n")
	runGitCLI(t, repo, "add", "-A")
	runGitCLI(t, repo, "commit", "-q", "-m", "feat: extra")
	oldHead := strings.TrimSpace(runGitOutputCLI(t, repo, "rev-parse", "HEAD"))
	// Rebase onto main (no-op / amend commit message so SHA changes while patch-id matches).
	runGitCLI(t, repo, "commit", "--amend", "-q", "-m", "feat: extra rebased")
	newHead := strings.TrimSpace(runGitOutputCLI(t, repo, "rev-parse", "HEAD"))

	runner.pr = basePR()
	runner.pr.HeadRefName = "feat/89-rebase"
	runner.pr.HeadRefOid = newHead
	runner.blocked = nil
	runner.reviews = []map[string]any{{
		"author":      map[string]any{"login": "reviewer"},
		"body":        "## Independent AI PR Review\n\n**Checked Head:** `" + oldHead + "`\n**Verdict:** `APPROVE`\n\n### Findings\nNone.\n",
		"state":       "APPROVED",
		"submittedAt": "2026-12-16T10:00:00Z",
		"commit":      map[string]any{"oid": oldHead},
	}}
	out.Reset()
	errBuf.Reset()
	runner.ghCalls = nil
	runner.gitWrites = nil
	rc = app.Run([]string{"pr", "merge", "42", "--repo-dir", repo, "--no-delete-branch", "--format", "json"})
	if rc != 0 {
		t.Fatalf("rebase-equivalent --no-delete-branch merge rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
	var rebRes PRMergeResult
	if err := json.Unmarshal(out.Bytes(), &rebRes); err != nil {
		t.Fatalf("parse rebase merge JSON: %v", err)
	}
	if !rebRes.OK || rebRes.ReviewGate == nil || rebRes.ReviewGate.Status != "REBASE-EQUIVALENT" || rebRes.DeleteBranch || len(runner.gitWrites) != 0 {
		t.Fatalf("unexpected rebase/no-delete-branch result: %+v gitWrites=%v", rebRes, runner.gitWrites)
	}
	if !runner.hasGHPrefix("pr merge --repo acme/demo --squash -- 42") {
		t.Fatalf("expected gh pr merge without --delete-branch: %v", runner.ghCalls)
	}
}

func runGitOutputCLI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, errOut, err := (board.ExecRunner{}).Run(dir, nil, "git", append([]string{"-C", dir}, args...)...)
	if err != nil {
		t.Fatalf("git %v failed: %v (%s)", args, err, string(errOut))
	}
	return string(out)
}
