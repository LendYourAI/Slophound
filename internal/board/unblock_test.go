package board

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestExecUnblockAutoPromotesAndPreservesManualBlocks(t *testing.T) {
	runner := &mockRunner{
		repoName: "acme/demo",
		issues: []Issue{
			{Number: 10, State: "closed", Title: "Wave 0"},
			{Number: 11, State: "closed", Title: "Wave 0b"},
			{Number: 12, State: "open", Title: "Open Prerequisite"},
			{
				Number: 20,
				Title:  "Wave 1 Ready",
				Labels: []Label{{Name: "status:blocked"}},
				Body:   "### Objective\nDo work.\n\n### Task Dependencies\n\n- #10\n- #11\n",
			},
			{
				Number: 21,
				Title:  "Wave 1 Still Blocked",
				Labels: []Label{{Name: "status:blocked"}},
				Body:   "### Objective\nWait on #12.\n\n### Task Dependencies\n\n- #10\n- #12\n",
			},
			{
				Number: 22,
				Title:  "Manual Human Block",
				Labels: []Label{{Name: "status:blocked"}},
				Body:   "### Objective\nManual hold.\n\n### Task Dependencies\n\nNone\n",
			},
		},
	}

	var out, errBuf bytes.Buffer
	rc := RunUnblock([]string{"--repo", "acme/demo"}, Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("RunUnblock code=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "#20 -> status:ready (#10, #11 closed)") {
		t.Fatalf("expected #20 unblock message, got %q", out.String())
	}
	if !runner.hasCallPrefix("issue edit 20 --repo acme/demo --remove-label status:blocked --add-label status:ready") {
		t.Fatalf("missing label swap call on #20: %+v", runner.calls)
	}
	if runner.hasCallPrefix("issue edit 21 ") {
		t.Fatalf("#21 still has open dependency #12 and must not be unblocked")
	}
	if runner.hasCallPrefix("issue edit 22 ") {
		t.Fatalf("#22 is a manual block (None) and must never be auto-unblocked")
	}
	joinedComments := strings.Join(runner.comments, "\n")
	if !strings.Contains(joinedComments, "Unblocked automatically: prerequisite task(s) #10, #11 closed.") {
		t.Fatalf("missing audit comment on #20: %s", joinedComments)
	}
}

type mutatingMockRunner struct {
	*mockRunner
}

func (r *mutatingMockRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	out, errOut, err := r.mockRunner.Run(dir, stdin, name, args...)
	if err == nil && name == "gh" && len(args) >= 3 && args[0] == "issue" && args[1] == "edit" {
		var num int
		if _, sErr := fmt.Sscanf(args[2], "%d", &num); sErr == nil {
			for idx := range r.issues {
				if r.issues[idx].Number != num {
					continue
				}
				var removeLbl, addLbl string
				for i := 3; i+1 < len(args); i++ {
					if args[i] == "--remove-label" {
						removeLbl = args[i+1]
					} else if args[i] == "--add-label" {
						addLbl = args[i+1]
					}
				}
				if removeLbl != "" {
					filtered := r.issues[idx].Labels[:0]
					for _, l := range r.issues[idx].Labels {
						if l.Name != removeLbl {
							filtered = append(filtered, l)
						}
					}
					r.issues[idx].Labels = filtered
				}
				if addLbl != "" {
					r.issues[idx].Labels = append(r.issues[idx].Labels, Label{Name: addLbl})
				}
			}
		}
	}
	return out, errOut, err
}

func TestRunClaimRejectsBlockedIssueAndListsOpenDeps(t *testing.T) {
	_, dir := setupOriginAndWorkRepo(t)
	base := &mockRunner{
		repoName: "acme/demo",
		issues: []Issue{
			{Number: 12, State: "open", Title: "Still Open Prereq"},
			{
				Number: 30,
				Title:  "Blocked Slice",
				Labels: []Label{{Name: "status:blocked"}},
				Body:   "### Objective\nWait.\n\n### Task Dependencies\n\n- #12\n",
			},
		},
	}
	runner := &mutatingMockRunner{mockRunner: base}

	var out, errBuf bytes.Buffer
	rc := RunClaim([]string{"30", "--repo", "acme/demo"}, Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: dir,
	})
	if rc != 1 {
		t.Fatalf("expected exit 1 claiming blocked issue, got %d (stderr=%s)", rc, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "status:blocked") || !strings.Contains(errBuf.String(), "#12") {
		t.Fatalf("expected explicit blocked message mentioning #12, got %q", errBuf.String())
	}

	// Once #12 closes, RunClaim auto-promotes #30 from status:blocked -> status:ready and claims it.
	runner.issues[0].State = "closed"
	origEdit := func() {
		out.Reset()
		errBuf.Reset()
		runner.calls = nil
		rc := RunClaim([]string{"30", "--repo", "acme/demo", "--no-sweep"}, Deps{
			Runner:  runner,
			Stdout:  &out,
			Stderr:  &errBuf,
			WorkDir: dir,
		})
		if rc != 0 {
			t.Fatalf("expected RunClaim to unblock and claim #30 after #12 closed, rc=%d stderr=%s", rc, errBuf.String())
		}
		if !runner.hasCallPrefix("issue edit 30 --repo acme/demo --remove-label status:blocked --add-label status:ready") {
			t.Fatalf("expected unblock label swap before claim: %+v", runner.calls)
		}
	}
	origEdit()
}

func TestUnblockMixedNonIssueDepDryRunAndSweepIntegration(t *testing.T) {
	runner := &mockRunner{
		repoName: "acme/demo",
		issues: []Issue{
			{Number: 10, State: "closed", Title: "Closed Prereq"},
			{
				Number: 40,
				Title:  "Ready for unblock",
				Labels: []Label{{Name: "status:blocked"}},
				Body:   "### Objective\nPromote me.\n\n### Task Dependencies\n\n- #10\n",
			},
			{
				Number: 41,
				Title:  "Mixed symbolic/manual blocker",
				Labels: []Label{{Name: "status:blocked"}},
				Body:   "### Objective\nKeep blocked.\n\n### Task Dependencies\n\n- #10\n- S2\n",
			},
		},
	}

	// --dry-run must report candidate #40 without mutating GitHub, and skip mixed #41.
	var dryOut, dryErr bytes.Buffer
	rc := RunUnblock([]string{"--repo", "acme/demo", "--dry-run"}, Deps{
		Runner:  runner,
		Stdout:  &dryOut,
		Stderr:  &dryErr,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("RunUnblock --dry-run code=%d stderr=%s", rc, dryErr.String())
	}
	if !strings.Contains(dryOut.String(), "would unblock #40") || strings.Contains(dryOut.String(), "#41") {
		t.Fatalf("unexpected dry-run unblock output: %q", dryOut.String())
	}
	if runner.hasCallPrefix("issue edit ") || runner.hasCallPrefix("issue comment ") {
		t.Fatalf("dry-run must not mutate issues: %+v", runner.calls)
	}

	// RunSweep promotes #40 even when 0 claims exist, and keeps mixed #41 blocked.
	var swOut, swErr bytes.Buffer
	runner.calls = nil
	if swRC := RunSweep([]string{"--repo", "acme/demo"}, Deps{
		Runner:  runner,
		Stdout:  &swOut,
		Stderr:  &swErr,
		WorkDir: t.TempDir(),
	}); swRC != 0 {
		t.Fatalf("RunSweep code=%d stderr=%s", swRC, swErr.String())
	}
	if !runner.hasCallPrefix("issue edit 40 --repo acme/demo --remove-label status:blocked --add-label status:ready") {
		t.Fatalf("expected RunSweep to auto-unblock #40: %+v", runner.calls)
	}
	if runner.hasCallPrefix("issue edit 41 ") {
		t.Fatalf("mixed dependency #10 + S2 on #41 must stay blocked")
	}
}
