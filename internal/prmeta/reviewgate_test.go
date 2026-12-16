package prmeta

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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

		// 2 REQUEST_CHANGES + 1 APPROVE + 1 post-APPROVE rebase APPROVE (4 rounds) must NOT falsely trip CIRCUIT-BREAKER.
		postApproveRebase := EvaluateReviewGate(gatePR{
			Number:     14,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "APPROVE", oldHead, "None — clean.")},
				{SubmittedAt: "2026-12-02T04:00:00Z", Body: reviewBody(4, "APPROVE", head, "None — rebased.")},
			},
		}, 3)
		if !postApproveRebase.OK || postApproveRebase.Status != "PASS" || postApproveRebase.Rounds != 4 || postApproveRebase.RequestChangesRounds != 2 {
			t.Fatalf("got %+v, want PASS for 4 total rounds with 2 REQUEST_CHANGES", postApproveRebase)
		}

		// 3 REQUEST_CHANGES ending in REQUEST_CHANGES must trip CIRCUIT-BREAKER.
		round3RejectBreaker := EvaluateReviewGate(gatePR{
			Number:     14,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "REQUEST_CHANGES", head, "- **[DEFECT]** (`BUG`) `a.go:3` — z")},
			},
		}, 3)
		if round3RejectBreaker.OK || round3RejectBreaker.Status != "CIRCUIT-BREAKER" {
			t.Fatalf("got %+v, want CIRCUIT-BREAKER when RequestChangesRounds >= maxRounds and latest is REQUEST_CHANGES", round3RejectBreaker)
		}

		// Exceeding maxRounds REQUEST_CHANGES even with later APPROVE must trip CIRCUIT-BREAKER.
		tooManyRequestChanges := EvaluateReviewGate(gatePR{
			Number:     14,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:1` — x")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:2` — y")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:3` — z")},
				{SubmittedAt: "2026-12-02T04:00:00Z", Body: reviewBody(4, "REQUEST_CHANGES", oldHead, "- **[DEFECT]** (`BUG`) `a.go:4` — w")},
				{SubmittedAt: "2026-12-02T05:00:00Z", Body: reviewBody(5, "APPROVE", head, "None — late.")},
			},
		}, 3)
		if tooManyRequestChanges.OK || tooManyRequestChanges.Status != "CIRCUIT-BREAKER" {
			t.Fatalf("got %+v, want CIRCUIT-BREAKER when RequestChangesRounds > maxRounds", tooManyRequestChanges)
		}

		// Exceeding maxRounds+3 total rounds must trip CIRCUIT-BREAKER even with APPROVE.
		tooManyTotalRounds := EvaluateReviewGate(gatePR{
			Number:     15,
			HeadRefOid: head,
			Reviews: []gateReview{
				{SubmittedAt: "2026-12-02T01:00:00Z", Body: reviewBody(1, "APPROVE", oldHead, "None")},
				{SubmittedAt: "2026-12-02T02:00:00Z", Body: reviewBody(2, "APPROVE", oldHead, "None")},
				{SubmittedAt: "2026-12-02T03:00:00Z", Body: reviewBody(3, "APPROVE", oldHead, "None")},
				{SubmittedAt: "2026-12-02T04:00:00Z", Body: reviewBody(4, "APPROVE", oldHead, "None")},
				{SubmittedAt: "2026-12-02T05:00:00Z", Body: reviewBody(5, "APPROVE", oldHead, "None")},
				{SubmittedAt: "2026-12-02T06:00:00Z", Body: reviewBody(6, "APPROVE", oldHead, "None")},
				{SubmittedAt: "2026-12-02T07:00:00Z", Body: reviewBody(7, "APPROVE", head, "None")},
			},
		}, 3)
		if tooManyTotalRounds.OK || tooManyTotalRounds.Status != "CIRCUIT-BREAKER" {
			t.Fatalf("got %+v, want CIRCUIT-BREAKER when Rounds > maxRounds+3", tooManyTotalRounds)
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

func TestEvaluateReviewGateRebaseCarryoverRules(t *testing.T) {
	oldHead := "0000000000000000000000000000000000000000"
	newHead := "1111111111111111111111111111111111111111"

	equivalentChecker := func(baseRef, checked, current string) RebaseCheckResult {
		return RebaseCheckResult{
			Status: "REBASE-EQUIVALENT",
			Reason: "clean rebase verified",
		}
	}

	t.Run("rebase_equivalent_passes_when_clean", func(t *testing.T) {
		rep := EvaluateReviewGateWithOptions(gatePR{
			Number:      40,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "None — clean."),
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: true,
			CheckRebase:          equivalentChecker,
		})
		if !rep.OK || rep.Status != "REBASE-EQUIVALENT" || !rep.RebaseCarryover {
			t.Fatalf("got %+v, want OK=true Status=REBASE-EQUIVALENT RebaseCarryover=true", rep)
		}
	})

	t.Run("rebase_equivalent_still_blocks_defects_and_untracked_nits", func(t *testing.T) {
		withDefect := EvaluateReviewGateWithOptions(gatePR{
			Number:      41,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "- **[DEFECT]** (`BUG`) `a.go:10` — still broken"),
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: true,
			CheckRebase:          equivalentChecker,
		})
		if withDefect.OK || withDefect.Status != "UNRESOLVED-DEFECTS" || withDefect.RebaseCarryover {
			t.Fatalf("got %+v, want UNRESOLVED-DEFECTS (must never bypass defects)", withDefect)
		}

		withUntrackedNIT := EvaluateReviewGateWithOptions(gatePR{
			Number:      42,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "- **[NIT]** (`STYLE`) `a.go:12` — rename local"),
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: true,
			CheckRebase:          equivalentChecker,
		})
		if withUntrackedNIT.OK || withUntrackedNIT.Status != "UNTRACKED-NITS" {
			t.Fatalf("got %+v, want UNTRACKED-NITS (must never bypass untracked NITs)", withUntrackedNIT)
		}

		withTrackedNIT := EvaluateReviewGateWithOptions(gatePR{
			Number:      42,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "- **[NIT]** (`STYLE`) `a.go:12` — rename local"),
			}},
			Comments: []gateComment{{
				CreatedAt: "2026-12-03T01:05:00Z",
				Body:      "Tracked-In: #90",
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: true,
			CheckRebase:          equivalentChecker,
		})
		if !withTrackedNIT.OK || withTrackedNIT.Status != "REBASE-EQUIVALENT" || !withTrackedNIT.RebaseCarryover {
			t.Fatalf("got %+v, want REBASE-EQUIVALENT when NIT is tracked", withTrackedNIT)
		}
	})

	t.Run("rebase_verify_needed_and_stale_and_disabled", func(t *testing.T) {
		verifyNeeded := EvaluateReviewGateWithOptions(gatePR{
			Number:      43,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "None."),
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: true,
			CheckRebase: func(_, _, _ string) RebaseCheckResult {
				return RebaseCheckResult{Status: "REBASE-VERIFY-NEEDED", Reason: "overlapping base file(s): a.go"}
			},
		})
		if verifyNeeded.OK || verifyNeeded.Status != "REBASE-VERIFY-NEEDED" || !strings.Contains(verifyNeeded.RebaseReason, "a.go") {
			t.Fatalf("got %+v, want REBASE-VERIFY-NEEDED", verifyNeeded)
		}

		staleDiff := EvaluateReviewGateWithOptions(gatePR{
			Number:      44,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "None."),
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: true,
			CheckRebase: func(_, _, _ string) RebaseCheckResult {
				return RebaseCheckResult{Status: "STALE-REVIEW", Reason: "patch-id mismatch"}
			},
		})
		if staleDiff.OK || staleDiff.Status != "STALE-REVIEW" {
			t.Fatalf("got %+v, want STALE-REVIEW", staleDiff)
		}

		disabled := EvaluateReviewGateWithOptions(gatePR{
			Number:      45,
			BaseRefName: "main",
			HeadRefOid:  newHead,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", oldHead, "None."),
			}},
		}, GateOptions{
			MaxRounds:            3,
			AllowRebaseCarryover: false,
			CheckRebase:          equivalentChecker,
		})
		if disabled.OK || disabled.Status != "STALE-REVIEW" {
			t.Fatalf("got %+v, want STALE-REVIEW when carryover disabled", disabled)
		}
	})
}

func TestRunReviewGateRepoDirConfigAndOverride(t *testing.T) {
	head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	oldHead := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	repoDir := t.TempDir()
	cfgData := `{"version":1,"review":{"max_rounds":5,"allow_rebase_carryover":false}}`
	if err := os.WriteFile(filepath.Join(repoDir, ".slophound.json"), []byte(cfgData), 0o644); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(gatePR{
		Number:      55,
		BaseRefName: "main",
		HeadRefOid:  head,
		Reviews: []gateReview{{
			SubmittedAt: "2026-12-03T01:00:00Z",
			Body:        reviewBody(1, "APPROVE", head, "None — clean."),
		}},
	})
	var out, errBuf bytes.Buffer
	rc := RunReviewGate([]string{"55", "--repo", "acme/demo", "--repo-dir", repoDir, "--format", "json"}, board.Deps{
		Runner:  &mockGateRunner{prJSON: payload},
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("RunReviewGate rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	var rep GateReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.MaxRounds != 5 {
		t.Fatalf("MaxRounds=%d, want 5 from .slophound.json", rep.MaxRounds)
	}

	// Explicit --max-rounds overrides .slophound.json.
	out.Reset()
	errBuf.Reset()
	rc = RunReviewGate([]string{"55", "--repo=acme/demo", "--repo-dir=" + repoDir, "--max-rounds=2", "--format=json"}, board.Deps{
		Runner: &mockGateRunner{prJSON: payload},
		Stdout: &out,
		Stderr: &errBuf,
	})
	if rc != 0 {
		t.Fatalf("RunReviewGate override rc=%d err=%s", rc, errBuf.String())
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.MaxRounds != 2 {
		t.Fatalf("MaxRounds=%d, want 2 from explicit --max-rounds", rep.MaxRounds)
	}

	// allow_rebase_carryover=false in .slophound.json forces STALE-REVIEW even if head could be checked.
	stalePayload, _ := json.Marshal(gatePR{
		Number:      56,
		BaseRefName: "main",
		HeadRefOid:  head,
		Reviews: []gateReview{{
			SubmittedAt: "2026-12-03T01:00:00Z",
			Body:        reviewBody(1, "APPROVE", oldHead, "None."),
		}},
	})
	out.Reset()
	errBuf.Reset()
	rc = RunReviewGate([]string{"56", "--repo", "acme/demo", "--repo-dir", repoDir, "--format", "json"}, board.Deps{
		Runner: &mockGateRunner{prJSON: stalePayload},
		Stdout: &out,
		Stderr: &errBuf,
	})
	if rc != 1 {
		t.Fatalf("expected exit 1 when allow_rebase_carryover=false, got %d", rc)
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || rep.Status != "STALE-REVIEW" {
		t.Fatalf("expected STALE-REVIEW, got err=%v rep=%+v", err, rep)
	}

	// Empty --repo-dir and invalid JSON config exit 2.
	out.Reset()
	errBuf.Reset()
	if rc := RunReviewGate([]string{"55", "--repo-dir", "   "}, board.Deps{Stdout: &out, Stderr: &errBuf}); rc != 2 {
		t.Fatalf("empty --repo-dir rc=%d, want 2", rc)
	}
	badCfgDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(badCfgDir, ".slophound.json"), []byte("{bad"), 0o644)
	if rc := RunReviewGate([]string{"55", "--repo", "acme/demo", "--repo-dir", badCfgDir}, board.Deps{Stdout: &out, Stderr: &errBuf}); rc != 2 {
		t.Fatalf("invalid config rc=%d, want 2", rc)
	}
}
