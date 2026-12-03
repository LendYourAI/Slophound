package prmeta

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
)

type mockSubmitRunner struct {
	pr          submitPRView
	currentUser string
	issues      map[int]board.Issue
	calls       [][]string
	reviewBody  string
	submitted   bool
}

func (m *mockSubmitRunner) Run(_ string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" && len(args) >= 3 && args[0] == "remote" {
		return []byte("https://github.com/acme/demo.git\n"), nil, nil
	}
	if name != "gh" {
		return nil, nil, nil
	}
	m.calls = append(m.calls, append([]string(nil), args...))
	if len(args) >= 2 && args[0] == "api" && args[1] == "user" {
		return []byte(m.currentUser + "\n"), nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
		out, _ := json.Marshal(m.pr)
		return out, nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "review" {
		m.reviewBody = string(stdin)
		m.submitted = true
		m.pr.Reviews = append(m.pr.Reviews, gateReview{
			Author:      board.User{Login: m.currentUser},
			Body:        m.reviewBody,
			SubmittedAt: "2026-12-03T12:00:00Z",
		})
		return nil, nil, nil
	}
	if len(args) >= 2 && args[0] == "issue" && args[1] == "view" && len(args) >= 3 {
		for n, iss := range m.issues {
			if args[2] == string(rune('0'+n)) || args[2] == intToStr(n) {
				out, _ := json.Marshal(iss)
				return out, nil, nil
			}
		}
		return []byte(`{"state":"OPEN","labels":[]}`), nil, nil
	}
	return nil, nil, nil
}

func intToStr(n int) string {
	return json.Number(strings.TrimSpace(string(mustJSON(n)))).String()
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func (m *mockSubmitRunner) hasCallPrefix(prefix string) bool {
	for _, c := range m.calls {
		if strings.HasPrefix(strings.Join(c, " "), prefix) {
			return true
		}
	}
	return false
}

func TestRunReviewCLIDispatch(t *testing.T) {
	var out, errBuf bytes.Buffer
	deps := board.Deps{Stdout: &out, Stderr: &errBuf}

	if rc := RunReviewCLI([]string{"--help"}, deps); rc != 0 || !strings.Contains(out.String(), "submit") {
		t.Fatalf("review --help rc=%d out=%s", rc, out.String())
	}
	out.Reset()
	if rc := RunReviewCLI([]string{"pack", "--help"}, deps); rc != 0 || !strings.Contains(out.String(), "review-pack") {
		t.Fatalf("review pack --help rc=%d out=%s", rc, out.String())
	}
	out.Reset()
	if rc := RunReviewCLI([]string{"gate", "--help"}, deps); rc != 0 || !strings.Contains(out.String(), "review-gate") {
		t.Fatalf("review gate --help rc=%d out=%s", rc, out.String())
	}
	out.Reset()
	if rc := RunReviewCLI([]string{"submit", "--help"}, deps); rc != 0 || !strings.Contains(out.String(), "review submit") {
		t.Fatalf("review submit --help rc=%d out=%s", rc, out.String())
	}
	if rc := RunReviewCLI([]string{"bogus"}, deps); rc != 2 {
		t.Fatalf("unknown subcommand rc=%d, want 2", rc)
	}
}

func TestRunReviewSubmitApproveSyncsLabelsAndPassesGate(t *testing.T) {
	head := "1111111111111111111111111111111111111111"
	body := reviewBody(1, "APPROVE", head, "None — clean.")

	runner := &mockSubmitRunner{
		currentUser: "reviewer-bot",
		pr: submitPRView{
			Number:     27,
			Body:       "## Summary\n\nCloses #42\nFixes #43\n",
			Author:     board.User{Login: "author-bot"},
			HeadRefOid: head,
			Labels:     []board.Label{{Name: "status:needs-review"}, {Name: "status:changes-requested"}},
		},
		issues: map[int]board.Issue{
			42: {Number: 42, State: "OPEN", Labels: []board.Label{{Name: "status:needs-review"}}},
			43: {Number: 43, State: "OPEN", Labels: []board.Label{{Name: "status:in-progress"}}},
		},
	}

	var out, errBuf bytes.Buffer
	rc := RunReviewSubmit([]string{"https://github.com/other/repo/pull/27", "--body-file", "-"}, board.Deps{
		Runner:  runner,
		Stdin:   strings.NewReader(body),
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("RunReviewSubmit approve rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	if !runner.hasCallPrefix("pr review 27 --repo other/repo --approve --body-file -") {
		t.Fatalf("expected --approve call with inferred other/repo, calls=%+v", runner.calls)
	}
	if !runner.hasCallPrefix("pr edit 27 --repo other/repo --remove-label status:needs-review --remove-label status:changes-requested --add-label status:approved") {
		t.Fatalf("expected PR label sync to status:approved, calls=%+v", runner.calls)
	}
	if !runner.hasCallPrefix("issue edit 42 --repo other/repo --remove-label status:needs-review --add-label status:approved") {
		t.Fatalf("expected linked issue #42 label sync to status:approved, calls=%+v", runner.calls)
	}
	if !runner.hasCallPrefix("issue edit 43 --repo other/repo --remove-label status:in-progress --add-label status:approved") {
		t.Fatalf("expected linked issue #43 label sync to status:approved, calls=%+v", runner.calls)
	}
	if runner.hasCallPrefix("issue edit 42 --repo other/repo --add-label status:done") || strings.Contains(out.String(), "status:done") {
		t.Fatalf("must NOT mark linked issue status:done before merge")
	}
	if !strings.Contains(out.String(), "slophound review-gate: PASS") {
		t.Fatalf("expected review-gate PASS output, got:\n%s", out.String())
	}
}

func TestRunReviewSubmitSameUserOverrideAndRequestChanges(t *testing.T) {
	head := "2222222222222222222222222222222222222222"
	dir := t.TempDir()
	bodyPath := filepath.Join(dir, "review.md")
	approveBody := reviewBody(1, "APPROVE", head, "None — verified.")
	if err := os.WriteFile(bodyPath, []byte(approveBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// Same user blocked without --allow-same-user.
	runner := &mockSubmitRunner{
		currentUser: "shared-owner",
		pr: submitPRView{
			Number:     28,
			Author:     board.User{Login: "shared-owner"},
			HeadRefOid: head,
			Labels:     []board.Label{{Name: "status:needs-review"}},
		},
	}
	var out, errBuf bytes.Buffer
	if rc := RunReviewSubmit([]string{"acme/demo#28", "--body-file", bodyPath}, board.Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: dir,
	}); rc != 1 || !strings.Contains(errBuf.String(), "--allow-same-user") {
		t.Fatalf("expected self-review block rc=1, got rc=%d err=%s", rc, errBuf.String())
	}
	if runner.submitted {
		t.Fatalf("must not submit review when self-review is blocked")
	}

	// Same user with --allow-same-user uses --comment and appends Owner-Override Note.
	out.Reset()
	errBuf.Reset()
	if rc := RunReviewSubmit([]string{"acme/demo#28", "--body-file", bodyPath, "--allow-same-user"}, board.Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: dir,
	}); rc != 0 {
		t.Fatalf("allow-same-user rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	if !runner.hasCallPrefix("pr review 28 --repo acme/demo --comment --body-file -") {
		t.Fatalf("expected --comment mode on shared login, calls=%+v", runner.calls)
	}
	if !strings.Contains(runner.reviewBody, "Owner-Override Note:") {
		t.Fatalf("expected Owner-Override Note in comment-submitted review body, got:\n%s", runner.reviewBody)
	}

	// REQUEST_CHANGES syncs labels to status:changes-requested and exits 1 (gate FAIL REQUEST-CHANGES).
	reqBody := reviewBody(1, "REQUEST_CHANGES", head, "- **[DEFECT]** (`BUG`) `a.go:10` — nil deref.")
	reqRunner := &mockSubmitRunner{
		currentUser: "reviewer",
		pr: submitPRView{
			Number:     29,
			Body:       "Closes #55",
			Author:     board.User{Login: "author"},
			HeadRefOid: head,
			Labels:     []board.Label{{Name: "status:needs-review"}},
		},
		issues: map[int]board.Issue{
			55: {Number: 55, State: "OPEN", Labels: []board.Label{{Name: "status:needs-review"}}},
		},
	}
	out.Reset()
	errBuf.Reset()
	rc := RunReviewSubmit([]string{"29", "--repo", "acme/demo", "--body-file", "-"}, board.Deps{
		Runner:  reqRunner,
		Stdin:   strings.NewReader(reqBody),
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: dir,
	})
	if rc != 1 {
		t.Fatalf("REQUEST_CHANGES review-gate should exit 1, got %d (out=%s err=%s)", rc, out.String(), errBuf.String())
	}
	if !reqRunner.hasCallPrefix("pr review 29 --repo acme/demo --request-changes --body-file -") {
		t.Fatalf("expected --request-changes call, calls=%+v", reqRunner.calls)
	}
	if !reqRunner.hasCallPrefix("pr edit 29 --repo acme/demo --remove-label status:needs-review --add-label status:changes-requested") {
		t.Fatalf("expected PR label sync to status:changes-requested, calls=%+v", reqRunner.calls)
	}
	if !reqRunner.hasCallPrefix("issue edit 55 --repo acme/demo --remove-label status:needs-review --add-label status:changes-requested") {
		t.Fatalf("expected issue #55 label sync to status:changes-requested, calls=%+v", reqRunner.calls)
	}
	if !strings.Contains(out.String(), "FAIL (REQUEST-CHANGES)") {
		t.Fatalf("expected FAIL (REQUEST-CHANGES) gate output, got:\n%s", out.String())
	}
}

func TestRunReviewSubmitValidationsDryRunAndRefConflicts(t *testing.T) {
	head := "3333333333333333333333333333333333333333"
	stale := "4444444444444444444444444444444444444444"
	runner := &mockSubmitRunner{
		currentUser: "reviewer",
		pr: submitPRView{
			Number:     30,
			Body:       "Closes #60",
			Author:     board.User{Login: "author"},
			HeadRefOid: head,
		},
	}

	// Reject APPROVE with [DEFECT] before calling gh pr review.
	badApprove := reviewBody(1, "APPROVE", head, "- **[DEFECT]** (`BUG`) `x.go:1` — oops.")
	var out, errBuf bytes.Buffer
	if rc := RunReviewSubmit([]string{"30", "--repo", "acme/demo", "--body-file", "-"}, board.Deps{
		Runner: runner, Stdin: strings.NewReader(badApprove), Stdout: &out, Stderr: &errBuf,
	}); rc != 1 || runner.submitted {
		t.Fatalf("expected APPROVE with [DEFECT] rejected rc=1 without submission, got rc=%d", rc)
	}

	// Reject stale Checked Head before calling gh pr review.
	out.Reset()
	errBuf.Reset()
	staleApprove := reviewBody(1, "APPROVE", stale, "None.")
	if rc := RunReviewSubmit([]string{"30", "--repo", "acme/demo", "--body-file", "-"}, board.Deps{
		Runner: runner, Stdin: strings.NewReader(staleApprove), Stdout: &out, Stderr: &errBuf,
	}); rc != 1 || !strings.Contains(errBuf.String(), "Checked Head") || runner.submitted {
		t.Fatalf("expected stale Checked Head rejection rc=1, got rc=%d err=%s", rc, errBuf.String())
	}

	// Reject missing required tokens.
	out.Reset()
	errBuf.Reset()
	if rc := RunReviewSubmit([]string{"30", "--repo", "acme/demo", "--body-file", "-"}, board.Deps{
		Runner: runner, Stdin: strings.NewReader("looks good"), Stdout: &out, Stderr: &errBuf,
	}); rc != 1 {
		t.Fatalf("expected invalid body rc=1, got %d", rc)
	}

	// Repo conflict returns exit 2.
	out.Reset()
	errBuf.Reset()
	if rc := RunReviewSubmit([]string{"https://github.com/other/repo/pull/30", "--repo", "acme/demo", "--body-file", "-"}, board.Deps{
		Runner: runner, Stdin: strings.NewReader(reviewBody(1, "APPROVE", head, "None.")), Stdout: &out, Stderr: &errBuf,
	}); rc != 2 {
		t.Fatalf("expected repo conflict rc=2, got %d", rc)
	}

	// Dry run performs zero mutating gh calls and passes gate simulation.
	runner.calls = nil
	out.Reset()
	errBuf.Reset()
	cleanApprove := reviewBody(1, "APPROVE", head, "None.")
	if rc := RunReviewSubmit([]string{"30", "--repo", "acme/demo", "--body-file", "-", "--dry-run"}, board.Deps{
		Runner: runner, Stdin: strings.NewReader(cleanApprove), Stdout: &out, Stderr: &errBuf,
	}); rc != 0 {
		t.Fatalf("dry-run rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	if runner.submitted || runner.hasCallPrefix("pr review") || runner.hasCallPrefix("pr edit") || runner.hasCallPrefix("issue edit") {
		t.Fatalf("dry-run must not mutate GitHub, calls=%+v", runner.calls)
	}
	if !strings.Contains(out.String(), "[dry-run] would run:") || !strings.Contains(out.String(), "slophound review-gate: PASS") {
		t.Fatalf("unexpected dry-run output:\n%s", out.String())
	}
}

func TestReviewPackAndGateFlexibleRefs(t *testing.T) {
	head := "5555555555555555555555555555555555555555"
	runner := &mockSubmitRunner{
		currentUser: "reviewer",
		pr: submitPRView{
			Number:     31,
			Author:     board.User{Login: "author"},
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T10:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "None."),
			}},
		},
	}

	var out, errBuf bytes.Buffer
	if rc := RunReviewGate([]string{"https://github.com/other/repo/pull/31"}, board.Deps{
		Runner: runner, Stdout: &out, Stderr: &errBuf, WorkDir: t.TempDir(),
	}); rc != 0 {
		t.Fatalf("RunReviewGate URL ref rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	if !runner.hasCallPrefix("pr view 31 --repo other/repo") {
		t.Fatalf("expected inferred other/repo in RunReviewGate, calls=%+v", runner.calls)
	}

	out.Reset()
	errBuf.Reset()
	if rc := RunReviewPack([]string{"other/repo#31", "--repo", "acme/demo"}, board.Deps{
		Runner: runner, Stdout: &out, Stderr: &errBuf, WorkDir: t.TempDir(),
	}); rc != 2 {
		t.Fatalf("RunReviewPack repo conflict rc=%d, want 2", rc)
	}
}

func TestRunReviewSubmitDryRunAfterPriorRequestChanges(t *testing.T) {
	oldHead := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newHead := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	runner := &mockSubmitRunner{
		currentUser: "reviewer-bot",
		pr: submitPRView{
			Number:     32,
			Author:     board.User{Login: "author-bot"},
			HeadRefOid: newHead,
			Labels:     []board.Label{{Name: "status:needs-review"}},
			Reviews: []gateReview{{
				Author:      board.User{Login: "reviewer-bot"},
				SubmittedAt: "2026-12-03T17:00:00Z",
				Body:        reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — fix me"),
			}},
		},
	}

	round2Approve := reviewBody(2, "APPROVE", newHead, "None — verified.")
	var out, errBuf bytes.Buffer
	rc := RunReviewSubmit([]string{"32", "--repo", "acme/demo", "--body-file", "-", "--dry-run"}, board.Deps{
		Runner:  runner,
		Stdin:   strings.NewReader(round2Approve),
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("Round 2 APPROVE --dry-run after Round 1 REQUEST_CHANGES failed rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	if !strings.Contains(out.String(), "slophound review-gate: PASS") || !strings.Contains(out.String(), "rounds=2/3") {
		t.Fatalf("expected PASS with rounds=2/3, got:\n%s", out.String())
	}
}
