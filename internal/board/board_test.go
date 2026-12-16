package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type ghCall struct {
	Args  []string
	Stdin string
}

type mockRunner struct {
	realGit         ExecRunner
	issues          []Issue
	prs             []ghPR
	branchPages     [][]apiBranch
	commitDates     map[string]string
	currentUser     string
	repoName        string
	calls           []ghCall
	comments        []string
	apiComments     map[int][]APIComment
	nextCommentID   int64
	deletedComments []int64
	failOnIssueOp   bool
}

func (m *mockRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		return m.realGit.Run(dir, stdin, name, args...)
	}
	if name != "gh" {
		return nil, []byte("unexpected binary: " + name), errors.New("unexpected binary")
	}

	m.calls = append(m.calls, ghCall{
		Args:  append([]string(nil), args...),
		Stdin: string(stdin),
	})

	if len(args) >= 2 && args[0] == "api" {
		paginate := false
		method := "GET"
		jqExpr := ""
		endpoint := ""
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--paginate":
				paginate = true
			case "-X", "--method":
				if i+1 < len(args) {
					method = strings.ToUpper(args[i+1])
					i++
				}
			case "--input":
				if i+1 < len(args) {
					i++
				}
			case "--jq":
				if i+1 < len(args) {
					jqExpr = args[i+1]
					i++
				}
			default:
				if !strings.HasPrefix(args[i], "-") {
					endpoint = args[i]
				}
			}
		}

		if endpoint == "user" {
			login := m.currentUser
			if login == "" {
				login = "mock-agent"
			}
			if jqExpr == ".login" {
				return []byte(login + "\n"), nil, nil
			}
			b, _ := json.Marshal(map[string]string{"login": login})
			return b, nil, nil
		}

		if method == "DELETE" {
			if idx := strings.Index(endpoint, "/issues/comments/"); idx >= 0 {
				idStr := endpoint[idx+len("/issues/comments/"):]
				cid, err := strconv.ParseInt(idStr, 10, 64)
				if err != nil {
					return nil, []byte("bad comment id"), err
				}
				m.deletedComments = append(m.deletedComments, cid)
				for issNum, list := range m.apiComments {
					filtered := list[:0]
					for _, c := range list {
						if c.ID != cid {
							filtered = append(filtered, c)
						}
					}
					m.apiComments[issNum] = filtered
				}
				return []byte("{}"), nil, nil
			}
		}

		if strings.Contains(endpoint, "/issues/") && strings.Contains(endpoint, "/comments") {
			basePath := endpoint
			queryStr := ""
			if qIdx := strings.Index(endpoint, "?"); qIdx >= 0 {
				basePath = endpoint[:qIdx]
				queryStr = endpoint[qIdx+1:]
			}
			parts := strings.Split(strings.Trim(basePath, "/"), "/")
			if len(parts) >= 6 && parts[3] == "issues" && parts[5] == "comments" {
				issNum, err := strconv.Atoi(parts[4])
				if err == nil {
					if method == "POST" {
						if m.failOnIssueOp {
							return nil, []byte("comment failed"), errors.New("exit status 1")
						}
						var bodyPayload struct {
							Body string `json:"body"`
						}
						if err := json.Unmarshal(stdin, &bodyPayload); err != nil {
							return nil, []byte(err.Error()), err
						}
						if m.nextCommentID < 1000 {
							m.nextCommentID = 1000
						}
						m.nextCommentID++
						if m.apiComments == nil {
							m.apiComments = make(map[int][]APIComment)
						}
						c := APIComment{
							ID:   m.nextCommentID,
							Body: bodyPayload.Body,
							User: User{Login: m.currentUser},
						}
						m.apiComments[issNum] = append(m.apiComments[issNum], c)
						m.comments = append(m.comments, fmt.Sprintf("=== ISSUE #%d ===\n%s", issNum, bodyPayload.Body))
						b, _ := json.Marshal(c)
						return b, nil, nil
					}
					vals, _ := url.ParseQuery(queryStr)
					page := 1
					if pStr := vals.Get("page"); pStr != "" {
						if p, pErr := strconv.Atoi(pStr); pErr == nil && p > 0 {
							page = p
						}
					}
					perPage := 100
					if ppStr := vals.Get("per_page"); ppStr != "" {
						if pp, ppErr := strconv.Atoi(ppStr); ppErr == nil && pp > 0 {
							perPage = pp
						}
					}
					all := m.apiComments[issNum]
					start := (page - 1) * perPage
					if start >= len(all) {
						return []byte("[]"), nil, nil
					}
					end := start + perPage
					if end > len(all) {
						end = len(all)
					}
					b, _ := json.Marshal(all[start:end])
					return b, nil, nil
				}
			}
		}

		if strings.HasSuffix(endpoint, "/branches") {
			if len(m.branchPages) == 0 {
				return []byte("[]\n"), nil, nil
			}
			if paginate {
				var buf bytes.Buffer
				for _, page := range m.branchPages {
					b, _ := json.Marshal(page)
					buf.Write(b)
					buf.WriteByte('\n')
				}
				return buf.Bytes(), nil, nil
			}
			b, _ := json.Marshal(m.branchPages[0])
			return b, nil, nil
		}

		if idx := strings.Index(endpoint, "/commits/"); idx >= 0 {
			encoded := endpoint[idx+len("/commits/"):]
			br, err := url.PathUnescape(encoded)
			if err != nil {
				return nil, []byte(err.Error()), err
			}
			dateVal := m.commitDates[br]
			if dateVal == "" {
				return nil, []byte("commit not found for " + br), errors.New("exit status 1")
			}
			payload := map[string]any{
				"sha": "deadbeef",
				"commit": map[string]any{
					"committer": map[string]string{"date": dateVal},
				},
			}
			b, _ := json.Marshal(payload)
			return b, nil, nil
		}
	}

	if len(args) >= 2 && args[0] == "issue" {
		sub := args[1]
		switch sub {
		case "list":
			labelFilter := ""
			stateFilter := ""
			for i := 2; i < len(args); i++ {
				if args[i] == "--label" && i+1 < len(args) {
					labelFilter = args[i+1]
					i++
				} else if args[i] == "--state" && i+1 < len(args) {
					stateFilter = args[i+1]
					i++
				}
			}
			matched := make([]Issue, 0)
			for _, iss := range m.issues {
				if stateFilter == "open" && iss.State != "" && !strings.EqualFold(iss.State, "open") {
					continue
				}
				if labelFilter == "" {
					matched = append(matched, iss)
					continue
				}
				for _, l := range iss.Labels {
					if l.Name == labelFilter {
						matched = append(matched, iss)
						break
					}
				}
			}
			b, _ := json.Marshal(matched)
			return b, nil, nil
		case "view":
			var num int
			fmt.Sscanf(args[2], "%d", &num)
			for _, iss := range m.issues {
				if iss.Number == num {
					b, _ := json.Marshal(iss)
					return b, nil, nil
				}
			}
			return nil, []byte("issue not found"), errors.New("exit status 1")
		case "edit":
			if m.failOnIssueOp {
				return nil, []byte("edit failed"), errors.New("exit status 1")
			}
			return nil, nil, nil
		case "comment":
			if m.failOnIssueOp {
				return nil, []byte("comment failed"), errors.New("exit status 1")
			}
			m.comments = append(m.comments, fmt.Sprintf("=== ISSUE #%s ===\n%s", args[2], string(stdin)))
			return nil, nil, nil
		}
	}

	if len(args) >= 2 && args[0] == "pr" && args[1] == "list" {
		b, _ := json.Marshal(m.prs)
		return b, nil, nil
	}

	if len(args) >= 2 && args[0] == "repo" && args[1] == "view" {
		repo := m.repoName
		if repo == "" {
			repo = "acme/demo"
		}
		return []byte(repo + "\n"), nil, nil
	}

	return nil, []byte("unsupported mock gh command: " + strings.Join(args, " ")), errors.New("exit status 1")
}

func (m *mockRunner) hasCallPrefix(prefix string) bool {
	for _, c := range m.calls {
		if strings.HasPrefix(strings.Join(c.Args, " "), prefix) {
			return true
		}
	}
	return false
}

func (m *mockRunner) findCall(prefix string) (ghCall, bool) {
	for _, c := range m.calls {
		if strings.HasPrefix(strings.Join(c.Args, " "), prefix) {
			return c, true
		}
	}
	return ghCall{}, false
}

func setupOriginAndWorkRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")

	runGitTest(t, root, "init", "--bare", "-q", "--", origin)
	runGitTest(t, root, "clone", "-q", "--", origin, work)
	runGitTest(t, work, "config", "user.name", "Slophound Test")
	runGitTest(t, work, "config", "user.email", "test@slophound.local")
	runGitTest(t, work, "checkout", "-B", "main", "-q")
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, work, "add", "README.md")
	runGitTest(t, work, "commit", "-q", "-m", "chore: initial commit")
	runGitTest(t, work, "push", "-q", "-u", "origin", "main")
	return origin, work
}

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func makeDeps(workDir string, runner Runner) (Deps, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	return Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: workDir,
	}, &out, &errBuf
}

func TestSweepPaginatesOver30BranchesAndPreservesBranchRef(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	page1 := make([]apiBranch, 0, 30)
	for i := 1; i <= 30; i++ {
		page1 = append(page1, apiBranch{Name: fmt.Sprintf("chore/99%d-dummy-%d", i, i)})
	}
	page2 := []apiBranch{
		{Name: "main"},
		{Name: "feat/10-late-branch"},
		{Name: "feat/11-stale-branch"},
		{Name: "chore/998-tail-a"},
		{Name: "chore/999-tail-b"},
	}

	m := &mockRunner{
		branchPages: [][]apiBranch{page1, page2},
		commitDates: map[string]string{
			"feat/10-late-branch":  "2026-01-10T11:30:00Z",
			"feat/11-stale-branch": "2026-01-10T07:00:00Z",
		},
		issues: []Issue{
			{
				Number:    10,
				Title:     "feat: kept alive by page 2 branch",
				Assignees: []User{{Login: "alice"}},
				Labels:    []Label{{Name: "status:in-progress"}},
				Comments:  []Comment{{CreatedAt: "2026-01-10T07:00:00Z", Body: "Claimed-By: @alice\nBranch: feat/10-late-branch"}},
			},
			{
				Number:    11,
				Title:     "feat: truly expired issue",
				Assignees: []User{{Login: "bob"}},
				Labels:    []Label{{Name: "status:in-progress"}},
				Comments:  []Comment{{CreatedAt: "2026-01-10T07:00:00Z", Body: "Claimed-By: @bob\nBranch: feat/11-stale-branch"}},
			},
		},
	}

	deps, out, errBuf := makeDeps(work, m)
	rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps)
	if rc != 0 {
		t.Fatalf("RunSweep rc = %d, stderr=%s", rc, errBuf.String())
	}
	if !m.hasCallPrefix("api --paginate repos/acme/demo/branches") {
		t.Fatalf("expected --paginate branch call")
	}
	call11, ok := m.findCall("issue edit 11 ")
	if !ok {
		t.Fatalf("expected issue edit 11, calls=%+v", m.calls)
	}
	if !strings.Contains(strings.Join(call11.Args, " "), "--remove-assignee bob") {
		t.Fatalf("expected --remove-assignee bob in %v", call11.Args)
	}
	if m.hasCallPrefix("issue edit 10 ") {
		t.Fatalf("issue 10 should not have been expired")
	}
	if len(m.comments) == 0 || !strings.Contains(m.comments[0], "feat/11-stale-branch") {
		t.Fatalf("expected prior WIP branch in comment, got %v", m.comments)
	}
	if !strings.Contains(out.String(), "expired #11") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestSweepUnrelatedChatterDoesNotExtendLease(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{{Name: "feat/12-stale-wip"}}},
		commitDates: map[string]string{"feat/12-stale-wip": "2026-01-10T08:00:00Z"},
		issues: []Issue{{
			Number:    12,
			Title:     "fix: unrelated chatter must not extend lease",
			Assignees: []User{{Login: "carol"}},
			Labels:    []Label{{Name: "status:in-progress"}},
			Comments: []Comment{
				{CreatedAt: "2026-01-10T08:50:00Z", Body: "Claimed-By: @carol\nBranch: feat/12-stale-wip"},
				{CreatedAt: "2026-01-10T11:50:00Z", Body: "Just checking in — any blockers here?"},
			},
		}},
	}

	deps, _, errBuf := makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("rc = %d, err=%s", rc, errBuf.String())
	}
	call12, ok := m.findCall("issue edit 12 ")
	if !ok || !strings.Contains(strings.Join(call12.Args, " "), "--remove-assignee carol") {
		t.Fatalf("expected issue 12 expiration removing carol, calls=%+v", m.calls)
	}
}

func TestSweepTTLBoundariesAndDryRun(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{}},
		issues: []Issue{
			{Number: 14, Assignees: []User{{Login: "dev1"}}, Labels: []Label{{Name: "status:in-progress"}}, Comments: []Comment{{CreatedAt: "2026-01-10T09:01:00Z", Body: "Claimed-By: @dev1"}}},
			{Number: 15, Assignees: []User{{Login: "dev2"}}, Labels: []Label{{Name: "status:in-progress"}}, Comments: []Comment{{CreatedAt: "2026-01-10T08:59:00Z", Body: "Claimed-By: @dev2"}}},
			{Number: 16, Assignees: []User{{Login: "dev3"}}, Labels: []Label{{Name: "status:paused-quota"}}, Comments: []Comment{{CreatedAt: "2026-01-10T06:01:00Z", Body: "Status: status:paused-quota"}}},
			{Number: 17, Assignees: []User{{Login: "dev4"}}, Labels: []Label{{Name: "status:paused-quota"}}, Comments: []Comment{{CreatedAt: "2026-01-10T05:59:00Z", Body: "Status: status:paused-quota"}}},
		},
	}

	// Dry-run makes zero mutations.
	deps, out, errBuf := makeDeps(work, m)
	if rc := RunSweep([]string{"--dry-run", "--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("dry-run rc=%d err=%s", rc, errBuf.String())
	}
	if m.hasCallPrefix("issue edit ") || m.hasCallPrefix("issue comment ") {
		t.Fatalf("dry-run mutated GitHub: %+v", m.calls)
	}
	if !strings.Contains(out.String(), "would expire #15") || !strings.Contains(out.String(), "would expire #17") {
		t.Fatalf("dry-run output unexpected: %s", out.String())
	}

	// Real sweep enforces 3h / 6h boundaries.
	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("sweep rc=%d err=%s", rc, errBuf.String())
	}
	if m.hasCallPrefix("issue edit 14 ") || m.hasCallPrefix("issue edit 16 ") {
		t.Fatalf("active issues 14/16 should not expire")
	}
	if !m.hasCallPrefix("issue edit 15 ") || !m.hasCallPrefix("issue edit 17 ") {
		t.Fatalf("expired issues 15/17 should expire")
	}

	// Custom TTL from .slophound.json overrides defaults.
	if err := os.WriteFile(filepath.Join(work, ".slophound.json"), []byte(`{"version":1,"lease_ttl_hours":1,"quota_pause_ttl_hours":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("custom TTL sweep rc=%d err=%s", rc, errBuf.String())
	}
	if !m.hasCallPrefix("issue edit 14 ") || !m.hasCallPrefix("issue edit 16 ") {
		t.Fatalf("expected #14 and #16 to expire with 1h/2h custom TTL")
	}
}

func TestSweepUnassignedEncodedBranchAndEmptyActive(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)

	// Unassigned stale issue with branch must NOT pass --remove-assignee.
	m1 := &mockRunner{
		branchPages: [][]apiBranch{{{Name: "feat/99-orphan"}}},
		commitDates: map[string]string{"feat/99-orphan": "2026-01-10T07:00:00Z"},
		issues: []Issue{{
			Number:   99,
			Labels:   []Label{{Name: "status:in-progress"}},
			Comments: []Comment{{CreatedAt: "2026-01-10T07:00:00Z", Body: "Claimed-By: @ghost"}},
		}},
	}
	deps, _, _ := makeDeps(work, m1)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	c99, ok := m1.findCall("issue edit 99 ")
	if !ok {
		t.Fatalf("expected issue edit 99")
	}
	if strings.Contains(strings.Join(c99.Args, " "), "--remove-assignee") {
		t.Fatalf("unexpected --remove-assignee on unassigned issue: %v", c99.Args)
	}
	if !strings.Contains(m1.comments[0], "feat/99-orphan") {
		t.Fatalf("expected feat/99-orphan in comment")
	}

	// Special characters in branch name are percent-encoded for commits API.
	bname := "feat/88-bug#1?x%20y"
	m2 := &mockRunner{
		branchPages: [][]apiBranch{{{Name: bname}}},
		commitDates: map[string]string{bname: "2026-01-10T11:30:00Z"},
		issues: []Issue{{
			Number:    88,
			Assignees: []User{{Login: "dana"}},
			Labels:    []Label{{Name: "status:in-progress"}},
			Comments:  []Comment{{CreatedAt: "2026-01-10T07:00:00Z", Body: "Claimed-By: @dana"}},
		}},
	}
	deps2, _, _ := makeDeps(work, m2)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps2); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if !m2.hasCallPrefix("api repos/acme/demo/commits/feat/88-bug%231%3Fx%2520y") {
		t.Fatalf("expected encoded commit lookup, got calls=%+v", m2.calls)
	}
	if m2.hasCallPrefix("issue edit 88 ") {
		t.Fatalf("issue 88 should remain active")
	}

	// Empty active issues skips branch pagination.
	m3 := &mockRunner{branchPages: [][]apiBranch{{{Name: "main"}}}}
	deps3, _, _ := makeDeps(work, m3)
	if rc := RunSweep([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps3); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if m3.hasCallPrefix("api --paginate") {
		t.Fatalf("should skip branch pagination when no active issues exist")
	}
}

func TestClaimConflictsHappyPathTruncationResumeAndGitAbort(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{}},
		issues: []Issue{
			{Number: 20, Title: "feat: Add OAuth2 & PKCE Support $(whoami) `id`!", Labels: []Label{{Name: "status:ready"}}},
			{Number: 21, Title: "feat: Already Assigned", Assignees: []User{{Login: "other-user"}}, Labels: []Label{{Name: "status:ready"}}},
			{Number: 22, Title: "feat: Wrong Label", Labels: []Label{{Name: "status:in-progress"}}, Comments: []Comment{{CreatedAt: "2026-01-10T11:50:00Z", Body: "Claimed-By: @someone"}}},
			{Number: 23, Title: "feat: Extremely Long Issue Title That Definitely Exceeds Sixty Characters In Total Length When Converted To Branch Name", Labels: []Label{{Name: "status:ready"}}},
		},
	}

	// Assigned conflict -> exit 1, zero mutations.
	deps, _, errBuf := makeDeps(work, m)
	if rc := RunClaim([]string{"21", "--repo", "acme/demo", "--no-sweep"}, deps); rc != 1 || !strings.Contains(errBuf.String(), "already assigned") {
		t.Fatalf("rc=%d err=%s", rc, errBuf.String())
	}
	if m.hasCallPrefix("issue edit ") || m.hasCallPrefix("issue comment ") {
		t.Fatalf("unexpected mutation on assigned conflict")
	}

	// Non-ready conflict -> exit 1, zero mutations.
	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunClaim([]string{"22", "--repo", "acme/demo", "--no-sweep"}, deps); rc != 1 || !strings.Contains(errBuf.String(), "status:ready") {
		t.Fatalf("rc=%d err=%s", rc, errBuf.String())
	}
	if m.hasCallPrefix("issue edit ") || m.hasCallPrefix("issue comment ") {
		t.Fatalf("unexpected mutation on non-ready conflict")
	}

	// Invalid type/slug -> exit 2, zero gh calls.
	m.calls = nil
	deps, _, _ = makeDeps(work, m)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--type", "invalid", "--no-sweep"}, deps); rc != 2 {
		t.Fatalf("invalid type rc=%d, want 2", rc)
	}
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--slug", "Bad_Slug!", "--no-sweep"}, deps); rc != 2 {
		t.Fatalf("invalid slug rc=%d, want 2", rc)
	}
	if len(m.calls) != 0 {
		t.Fatalf("expected zero gh calls on usage validation error, got %+v", m.calls)
	}

	// Git fetch failure before gh issue edit -> zero GitHub mutations.
	m.calls = nil
	deps, _, _ = makeDeps(work, m)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--base", "nonexistent-base", "--no-sweep"}, deps); rc != 1 {
		t.Fatalf("nonexistent base rc=%d, want 1", rc)
	}
	if m.hasCallPrefix("issue edit ") || m.hasCallPrefix("issue comment ") {
		t.Fatalf("expected zero GitHub mutations when git fetch fails")
	}

	// Happy path with shell metacharacters in title (inert, no eval).
	m.calls = nil
	m.comments = nil
	deps, out, errBuf := makeDeps(work, m)
	if rc := RunClaim([]string{"20", "--repo", "acme/demo", "--agent", "test-bot", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("happy claim rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	curBranch := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD")
	if curBranch != "feat/20-add-oauth2-pkce-support-whoami-id" {
		t.Fatalf("branch = %q", curBranch)
	}
	if !m.hasCallPrefix("issue list ") || !m.hasCallPrefix("issue edit 20 ") {
		t.Fatalf("expected sweep + issue edit 20, calls=%+v", m.calls)
	}
	if len(m.comments) == 0 || !strings.Contains(m.comments[0], "Claimed-By: @mock-agent (test-bot)") || !strings.Contains(m.comments[0], "Lease-Expires: 2026-01-10T15:00:00Z") {
		t.Fatalf("unexpected claim comment: %v", m.comments)
	}

	// Long title truncation <= 60 chars and no trailing dash.
	runGitTest(t, work, "checkout", "-q", "main")
	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunClaim([]string{"23", "--repo", "acme/demo", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("long claim rc=%d err=%s", rc, errBuf.String())
	}
	curBranch23 := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD")
	if len(curBranch23) > 60 || strings.HasSuffix(curBranch23, "-") || !IsValidBranchName(curBranch23) {
		t.Fatalf("invalid truncated branch %q (len=%d)", curBranch23, len(curBranch23))
	}

	// --resume checks out existing remote WIP branch.
	runGitTest(t, work, "checkout", "-q", "-b", "feat/23-resume-test", "main")
	if err := os.WriteFile(filepath.Join(work, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, work, "add", "wip.txt")
	runGitTest(t, work, "commit", "-q", "-m", "wip: checkpoint")
	runGitTest(t, work, "push", "-q", "-u", "origin", "feat/23-resume-test")
	runGitTest(t, work, "checkout", "-q", "main")
	runGitTest(t, work, "branch", "-D", "-q", "feat/23-resume-test")
	delete(m.apiComments, 23)

	deps, _, errBuf = makeDeps(work, m)
	if rc := RunClaim([]string{"23", "--repo", "acme/demo", "--slug", "resume-test", "--resume", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("resume rc=%d err=%s", rc, errBuf.String())
	}
	if cur := runGitTest(t, work, "rev-parse", "--abbrev-ref", "HEAD"); cur != "feat/23-resume-test" {
		t.Fatalf("expected feat/23-resume-test, got %q", cur)
	}
	if _, err := os.Stat(filepath.Join(work, "wip.txt")); err != nil {
		t.Fatalf("expected wip.txt on resumed branch: %v", err)
	}
}

func TestPingPauseAndOriginAutoResolve(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{}

	// Ping with -- and leading-dash note.
	deps, _, errBuf := makeDeps(work, m)
	if rc := RunPing([]string{"20", "--repo", "acme/demo", "--", "--flag-like", "investigating", "race"}, deps); rc != 0 {
		t.Fatalf("ping rc=%d err=%s", rc, errBuf.String())
	}
	if len(m.comments) != 1 || !strings.Contains(m.comments[0], "/ping — active: --flag-like investigating race") {
		t.Fatalf("unexpected ping comment: %v", m.comments)
	}

	// Pause happy path & missing flags.
	m.calls = nil
	m.comments = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunPause([]string{
		"20", "--repo", "acme/demo", "--pr", "42",
		"--completed", "block 1 done",
		"--next", "finish block 2",
		"--verification", "tests 5/5",
		"--now", "2026-01-10T12:00:00Z",
	}, deps); rc != 0 {
		t.Fatalf("pause rc=%d err=%s", rc, errBuf.String())
	}
	if !m.hasCallPrefix("issue edit 20 --repo acme/demo --remove-label status:in-progress --add-label status:paused-quota") {
		t.Fatalf("expected pause label swap, calls=%+v", m.calls)
	}
	if len(m.comments) == 0 || !strings.Contains(m.comments[0], "hold extended +6h to 2026-01-10T18:00:00Z") || !strings.Contains(m.comments[0], "main (#42)") {
		t.Fatalf("unexpected pause comment: %v", m.comments)
	}

	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunPause([]string{"20", "--repo", "acme/demo", "--completed", "only one"}, deps); rc != 2 {
		t.Fatalf("expected rc=2 on missing pause flags, got %d", rc)
	}
	if m.hasCallPrefix("issue edit ") {
		t.Fatalf("unexpected mutation on invalid pause args")
	}

	// Auto-detect owner/repo from HTTPS and SSH origin remotes.
	httpsRepo := filepath.Join(t.TempDir(), "https")
	sshRepo := filepath.Join(t.TempDir(), "ssh")
	for _, p := range []string{httpsRepo, sshRepo} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, p, "init", "-q")
	}
	runGitTest(t, httpsRepo, "remote", "add", "origin", "https://github.com/acme/widget-https.git")
	runGitTest(t, sshRepo, "remote", "add", "origin", "git@github.com:acme/widget-ssh.git")

	m.calls = nil
	d1, _, _ := makeDeps(httpsRepo, m)
	d2, _, _ := makeDeps(sshRepo, m)
	if rc := RunPing([]string{"77", "--", "auto", "https"}, d1); rc != 0 {
		t.Fatalf("https auto ping rc=%d", rc)
	}
	if rc := RunPing([]string{"78", "--", "auto", "ssh"}, d2); rc != 0 {
		t.Fatalf("ssh auto ping rc=%d", rc)
	}
	if !m.hasCallPrefix("issue comment 77 --repo acme/widget-https") || !m.hasCallPrefix("issue comment 78 --repo acme/widget-ssh") {
		t.Fatalf("expected auto-resolved repo calls, got %+v", m.calls)
	}
}

func TestStatusTextAndJSON(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{{Name: "feat/16-go-cli"}}},
		commitDates: map[string]string{"feat/16-go-cli": "2026-01-10T11:15:00Z"},
		issues: []Issue{
			{
				Number:    16,
				Title:     "feat: active go cli",
				Assignees: []User{{Login: "alice"}},
				Labels:    []Label{{Name: "status:in-progress"}},
				Comments:  []Comment{{CreatedAt: "2026-01-10T10:00:00Z", Body: "Claimed-By: @alice\nBranch: feat/16-go-cli"}},
			},
			{
				Number:    17,
				Title:     "feat: expired paused issue",
				Assignees: []User{{Login: "bob"}},
				Labels:    []Label{{Name: "status:paused-quota"}},
				Comments:  []Comment{{CreatedAt: "2026-01-10T04:00:00Z", Body: "Status: status:paused-quota"}},
			},
			{
				Number: 18,
				Title:  "feat: ready slice",
				Labels: []Label{{Name: "status:ready"}},
			},
			{
				Number: 19,
				Title:  "feat: escalated after 3 rounds",
				Labels: []Label{{Name: "status:blocked-human"}},
			},
		},
		prs: []ghPR{
			{
				Number:      45,
				Title:       "feat(cli): full go port",
				Author:      User{Login: "alice"},
				HeadRefName: "feat/16-go-cli",
				Labels:      []Label{{Name: "status:needs-review"}},
				URL:         "https://github.com/acme/demo/pull/45",
			},
			{
				Number:      46,
				Title:       "chore: unrelated draft",
				Author:      User{Login: "dave"},
				HeadRefName: "chore/draft",
				Labels:      []Label{{Name: "status:in-progress"}},
				IsDraft:     true,
			},
			{
				Number:      47,
				Title:       "fix: stalled pr",
				Author:      User{Login: "erin"},
				HeadRefName: "fix/19-stalled",
				Labels:      []Label{{Name: "status:blocked-human"}},
				URL:         "https://github.com/acme/demo/pull/47",
			},
		},
	}

	deps, out, errBuf := makeDeps(work, m)
	if rc := RunStatus([]string{"--repo", "acme/demo", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("status text rc=%d err=%s", rc, errBuf.String())
	}
	issueListCalls := 0
	for _, c := range m.calls {
		if len(c.Args) >= 2 && c.Args[0] == "issue" && c.Args[1] == "list" {
			issueListCalls++
			joined := strings.Join(c.Args, " ")
			if !strings.Contains(joined, "--state open") || !strings.Contains(joined, "--limit 200") || strings.Contains(joined, "--label") {
				t.Fatalf("expected single open issue list call without --label, got: %s", joined)
			}
		}
	}
	if issueListCalls != 1 {
		t.Fatalf("expected exactly 1 gh issue list call in RunStatus, got %d (%+v)", issueListCalls, m.calls)
	}
	text := out.String()
	for _, want := range []string{"#16", "status:in-progress", "2h15m left", "#17", "EXPIRED", "#18", "status:ready", "#19", "status:blocked-human", "#45", "status:needs-review", "#47", "@alice"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status text missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "#46") {
		t.Fatalf("status should only list PRs awaiting/in review queue, got:\n%s", text)
	}

	m.calls = nil
	depsJSON, outJSON, errJSON := makeDeps(work, m)
	if rc := RunStatus([]string{"--repo", "acme/demo", "--format", "json", "--now", "2026-01-10T12:00:00Z"}, depsJSON); rc != 0 {
		t.Fatalf("status json rc=%d err=%s", rc, errJSON.String())
	}
	var rep StatusReport
	if err := json.Unmarshal(outJSON.Bytes(), &rep); err != nil {
		t.Fatalf("invalid status JSON: %v\n%s", err, outJSON.String())
	}
	if len(rep.Issues) != 4 || len(rep.PullRequests) != 2 || rep.PullRequests[0].Number != 45 || rep.PullRequests[1].Status != "status:blocked-human" {
		t.Fatalf("unexpected status report: %+v", rep)
	}
	if rep.Issues[0].Expired || !rep.Issues[1].Expired {
		t.Fatalf("unexpected expiry state: %+v", rep.Issues)
	}
}

func TestStatusSingleQueryPriorityPartitioningAndDedup(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		branchPages: [][]apiBranch{{{Name: "feat/10-multi"}}},
		commitDates: map[string]string{"feat/10-multi": "2026-01-10T11:30:00Z"},
		issues: []Issue{
			{
				Number:    10,
				Title:     "feat: multi-label highest priority wins",
				Assignees: []User{{Login: "alice"}},
				Labels:    []Label{{Name: "status:ready"}, {Name: "status:in-progress"}},
				Comments:  []Comment{{CreatedAt: "2026-01-10T11:00:00Z", Body: "Claimed-By: @alice"}},
			},
			{
				Number: 11,
				Title:  "chore: no status label",
				Labels: []Label{{Name: "bug"}},
			},
			{
				Number: 12,
				Title:  "feat: ready slice",
				Labels: []Label{{Name: "status:ready"}},
			},
		},
	}

	deps, out, errBuf := makeDeps(work, m)
	if rc := RunStatus([]string{"--repo", "acme/demo", "--format", "json", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("status rc=%d err=%s", rc, errBuf.String())
	}
	issueListCalls := 0
	for _, c := range m.calls {
		if len(c.Args) >= 2 && c.Args[0] == "issue" && c.Args[1] == "list" {
			issueListCalls++
			joined := strings.Join(c.Args, " ")
			if !strings.Contains(joined, "--state open") || !strings.Contains(joined, "--limit 200") || !strings.Contains(joined, "--json number,title,body,url,labels,assignees,updatedAt,comments") {
				t.Fatalf("unexpected issue list args: %s", joined)
			}
		}
	}
	if issueListCalls != 1 {
		t.Fatalf("expected 1 gh issue list call, got %d", issueListCalls)
	}

	var rep StatusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal status JSON: %v", err)
	}
	if len(rep.Issues) != 2 {
		t.Fatalf("expected 2 status issues (#10 and #12, excluding unlabeled #11), got %+v", rep.Issues)
	}
	if rep.Issues[0].Number != 10 || rep.Issues[0].Status != "status:in-progress" || rep.Issues[0].Expired {
		t.Fatalf("expected #10 in status:in-progress with fresh TTL, got %+v", rep.Issues[0])
	}
	if rep.Issues[1].Number != 12 || rep.Issues[1].Status != "status:ready" {
		t.Fatalf("expected #12 in status:ready, got %+v", rep.Issues[1])
	}
}

func TestExecRunnerWithTempFakeGHBinary(t *testing.T) {
	// Compile a tiny cross-platform fake `gh` binary so ExecRunner is tested end-to-end without shell scripts.
	binDir := t.TempDir()
	srcDir := t.TempDir()
	ghBinName := "gh"
	if runtime.GOOS == "windows" {
		ghBinName = "gh.exe"
	}
	ghBinPath := filepath.Join(binDir, ghBinName)
	logFile := filepath.Join(binDir, "gh.log")

	fakeGH := `package main
import (
	"io"
	"os"
	"strings"
)
func main() {
	stdin, _ := io.ReadAll(os.Stdin)
	_ = os.WriteFile(os.Getenv("FAKE_GH_LOG"), []byte(strings.Join(os.Args[1:], " ")+"\n"+string(stdin)), 0o644)
}
`
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(fakeGH), 0o644); err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-o", ghBinPath, srcFile)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake gh: %v\n%s", err, string(out))
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_GH_LOG", logFile)

	var out, errBuf bytes.Buffer
	deps := Deps{
		Runner:  ExecRunner{},
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: binDir,
	}
	if rc := RunPing([]string{"42", "--repo", "acme/demo", "--", "real exec"}, deps); rc != 0 {
		t.Fatalf("RunPing with ExecRunner rc=%d err=%s", rc, errBuf.String())
	}
	logged, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logged), "issue comment 42 --repo acme/demo --body-file -") || !strings.Contains(string(logged), "/ping — active: real exec") {
		t.Fatalf("unexpected fake gh log: %s", string(logged))
	}
}
