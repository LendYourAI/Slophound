package prmeta

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
)

type recordedGHCall struct {
	args  []string
	stdin string
}

type mockTrackNITsRunner struct {
	prJSON       []byte
	createdURL   string
	calls        []recordedGHCall
	issueErr     error
	prCommentErr error
}

func (m *mockTrackNITsRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" && len(args) >= 3 && args[0] == "remote" {
		return []byte("https://github.com/acme/demo.git\n"), nil, nil
	}
	if name == "gh" {
		m.calls = append(m.calls, recordedGHCall{
			args:  append([]string(nil), args...),
			stdin: string(stdin),
		})
		if len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
			return m.prJSON, nil, nil
		}
		if len(args) >= 2 && args[0] == "issue" && args[1] == "create" {
			if m.issueErr != nil {
				return nil, []byte("create failed"), m.issueErr
			}
			return []byte(m.createdURL + "\n"), nil, nil
		}
		if len(args) >= 2 && args[0] == "issue" && args[1] == "comment" {
			if m.issueErr != nil {
				return nil, []byte("comment failed"), m.issueErr
			}
			return nil, nil, nil
		}
		if len(args) >= 2 && args[0] == "pr" && args[1] == "comment" {
			if m.prCommentErr != nil {
				return nil, []byte("pr comment failed"), m.prCommentErr
			}
			return nil, nil, nil
		}
	}
	return nil, nil, nil
}

func (m *mockTrackNITsRunner) hasMutatingCall() bool {
	for _, c := range m.calls {
		if len(c.args) >= 2 && ((c.args[0] == "issue" && (c.args[1] == "create" || c.args[1] == "comment")) ||
			(c.args[0] == "pr" && c.args[1] == "comment")) {
			return true
		}
	}
	return false
}

func TestRunReviewTrackNITsScenarios(t *testing.T) {
	head := "1111111111111111111111111111111111111111"

	t.Run("zero_untracked_nits_and_already_comment_tracked_noop", func(t *testing.T) {
		cleanPR, _ := json.Marshal(gatePR{
			Number:     12,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[NIT]** (`STYLE`) `a.go:10` — rename (`Tracked-In: #50`)."),
			}},
		})
		runner := &mockTrackNITsRunner{prJSON: cleanPR}
		var out, errBuf bytes.Buffer
		rc := RunReviewTrackNITs([]string{"12", "--repo", "acme/demo"}, board.Deps{Runner: runner, Stdout: &out, Stderr: &errBuf})
		if rc != 0 || !strings.Contains(out.String(), "NO-OP") || runner.hasMutatingCall() {
			t.Fatalf("expected clean NO-OP with zero mutations; rc=%d out=%q err=%q calls=%+v", rc, out.String(), errBuf.String(), runner.calls)
		}

		commentTrackedPR, _ := json.Marshal(gatePR{
			Number:     13,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[NIT]** (`STYLE`) `a.go:10` — rename."),
			}},
			Comments: []gateComment{{
				CreatedAt: "2026-12-03T01:05:00Z",
				Body:      "Tracked-In: #51",
			}},
		})
		runner2 := &mockTrackNITsRunner{prJSON: commentTrackedPR}
		out.Reset()
		errBuf.Reset()
		rc = RunReviewTrackNITs([]string{"13", "--repo", "acme/demo"}, board.Deps{Runner: runner2, Stdout: &out, Stderr: &errBuf})
		if rc != 0 || !strings.Contains(out.String(), "NO-OP") || runner2.hasMutatingCall() {
			t.Fatalf("expected NO-OP when already comment-tracked; rc=%d out=%q", rc, out.String())
		}
	})

	t.Run("dry_run_previews_without_mutating", func(t *testing.T) {
		prPayload, _ := json.Marshal(gatePR{
			Number:     21,
			URL:        "https://github.com/acme/demo/pull/21",
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body: reviewBody(1, "APPROVE", head,
					"1. **[NIT]** (`STYLE`) `a.go:10` — extract helper.\n2. `[MINOR]` (`DOCS`) `b.go:4` — clarify comment."),
			}},
		})
		runner := &mockTrackNITsRunner{prJSON: prPayload}
		var out, errBuf bytes.Buffer
		rc := RunReviewTrackNITs([]string{"21", "--repo", "acme/demo", "--dry-run"}, board.Deps{
			Runner: runner, Stdout: &out, Stderr: &errBuf,
		})
		if rc != 0 || runner.hasMutatingCall() {
			t.Fatalf("dry-run failed or mutated GitHub: rc=%d err=%s calls=%+v", rc, errBuf.String(), runner.calls)
		}
		got := out.String()
		if !strings.Contains(got, "DRY-RUN") || !strings.Contains(got, "Proposed Issue Title:") || !strings.Contains(got, "Tracked-In: #<new-issue>") || !strings.Contains(got, "extract helper") {
			t.Fatalf("unexpected dry-run output:\n%s", got)
		}

		// JSON dry-run with existing --issue.
		out.Reset()
		errBuf.Reset()
		rc = RunReviewTrackNITs([]string{"21", "--repo=acme/demo", "--issue=77", "--dry-run", "--format=json"}, board.Deps{
			Runner: runner, Stdout: &out, Stderr: &errBuf,
		})
		if rc != 0 || runner.hasMutatingCall() {
			t.Fatalf("dry-run json failed: rc=%d err=%s", rc, errBuf.String())
		}
		var res TrackNITsResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if !res.DryRun || res.IssueNumber != 77 || len(res.UntrackedNITs) != 2 || !strings.Contains(res.PRComment, "Tracked-In: #77") {
			t.Fatalf("unexpected json result: %+v", res)
		}
	})

	t.Run("create_issue_and_post_tracked_in_comment", func(t *testing.T) {
		prPayload, _ := json.Marshal(gatePR{
			Number:     33,
			URL:        "https://github.com/acme/demo/pull/33",
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[NIT]** (`STYLE`) `a.go:10` — polish helper."),
			}},
		})
		runner := &mockTrackNITsRunner{
			prJSON:     prPayload,
			createdURL: "https://github.com/acme/demo/issues/104",
		}
		var out, errBuf bytes.Buffer
		rc := RunReviewTrackNITs([]string{"33", "--repo", "acme/demo", "--format", "json"}, board.Deps{
			Runner: runner, Stdout: &out, Stderr: &errBuf,
		})
		if rc != 0 {
			t.Fatalf("rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
		}
		var res TrackNITsResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.IssueNumber != 104 || res.IssueURL != "https://github.com/acme/demo/issues/104" || !strings.Contains(res.PRComment, "Tracked-In: #104") {
			t.Fatalf("unexpected result: %+v", res)
		}
		if len(runner.calls) != 3 {
			t.Fatalf("expected 3 gh calls (pr view, issue create, pr comment), got %d: %+v", len(runner.calls), runner.calls)
		}
		if !strings.Contains(runner.calls[1].stdin, "polish helper") || !strings.Contains(runner.calls[2].stdin, "Tracked-In: #104") {
			t.Fatalf("unexpected stdin payloads: %+v", runner.calls)
		}
	})

	t.Run("append_to_existing_issue_and_post_tracked_in", func(t *testing.T) {
		prPayload, _ := json.Marshal(gatePR{
			Number:     34,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[MINOR]** (`TEST`) `a_test.go:22` — add edge case."),
			}},
		})
		runner := &mockTrackNITsRunner{prJSON: prPayload}
		var out, errBuf bytes.Buffer
		rc := RunReviewTrackNITs([]string{"34", "--repo", "acme/demo", "--issue", "88"}, board.Deps{
			Runner: runner, Stdout: &out, Stderr: &errBuf,
		})
		if rc != 0 || !strings.Contains(out.String(), "issue=#88") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
		}
		if len(runner.calls) != 3 || runner.calls[1].args[0] != "issue" || runner.calls[1].args[1] != "comment" || runner.calls[1].args[2] != "88" {
			t.Fatalf("expected gh issue comment 88, got %+v", runner.calls)
		}
		if !strings.Contains(runner.calls[2].stdin, "Tracked-In: #88") {
			t.Fatalf("expected Tracked-In: #88 on PR comment, got %q", runner.calls[2].stdin)
		}
	})

	t.Run("secret_scan_rejects_before_gh_mutation", func(t *testing.T) {
		fakeSecret := "ghp_" + "1234567890abcdef1234567890abcdef1234"
		prPayload, _ := json.Marshal(gatePR{
			Number:     35,
			HeadRefOid: head,
			Reviews: []gateReview{{
				SubmittedAt: "2026-12-03T01:00:00Z",
				Body:        reviewBody(1, "APPROVE", head, "- **[NIT]** (`SEC`) `a.go:5` — remove leaked token "+fakeSecret),
			}},
		})
		runner := &mockTrackNITsRunner{
			prJSON:     prPayload,
			createdURL: "https://github.com/acme/demo/issues/999",
		}
		var out, errBuf bytes.Buffer
		rc := RunReviewTrackNITs([]string{"35", "--repo", "acme/demo"}, board.Deps{
			Runner: runner, Stdout: &out, Stderr: &errBuf,
		})
		if rc != 1 || !strings.Contains(errBuf.String(), "potential secret detected") || runner.hasMutatingCall() {
			t.Fatalf("expected secret rejection before gh mutation; rc=%d err=%q calls=%+v", rc, errBuf.String(), runner.calls)
		}
	})

	t.Run("cli_arg_validation_and_help", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if rc := RunReviewTrackNITs([]string{"--help"}, board.Deps{Stdout: &out, Stderr: &errBuf}); rc != 0 || !strings.Contains(out.String(), "track-nits") {
			t.Fatalf("--help rc=%d out=%s", rc, out.String())
		}
		for _, badArgs := range [][]string{
			{},
			{"35", "--issue", "0"},
			{"35", "--issue=abc"},
			{"35", "--format", "yaml"},
			{"35", "--unknown"},
			{"other/repo#35", "--repo", "acme/demo"},
		} {
			out.Reset()
			errBuf.Reset()
			if rc := RunReviewTrackNITs(badArgs, board.Deps{Runner: &mockTrackNITsRunner{}, Stdout: &out, Stderr: &errBuf}); rc != 2 {
				t.Fatalf("args=%v rc=%d, want 2 (err=%s)", badArgs, rc, errBuf.String())
			}
		}
	})
}
