package prmeta

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
)

type mockGateRunner struct {
	prJSON []byte
	err    error
}

func (m *mockGateRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" && len(args) >= 3 && args[0] == "remote" {
		return []byte("https://github.com/acme/demo.git\n"), nil, nil
	}
	if name == "gh" && len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
		if m.err != nil {
			return nil, []byte("not found"), m.err
		}
		return m.prJSON, nil, nil
	}
	return nil, nil, nil
}

func reviewBody(round int, verdict, head, findings string) string {
	return "## Independent AI PR Review (Round " + string(rune('0'+round)) + ")\n\n" +
		"**Verdict:** `" + verdict + "`\n" +
		"**Checked Head:** `" + head + "`\n\n" +
		"### Findings\n" + findings + "\n\n" +
		"### Verification Audit\n- [x] Verified\n"
}

func TestEvaluateReviewGateScenarios(t *testing.T) {
	head := "1111111111111111111111111111111111111111"
	oldHead := "0000000000000000000000000000000000000000"

	t.Run("no_review", func(t *testing.T) {
		rep := EvaluateReviewGate(gatePR{Number: 10, HeadRefOid: head}, 3)
		if rep.OK || rep.Status != "NO-REVIEW" {
			t.Fatalf("got %+v, want NO-REVIEW", rep)
		}
	})

	t.Run("stale_head_and_regression_override_rejected", func(t *testing.T) {
		staleApprove := EvaluateReviewGate(gatePR{
			Number:     11,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "None — clean."),
			}},
		}, 3)
		if staleApprove.OK || staleApprove.Status != "STALE-REVIEW" {
			t.Fatalf("got %+v, want STALE-REVIEW", staleApprove)
		}

		// Older Round 1 APPROVE on head must NOT mask a newer Round 2 REQUEST_CHANGES.
		newerReject := EvaluateReviewGate(gatePR{
			Number:     11,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "APPROVE", head, "None — clean.")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:5` — later reject.")},
			},
		}, 3)
		if newerReject.OK || newerReject.Status != "STALE-REVIEW" {
			t.Fatalf("older APPROVE must not mask newer REQUEST_CHANGES; got %+v", newerReject)
		}
	})

	t.Run("numbered_and_backticked_defects_rejected", func(t *testing.T) {
		rep := EvaluateReviewGate(gatePR{
			Number:     12,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "1. **[DEFECT]** (`BUG`) `a.go:10` — broken."),
			}},
		}, 3)
		if rep.OK || rep.Status != "UNRESOLVED-DEFECTS" || rep.Defects != 1 {
			t.Fatalf("got %+v, want UNRESOLVED-DEFECTS", rep)
		}
	})

	t.Run("pr_body_spoofed_and_shared_comment_nit_tracking", func(t *testing.T) {
		spoofedInBody := EvaluateReviewGate(gatePR{
			Number:     13,
			HeadRefOid: head,
			Body:       "Tracked-In: #99 Deferred-Issue: #0",
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "1. `[NIT]` (`STYLE`) `a.go:12` — rename var.\n2. **[NIT]** (`STYLE`) `a.go:18` — reorder helper."),
			}},
		}, 3)
		if spoofedInBody.OK || spoofedInBody.Status != "UNTRACKED-NITS" || spoofedInBody.NITs != 2 {
			t.Fatalf("got %+v, want UNTRACKED-NITS (PR body must not satisfy tracking)", spoofedInBody)
		}

		// One inline-tracked [NIT] plus one untracked [NIT] (without a standalone comment) must fail UNTRACKED-NITS.
		mixedInline := EvaluateReviewGate(gatePR{
			Number:     13,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "1. `[NIT]` (`STYLE`) `a.go:12` — rename var (`Tracked-In: #88`).\n2. **[NIT]** (`STYLE`) `a.go:18` — reorder helper."),
			}},
		}, 3)
		if mixedInline.OK || mixedInline.Status != "UNTRACKED-NITS" || mixedInline.NITs != 2 {
			t.Fatalf("got %+v, want UNTRACKED-NITS when second [NIT] lacks tracking", mixedInline)
		}

		// Two NITs tracked via one shared comment issue link pass cleanly.
		sharedTracked := EvaluateReviewGate(gatePR{
			Number:     13,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "1. `[NIT]` (`STYLE`) `a.go:12` — rename var.\n2. **[NIT]** (`STYLE`) `a.go:18` — reorder helper."),
			}},
			Comments: []gateComment{{
				CreatedAt: "2026-12-02T01:05:00Z",
				Body:      "Tracked-In: #99 (plus ignore #0)",
			}},
		}, 3)
		if !sharedTracked.OK || sharedTracked.Status != "PASS" || len(sharedTracked.TrackedIssues) != 1 || sharedTracked.TrackedIssues[0] != "#99" {
			t.Fatalf("got %+v, want PASS with Tracked-In #99", sharedTracked)
		}
	})

	t.Run("rfc3339_sort_round3_converges_and_round4_trips_breaker", func(t *testing.T) {
		// Fractional Z timestamp and offset timestamp must sort chronologically before whole-second Z.
		converged := EvaluateReviewGate(gatePR{
			Number:     14,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(3, "APPROVE", head, "None — clean.")},
				{SubmittedAt: "2026-12-02T01:00:00.500Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T01:45:00+00:30", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
			},
		}, 3)
		if !converged.OK || converged.Rounds != 3 || converged.RequestChangesRounds != 2 {
			t.Fatalf("got %+v, want PASS with chronological Round 3 latest", converged)
		}

		// Exceeding maxRounds even with APPROVE in Round 4 must trip CIRCUIT-BREAKER.
		round4Approve := EvaluateReviewGate(gatePR{
			Number:     14,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:3` — z")},
				{SubmittedAt: "2026-12-02T04:00:00Z", Body: reviewBody(4, "APPROVE", head, "None — late.")},
			},
		}, 3)
		if round4Approve.OK || round4Approve.Status != "CIRCUIT-BREAKER" {
			t.Fatalf("got %+v, want CIRCUIT-BREAKER when Rounds > maxRounds", round4Approve)
		}

		blockedLabel := EvaluateReviewGate(gatePR{
			Number:     16,
			HeadRefOid: head,
			Labels:     []board.Label{{Name: "status:blocked-human"}},
		}, 3)
		if blockedLabel.OK || blockedLabel.Status != "CIRCUIT-BREAKER" {
			t.Fatalf("got %+v, want CIRCUIT-BREAKER for status:blocked-human", blockedLabel)
		}
	})
}

func TestRunReviewGateCLIFlagsAndTextJSON(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	payload, _ := json.Marshal(gatePR{
		Number:     27,
		HeadRefOid: head,
		Comments: []gateComment{{
			CreatedAt: "2026-12-02T04:00:00Z",
			Body:      reviewBody(1, "APPROVE", head, "None — verified."),
		}},
	})

	runner := &mockGateRunner{prJSON: payload}
	var out, errBuf bytes.Buffer
	rc := RunReviewGate([]string{"27", "--repo", "acme/demo", "--max-rounds", "2", "--format", "json"}, board.Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("RunReviewGate json rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	var rep GateReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal GateReport: %v", err)
	}
	if !rep.OK || rep.Status != "PASS" || rep.Repo != "acme/demo" || rep.MaxRounds != 2 {
		t.Fatalf("unexpected GateReport: %+v", rep)
	}

	// Text failure output on stale head.
	stalePayload, _ := json.Marshal(gatePR{Number: 27, HeadRefOid: head})
	out.Reset()
	errBuf.Reset()
	rc = RunReviewGate([]string{"27", "--repo", "acme/demo", "--format", "text"}, board.Deps{
		Runner:  &mockGateRunner{prJSON: stalePayload},
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 1 || !strings.Contains(out.String(), "FAIL (NO-REVIEW)") {
		t.Fatalf("expected FAIL (NO-REVIEW) text output, got rc=%d out=%q", rc, out.String())
	}

	// Invalid arguments & --max-rounds errors exit 2.
	for _, badArgs := range [][]string{
		{"bad", "--repo", "acme/demo"},
		{"27", "--max-rounds", "0"},
		{"27", "--max-rounds=-1"},
		{"27", "--max-rounds", "abc"},
		{"27", "--format", "xml"},
	} {
		out.Reset()
		errBuf.Reset()
		if rc := RunReviewGate(badArgs, board.Deps{Runner: runner, Stdout: &out, Stderr: &errBuf}); rc != 2 {
			t.Fatalf("args=%v rc=%d, want 2 (err=%s)", badArgs, rc, errBuf.String())
		}
	}

	// Help exits 0.
	out.Reset()
	errBuf.Reset()
	if rc := RunReviewGate([]string{"--help"}, board.Deps{Stdout: &out, Stderr: &errBuf}); rc != 0 || !strings.Contains(out.String(), "review-gate") {
		t.Fatalf("--help rc=%d out=%s", rc, out.String())
	}

	out.Reset()
	errBuf.Reset()
	failRunner := &mockGateRunner{err: exec.ErrNotFound}
	rc = RunReviewGate([]string{"27", "--repo", "acme/demo"}, board.Deps{Runner: failRunner, Stdout: &out, Stderr: &errBuf})
	if rc != 1 || !strings.Contains(errBuf.String(), "gh pr view") {
		t.Fatalf("expected exit 1 on gh error, got %d (%s)", rc, errBuf.String())
	}
}
