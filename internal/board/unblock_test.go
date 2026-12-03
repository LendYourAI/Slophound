package board

import (
	"bytes"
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

func TestRunClaimRejectsBlockedIssueAndListsOpenDeps(t *testing.T) {
	_, dir := setupOriginAndWorkRepo(t)
	runner := &mockRunner{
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
}
