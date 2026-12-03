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

	t.Run("stale_head_rejected", func(t *testing.T) {
		rep := EvaluateReviewGate(gatePR{
			Number:     11,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "None — clean."),
			}},
		}, 3)
		if rep.OK || rep.Status != "STALE-REVIEW" {
			t.Fatalf("got %+v, want STALE-REVIEW", rep)
		}
	})

	t.Run("approved_with_defect_rejected", func(t *testing.T) {
		rep := EvaluateReviewGate(gatePR{
			Number:     12,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[DEFECT]** (`BUG`) `a.go:10` — broken."),
			}},
		}, 3)
		if rep.OK || rep.Status != "UNRESOLVED-DEFECTS" || rep.Defects != 1 {
			t.Fatalf("got %+v, want UNRESOLVED-DEFECTS", rep)
		}
	})

	t.Run("untracked_nit_rejected_and_tracked_nit_passes", func(t *testing.T) {
		untracked := EvaluateReviewGate(gatePR{
			Number:     13,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[NIT]** (`STYLE`) `a.go:12` — rename var."),
			}},
		}, 3)
		if untracked.OK || untracked.Status != "UNTRACKED-NITS" {
			t.Fatalf("got %+v, want UNTRACKED-NITS", untracked)
		}

		tracked := EvaluateReviewGate(gatePR{
			Number:     13,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-02T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[NIT]** (`STYLE`) `a.go:12` — rename var."),
			}},
			Comments: []gateComment{{
				CreatedAt: "2026-12-02T01:05:00Z",
				Body:      "Logged nit follow-up: Tracked-In: #99",
			}},
		}, 3)
		if !tracked.OK || tracked.Status != "PASS" || len(tracked.TrackedIssues) != 1 || tracked.TrackedIssues[0] != "#99" {
			t.Fatalf("got %+v, want PASS with Tracked-In #99", tracked)
		}
	})

	t.Run("round3_converges_and_circuit_breaker_trips", func(t *testing.T) {
		converged := EvaluateReviewGate(gatePR{
			Number:     14,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "APPROVE", head, "None — clean.")},
			},
		}, 3)
		if !converged.OK || converged.Rounds != 3 || converged.RequestChangesRounds != 2 {
			t.Fatalf("got %+v, want PASS in 3 rounds", converged)
		}

		tripped := EvaluateReviewGate(gatePR{
			Number:     15,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "REQUEST_CHANGES", head, "- **[DEFECT]** (`BUG`) `a.go:3` — z")},
			},
		}, 3)
		if tripped.OK || tripped.Status != "CIRCUIT-BREAKER" {
			t.Fatalf("got %+v, want CIRCUIT-BREAKER", tripped)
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

func TestRunReviewGateCLIFlagsAndJSON(t *testing.T) {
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
	rc := RunReviewGate([]string{"27", "--repo", "acme/demo", "--format", "json"}, board.Deps{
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
	if !rep.OK || rep.Status != "PASS" || rep.Repo != "acme/demo" {
		t.Fatalf("unexpected GateReport: %+v", rep)
	}

	out.Reset()
	errBuf.Reset()
	rc = RunReviewGate([]string{"bad", "--repo", "acme/demo"}, board.Deps{Runner: runner, Stdout: &out, Stderr: &errBuf})
	if rc != 2 {
		t.Fatalf("expected exit 2 for bad pr-number, got %d", rc)
	}

	out.Reset()
	errBuf.Reset()
	failRunner := &mockGateRunner{err: exec.ErrNotFound}
	rc = RunReviewGate([]string{"27", "--repo", "acme/demo"}, board.Deps{Runner: failRunner, Stdout: &out, Stderr: &errBuf})
	if rc != 1 || !strings.Contains(errBuf.String(), "gh pr view") {
		t.Fatalf("expected exit 1 on gh error, got %d (%s)", rc, errBuf.String())
	}
}
