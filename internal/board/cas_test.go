package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type raceInjectingRunner struct {
	*mockRunner
	injectBeforeFirstPost bool
	injected              bool
	postCount             int
}

func (r *raceInjectingRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if r.injectBeforeFirstPost && name == "gh" && len(args) >= 4 && args[0] == "api" && args[1] == "-X" && args[2] == "POST" {
		r.postCount++
		if !r.injected && r.postCount == 1 {
			r.injected = true
			// Extract issue number from repos/owner/repo/issues/<N>/comments
			for _, a := range args {
				if strings.Contains(a, "/issues/") && strings.HasSuffix(a, "/comments") {
					parts := strings.Split(strings.Trim(a, "/"), "/")
					if len(parts) >= 6 {
						var issNum int
						fmt.Sscanf(parts[4], "%d", &issNum)
						if r.apiComments == nil {
							r.apiComments = make(map[int][]APIComment)
						}
						r.apiComments[issNum] = append(r.apiComments[issNum], APIComment{
							ID:   500,
							Body: "Claimed-By: @rival (rival-bot)\nClaim-Nonce: 00112233445566778899aabbccddeeff\nBranch: feat/rival\nLease-Expires: 2026-01-10T15:00:00Z",
						})
					}
				}
			}
		}
	}
	return r.mockRunner.Run(dir, stdin, name, args...)
}

func TestCASClaimLowestCommentIDWinsAndLoserDeletesComment(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)

	// Case 1: Competing earlier Claim-Nonce comment (ID=500 < ours ID=1001) -> we lose, delete our comment, zero edits.
	mLoss := &mockRunner{
		issues: []Issue{{Number: 20, Title: "feat: CAS target", State: "open", Labels: []Label{{Name: "status:ready"}}}},
		apiComments: map[int][]APIComment{
			20: {{
				ID:   500,
				Body: "Claimed-By: @rival (rival-agent)\nClaim-Nonce: aabbccddeeff00112233445566778899\nBranch: feat/20-cas-target\nLease-Expires: 2026-01-10T15:00:00Z",
			}},
		},
	}
	deps, _, errBuf := makeDeps(work, mLoss)
	rc := RunClaim([]string{"20", "--repo", "acme/demo", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps)
	if rc != 1 || !strings.Contains(errBuf.String(), "lost CAS claim race") {
		t.Fatalf("expected CAS race loss exit 1, got rc=%d stderr=%s", rc, errBuf.String())
	}
	if len(mLoss.deletedComments) != 1 || mLoss.deletedComments[0] != 1001 {
		t.Fatalf("expected losing comment 1001 to be deleted, got %v", mLoss.deletedComments)
	}
	if len(mLoss.apiComments[20]) != 1 || mLoss.apiComments[20][0].ID != 500 {
		t.Fatalf("expected only winner comment 500 remaining, got %+v", mLoss.apiComments[20])
	}
	if mLoss.hasCallPrefix("issue edit ") {
		t.Fatalf("loser must never call gh issue edit, calls=%+v", mLoss.calls)
	}
	if _, found, _ := LoadActiveTask(work); found {
		t.Fatalf("loser must not write active-task.json")
	}
	if cur := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD"); cur != "main" {
		t.Fatalf("loser must stay on main, got %q", cur)
	}

	// Case 2: Paginated >100 comments with Lease expired epoch reset + competing higher ID -> lowest in epoch wins.
	var oldComments []APIComment
	oldComments = append(oldComments, APIComment{
		ID:   10,
		Body: "Claimed-By: @stale (old-bot)\nClaim-Nonce: 11111111111111111111111111111111",
	})
	for id := int64(11); id <= 112; id++ {
		oldComments = append(oldComments, APIComment{ID: id, Body: "chatter"})
	}
	oldComments = append(oldComments, APIComment{
		ID:   113,
		Body: "Lease expired after inactivity (> 3h with no branch push or /ping). Returning to status:ready.",
	})
	mWin := &mockRunner{
		issues: []Issue{{Number: 20, Title: "feat: CAS target", State: "open", Labels: []Label{{Name: "status:ready"}}}},
		apiComments: map[int][]APIComment{
			20: oldComments,
		},
	}
	depsWin, outWin, errWin := makeDeps(work, mWin)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, depsWin); rc != 0 {
		t.Fatalf("expected epoch-reset CAS win rc=0, got %d stderr=%s", rc, errWin.String())
	}
	if !mWin.hasCallPrefix("api repos/acme/demo/issues/20/comments?per_page=100&page=2") {
		t.Fatalf("expected page=2 pagination call, calls=%+v", mWin.calls)
	}
	if !strings.Contains(outWin.String(), "claimed #20") {
		t.Fatalf("unexpected stdout: %s", outWin.String())
	}
}

func TestClaimNextPriorityTiersShuffleAndRaceHop(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)

	// Verify priority tier ordering and crypto/rand shuffle variation.
	raw := []Issue{
		{Number: 1, Labels: []Label{{Name: "status:ready"}, {Name: "priority:low"}}},
		{Number: 2, Labels: []Label{{Name: "status:ready"}}},
		{Number: 3, Labels: []Label{{Name: "status:ready"}, {Name: "priority:high"}}},
		{Number: 4, Labels: []Label{{Name: "status:ready"}, {Name: "priority:critical"}}},
	}
	seenFirst := make(map[int]bool)
	for trial := 0; trial < 30; trial++ {
		ordered, err := SortAndShuffleByPriority(raw)
		if err != nil {
			t.Fatal(err)
		}
		if ordered[2].Number != 2 || ordered[3].Number != 1 {
			t.Fatalf("expected normal #2 then low #1 after high/critical tier, got %+v", ordered)
		}
		if ordered[0].Number != 3 && ordered[0].Number != 4 {
			t.Fatalf("expected top tier #3 or #4 first, got #%d", ordered[0].Number)
		}
		seenFirst[ordered[0].Number] = true
	}
	if !seenFirst[3] || !seenFirst[4] {
		t.Fatalf("expected crypto/rand shuffle across top tier, saw %v", seenFirst)
	}

	// Simulate race loss on first candidate -> deletes comment, skips edit, hops to second top-tier candidate.
	base := &mockRunner{
		issues: []Issue{
			{Number: 10, Title: "feat: low item", Labels: []Label{{Name: "status:ready"}, {Name: "priority:low"}}},
			{Number: 11, Title: "feat: high one", Labels: []Label{{Name: "status:ready"}, {Name: "priority:high"}}},
			{Number: 12, Title: "feat: high two", Labels: []Label{{Name: "status:ready"}, {Name: "priority:critical"}}},
			{Number: 13, Title: "feat: assigned high", Assignees: []User{{Login: "taken"}}, Labels: []Label{{Name: "status:ready"}, {Name: "priority:high"}}},
		},
	}
	runner := &raceInjectingRunner{mockRunner: base, injectBeforeFirstPost: true}
	deps, out, errBuf := makeDeps(work, runner)
	if rc := RunClaim([]string{"--next", "--repo", "acme/demo", "--agent", "swarm-1", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("claim --next rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	if len(base.deletedComments) != 1 {
		t.Fatalf("expected 1 deleted losing comment on race hop, got %v", base.deletedComments)
	}
	task, found, err := LoadActiveTask(work)
	if err != nil || !found {
		t.Fatalf("expected active-task.json written after --next hop, found=%v err=%v", found, err)
	}
	if task.Issue != 11 && task.Issue != 12 {
		t.Fatalf("expected winner from high/critical tier (#11 or #12), got #%d", task.Issue)
	}
	if !strings.Contains(errBuf.String(), "trying next candidate") {
		t.Fatalf("expected race-hop notice on stderr, got %q", errBuf.String())
	}
}

func TestClaimNextLocalModeAndWorktree(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	lb := LocalBoard{
		Version: LocalBoardVersion,
		Repo:    "acme/demo",
		NextID:  5,
		Items: []LocalBoardItem{
			{Number: 1, Title: "feat: low task", Status: LocalStatusReady, Labels: []string{"status:ready", "priority:low"}},
			{Number: 2, Title: "feat: normal task", Status: LocalStatusReady, Labels: []string{"status:ready"}},
			{Number: 3, Title: "feat: high task", Status: LocalStatusReady, Labels: []string{"status:ready", "priority:high"}},
			{Number: 4, Title: "feat: assigned high", Status: LocalStatusReady, Assignee: "other", Labels: []string{"status:ready", "priority:high"}},
		},
	}
	if err := SaveLocalBoard(work, lb); err != nil {
		t.Fatal(err)
	}

	deps, out, errBuf := makeDeps(work, ExecRunner{})
	if rc := RunClaim([]string{"--next", "--local", "--worktree", "--agent", "local-bot", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("local claim --next --worktree rc=%d err=%s", rc, errBuf.String())
	}
	wantWT := filepath.Join(work, ".slophound", "worktrees", "3-high-task")
	if !strings.Contains(out.String(), "claimed #3") || !strings.Contains(out.String(), "3-high-task") {
		t.Fatalf("unexpected local worktree claim output: %s", out.String())
	}
	if cur := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD"); cur != "main" {
		t.Fatalf("root HEAD must remain main, got %q", cur)
	}
	task, found, err := LoadActiveTask(wantWT)
	if err != nil || !found || task.Issue != 3 {
		t.Fatalf("expected active-task.json inside worktree %s, found=%v err=%v task=%+v", wantWT, found, err, task)
	}
	if _, rootFound, _ := LoadActiveTask(work); rootFound {
		t.Fatalf("root workdir should not have active-task.json when --worktree is used")
	}
}

func TestClaimWorktreeConfinementAndCleanupWorktrees(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		issues: []Issue{
			{Number: 20, Title: "feat: first worktree", State: "open", Labels: []Label{{Name: "status:ready"}}},
			{Number: 21, Title: "feat: second worktree", State: "open", Labels: []Label{{Name: "status:ready"}}},
		},
	}

	// Reject outside-repo worktree path and symlinked worktree ancestor.
	depsBad, _, errBad := makeDeps(work, m)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--worktree", "../escape", "--no-sweep"}, depsBad); rc != 2 {
		t.Fatalf("expected exit 2 on escaping --worktree, got rc=%d err=%s", rc, errBad.String())
	}
	if m.hasCallPrefix("api -X POST") || m.hasCallPrefix("issue edit") {
		t.Fatalf("expected zero CAS comment calls on invalid worktree path, calls=%+v", m.calls)
	}

	outside := t.TempDir()
	linkParent := filepath.Join(work, "wtlink")
	if err := os.Symlink(outside, linkParent); err == nil {
		m.calls = nil
		depsLink, _, errLink := makeDeps(work, m)
		if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--worktree", "wtlink/sub", "--no-sweep"}, depsLink); rc != 2 {
			t.Fatalf("expected exit 2 on symlinked --worktree ancestor, got rc=%d err=%s", rc, errLink.String())
		}
		_ = os.Remove(linkParent)
	}

	// Claim #20 into default worktree and #21 into custom confined worktree.
	m.calls = nil
	deps1, out1, err1 := makeDeps(work, m)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--worktree", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps1); rc != 0 {
		t.Fatalf("worktree claim #20 rc=%d err=%s", rc, err1.String())
	}
	wt20 := filepath.Join(work, ".slophound", "worktrees", "20-first-worktree")
	if !strings.Contains(out1.String(), "20-first-worktree") {
		t.Fatalf("expected worktree path in stdout, got %s", out1.String())
	}
	if _, found, err := LoadActiveTask(wt20); err != nil || !found {
		t.Fatalf("expected active-task.json in %s, found=%v err=%v", wt20, found, err)
	}

	deps2, _, err2 := makeDeps(work, m)
	if rc := RunClaim([]string{"21", "--repo", "acme/demo", "--worktree", "custom/wt-21", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps2); rc != 0 {
		t.Fatalf("worktree claim #21 rc=%d err=%s", rc, err2.String())
	}
	wt21 := filepath.Join(work, "custom", "wt-21")
	if cur := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD"); cur != "main" {
		t.Fatalf("root HEAD modified after --worktree claims: %q", cur)
	}

	// Mark #20 closed, keep #21 open, test cleanup-worktrees --dry-run and real cleanup.
	m.issues[0].State = "closed"
	depsDry, outDry, errDry := makeDeps(work, m)
	if rc := RunCLI([]string{"cleanup-worktrees", "--dry-run", "--repo", "acme/demo"}, depsDry); rc != 0 {
		t.Fatalf("cleanup-worktrees --dry-run rc=%d err=%s", rc, errDry.String())
	}
	if !strings.Contains(outDry.String(), "would remove worktree") || !strings.Contains(outDry.String(), "20-first-worktree") {
		t.Fatalf("unexpected dry-run output: %s", outDry.String())
	}
	if _, err := os.Stat(wt20); err != nil {
		t.Fatalf("dry-run removed %s", wt20)
	}

	depsClean, outClean, errClean := makeDeps(work, m)
	if rc := RunCLI([]string{"cleanup-worktrees", "--repo", "acme/demo"}, depsClean); rc != 0 {
		t.Fatalf("cleanup-worktrees rc=%d err=%s", rc, errClean.String())
	}
	if !strings.Contains(outClean.String(), "removed") || !strings.Contains(outClean.String(), "#20 closed") {
		t.Fatalf("unexpected cleanup output: %s", outClean.String())
	}
	if _, err := os.Stat(wt20); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed, stat err=%v", wt20, err)
	}
	if _, err := os.Stat(wt21); err != nil {
		t.Fatalf("expected open issue worktree %s to remain, err=%v", wt21, err)
	}
}

func TestLazySweepSkipsBranchAPIOnFreshClaimsAndEnforcesCooldown(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{{Name: "feat/10-fresh"}}},
		commitDates: map[string]string{"feat/10-fresh": "2026-01-10T11:30:00Z"},
		issues: []Issue{
			{
				Number:    10,
				Title:     "feat: fresh claim",
				Assignees: []User{{Login: "alice"}},
				Labels:    []Label{{Name: "status:in-progress"}},
				Comments:  []Comment{{CreatedAt: "2026-01-10T11:30:00Z", Body: "Claimed-By: @alice"}},
			},
			{
				Number: 20,
				Title:  "feat: ready work",
				Labels: []Label{{Name: "status:ready"}},
			},
		},
	}

	// 1. Fresh claim -> ZERO branch/commit API calls in sweep, and writes last-sweep.json.
	deps, out, errBuf := makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("sweep rc=%d err=%s", rc, errBuf.String())
	}
	if m.hasCallPrefix("api --paginate") || m.hasCallPrefix("api repos/acme/demo/branches") {
		t.Fatalf("lazy sweep must make ZERO branch API calls on fresh claims, calls=%+v", m.calls)
	}
	if !strings.Contains(out.String(), "no expired claims found") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
	cache, found, err := LoadSweepCache(work)
	if err != nil || !found || cache.LastSweepAt != "2026-01-10T12:00:00Z" {
		t.Fatalf("expected saved last-sweep.json, got found=%v err=%v cache=%+v", found, err, cache)
	}

	// 2. Pre-claim sweep within 5m cooldown skips lease-expiry issue list calls while still running unblock check.
	m.calls = nil
	depsClaim, _, errClaim := makeDeps(work, m)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--now", "2026-01-10T12:02:00Z"}, depsClaim); rc != 0 {
		t.Fatalf("claim within cooldown rc=%d err=%s", rc, errClaim.String())
	}
	if m.hasCallPrefix("issue list --repo acme/demo --state open --label status:in-progress") ||
		m.hasCallPrefix("issue list --repo acme/demo --state open --label status:paused-quota") ||
		m.hasCallPrefix("api --paginate") {
		t.Fatalf("pre-claim lease sweep should skip within 5m cooldown, calls=%+v", m.calls)
	}
	if !m.hasCallPrefix("issue list --repo acme/demo --state open --label status:blocked") {
		t.Fatalf("expected unblock check to still run during cooldown, calls=%+v", m.calls)
	}

	// 3. Explicit sweep WITHOUT --sweep-cooldown runs even within 5m; WITH --sweep-cooldown 5m skips lease sweep but runs unblock check.
	m.calls = nil
	depsSwSkip, outSwSkip, _ := makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--sweep-cooldown", "5m", "--now", "2026-01-10T12:02:00Z"}, depsSwSkip); rc != 0 {
		t.Fatalf("sweep with --sweep-cooldown rc=%d", rc)
	}
	if m.hasCallPrefix("issue list --repo acme/demo --state open --label status:in-progress") ||
		m.hasCallPrefix("issue list --repo acme/demo --state open --label status:paused-quota") ||
		!strings.Contains(outSwSkip.String(), "cooldown") {
		t.Fatalf("expected explicit sweep with --sweep-cooldown to skip lease sweep, calls=%+v out=%s", m.calls, outSwSkip.String())
	}
	if !m.hasCallPrefix("issue list --repo acme/demo --state open --label status:blocked") {
		t.Fatalf("expected explicit sweep with --sweep-cooldown to still run unblock check, calls=%+v", m.calls)
	}

	m.calls = nil
	depsSwRun, _, _ := makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:02:00Z"}, depsSwRun); rc != 0 {
		t.Fatalf("explicit sweep rc=%d", rc)
	}
	if !m.hasCallPrefix("issue list ") {
		t.Fatalf("explicit sweep without --sweep-cooldown must run, calls=%+v", m.calls)
	}

	// 4. Mixed fresh (#10) + stale (#12) claims -> calls branch API and expires only #12.
	m.issues = append(m.issues, Issue{
		Number:    12,
		Title:     "feat: stale claim",
		Assignees: []User{{Login: "bob"}},
		Labels:    []Label{{Name: "status:in-progress"}},
		Comments:  []Comment{{CreatedAt: "2026-01-10T07:00:00Z", Body: "Claimed-By: @bob"}},
	})
	m.calls = nil
	depsMix, _, errMix := makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, depsMix); rc != 0 {
		t.Fatalf("mixed sweep rc=%d err=%s", rc, errMix.String())
	}
	if !m.hasCallPrefix("api --paginate repos/acme/demo/branches") || !m.hasCallPrefix("issue edit 12 ") || m.hasCallPrefix("issue edit 10 ") {
		t.Fatalf("expected branch API check and expiration of #12 only, calls=%+v", m.calls)
	}

	// 5. Symlinked last-sweep.json is refused.
	outside := filepath.Join(t.TempDir(), "evil-sweep.json")
	_ = os.WriteFile(outside, []byte(`{"version":1,"last_sweep_at":"2026-01-10T12:00:00Z"}`), 0o644)
	cacheFile := filepath.Join(work, ".slophound", "last-sweep.json")
	_ = os.Remove(cacheFile)
	if err := os.Symlink(outside, cacheFile); err == nil {
		if _, _, err := LoadSweepCache(work); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink refusal for last-sweep.json, got %v", err)
		}
		if err := SaveSweepCache(work, "acme/demo", time.Now()); err == nil {
			t.Fatalf("expected SaveSweepCache to refuse symlinked last-sweep.json")
		}
	}

	// Verify ErrClaimRaceLost unwrapping helper too.
	var rErr error = &ClaimRaceLostError{Number: 1, MyCommentID: 2, WinnerCommentID: 1, WinnerBy: "@alice"}
	if !errors.Is(rErr, ErrClaimRaceLost) {
		t.Fatalf("expected errors.Is(ErrClaimRaceLost)")
	}
	_ = json.Marshal
}
