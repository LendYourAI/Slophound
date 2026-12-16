package prmeta

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

type mockReviewCASRunner struct {
	mu              sync.Mutex
	pr              reviewPR
	currentUser     string
	diff            string
	apiComments     map[int][]board.APIComment
	nextCommentID   int64
	deletedComments []int64
	calls           [][]string
}

func (m *mockReviewCASRunner) Run(_ string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name != "gh" {
		return nil, []byte("unexpected binary"), errors.New("unexpected binary")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, append([]string(nil), args...))

	if len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
		b, _ := json.Marshal(m.pr)
		return b, nil, nil
	}
	if len(args) >= 2 && args[0] == "pr" && args[1] == "diff" {
		return []byte(m.diff), nil, nil
	}
	if len(args) >= 2 && args[0] == "api" {
		method := "GET"
		endpoint := ""
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "-X", "--method":
				if i+1 < len(args) {
					method = strings.ToUpper(args[i+1])
					i++
				}
			case "--input", "--jq":
				if i+1 < len(args) {
					i++
				}
			default:
				if !strings.HasPrefix(args[i], "-") {
					endpoint = args[i]
				}
			}
		}

		if endpoint == "user" {
			return []byte(m.currentUser + "\n"), nil, nil
		}

		if method == "DELETE" {
			if idx := strings.Index(endpoint, "/issues/comments/"); idx >= 0 {
				cid, err := strconv.ParseInt(endpoint[idx+len("/issues/comments/"):], 10, 64)
				if err != nil {
					return nil, []byte("bad id"), err
				}
				m.deletedComments = append(m.deletedComments, cid)
				for num, list := range m.apiComments {
					filtered := list[:0]
					for _, c := range list {
						if c.ID != cid {
							filtered = append(filtered, c)
						}
					}
					m.apiComments[num] = filtered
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
				prNum, err := strconv.Atoi(parts[4])
				if err == nil {
					if method == "POST" {
						var payload struct {
							Body string `json:"body"`
						}
						if err := json.Unmarshal(stdin, &payload); err != nil {
							return nil, []byte(err.Error()), err
						}
						if m.nextCommentID < 2000 {
							m.nextCommentID = 2000
						}
						m.nextCommentID++
						if m.apiComments == nil {
							m.apiComments = make(map[int][]board.APIComment)
						}
						c := board.APIComment{
							ID:   m.nextCommentID,
							Body: payload.Body,
							User: board.User{Login: m.currentUser},
						}
						m.apiComments[prNum] = append(m.apiComments[prNum], c)
						b, _ := json.Marshal(c)
						return b, nil, nil
					}
					vals, _ := url.ParseQuery(queryStr)
					page := 1
					if p, pErr := strconv.Atoi(vals.Get("page")); pErr == nil && p > 0 {
						page = p
					}
					all := m.apiComments[prNum]
					start := (page - 1) * 100
					if start >= len(all) {
						return []byte("[]"), nil, nil
					}
					end := start + 100
					if end > len(all) {
						end = len(all)
					}
					b, _ := json.Marshal(all[start:end])
					return b, nil, nil
				}
			}
		}
	}
	return nil, []byte("unsupported gh call"), errors.New("unsupported")
}

func TestReviewPackClaimCASWinLossExpiryAndSelfReview(t *testing.T) {
	basePR := reviewPR{
		Number:      45,
		Title:       "feat: add review claim CAS",
		Body:        validPRBody,
		Author:      board.User{Login: "author"},
		BaseRefName: "main",
		HeadRefName: "feat/45-review-claim",
		HeadRefOid:  "deadbeef",
		URL:         "https://github.com/acme/demo/pull/45",
	}

	// 1. Happy path: wins CAS, posts 1h Review-Claimed-By + Review-Nonce, emits dossier.
	mWin := &mockReviewCASRunner{
		pr:          basePR,
		currentUser: "reviewer-a",
		diff:        "diff --git a/a.go b/a.go\n",
	}
	var out, errBuf bytes.Buffer
	rc := RunReviewPack([]string{
		"45", "--repo", "acme/demo", "--claim", "--agent", "rev-bot", "--now", "2026-01-10T12:00:00Z",
	}, board.Deps{
		Runner:  mWin,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 0 {
		t.Fatalf("review-pack --claim win rc=%d err=%s", rc, errBuf.String())
	}
	if len(mWin.apiComments[45]) != 1 {
		t.Fatalf("expected 1 review claim comment, got %+v", mWin.apiComments[45])
	}
	body := mWin.apiComments[45][0].Body
	if !strings.Contains(body, "Review-Claimed-By: @reviewer-a (rev-bot)") ||
		!strings.Contains(body, "Review-Nonce: ") ||
		!strings.Contains(body, "Review-Lease-Expires: 2026-01-10T13:00:00Z") {
		t.Fatalf("unexpected review claim body:\n%s", body)
	}
	if !strings.Contains(out.String(), "Independent PR Review Dossier") {
		t.Fatalf("expected dossier output on stdout, got %s", out.String())
	}

	// 2. Race loss: earlier active Review-Claimed-By at lower ID -> deletes own comment, exits 1, empty stdout.
	mLoss := &mockReviewCASRunner{
		pr:          basePR,
		currentUser: "reviewer-b",
		diff:        "diff --git a/a.go b/a.go\n",
		apiComments: map[int][]board.APIComment{
			45: {{
				ID:   900,
				Body: "Review-Claimed-By: @reviewer-a (rev-bot)\nReview-Nonce: 00112233445566778899aabbccddeeff\nReview-Lease-Expires: 2026-01-10T12:55:00Z",
			}},
		},
	}
	out.Reset()
	errBuf.Reset()
	rc = RunReviewPack([]string{
		"45", "--repo", "acme/demo", "--claim", "--agent", "rev-b", "--now", "2026-01-10T12:00:00Z",
	}, board.Deps{
		Runner:  mLoss,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 1 || !strings.Contains(errBuf.String(), "lost CAS claim race") {
		t.Fatalf("expected review CAS race loss exit 1, got rc=%d stderr=%s", rc, errBuf.String())
	}
	if len(mLoss.deletedComments) != 1 || mLoss.deletedComments[0] != 2001 {
		t.Fatalf("expected losing review comment 2001 to be deleted, got %v", mLoss.deletedComments)
	}
	if len(mLoss.apiComments[45]) != 1 || mLoss.apiComments[45][0].ID != 900 {
		t.Fatalf("expected only winner comment 900 remaining, got %+v", mLoss.apiComments[45])
	}
	if out.Len() != 0 {
		t.Fatalf("losing reviewer must not emit dossier, got %s", out.String())
	}

	// 3. Expired 1h review lease does not block a new reviewer.
	mExpired := &mockReviewCASRunner{
		pr:          basePR,
		currentUser: "reviewer-c",
		diff:        "diff --git a/a.go b/a.go\n",
		apiComments: map[int][]board.APIComment{
			45: {{
				ID:   900,
				Body: "Review-Claimed-By: @reviewer-a (rev-bot)\nReview-Nonce: 00112233445566778899aabbccddeeff\nReview-Lease-Expires: 2026-01-10T10:30:00Z",
			}},
		},
	}
	out.Reset()
	errBuf.Reset()
	rc = RunReviewPack([]string{
		"45", "--repo", "acme/demo", "--claim", "--now", "2026-01-10T12:00:00Z",
	}, board.Deps{
		Runner:  mExpired,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
		Now:     func() time.Time { return time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC) },
	})
	if rc != 0 {
		t.Fatalf("expected expired 1h lease not to block newcomer, rc=%d err=%s", rc, errBuf.String())
	}

	// 4. Self-review block fires BEFORE posting any review claim comment.
	mSelf := &mockReviewCASRunner{
		pr:          basePR,
		currentUser: "author",
	}
	out.Reset()
	errBuf.Reset()
	rc = RunReviewPack([]string{"45", "--repo", "acme/demo", "--claim"}, board.Deps{
		Runner:  mSelf,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: t.TempDir(),
	})
	if rc != 1 || !strings.Contains(errBuf.String(), "self-review blocked") {
		t.Fatalf("expected self-review block, got rc=%d err=%s", rc, errBuf.String())
	}
	if len(mSelf.apiComments[45]) != 0 {
		t.Fatalf("self-review block must fire before posting review claim comment, got %+v", mSelf.apiComments[45])
	}

	// 5. Submitted review or "Review released" comment after an active Review-Claimed-By ends the CAS epoch immediately.
	for _, tc := range []struct {
		name          string
		releaseMarker string
	}{
		{
			name:          "submitted_review_comment_ends_epoch",
			releaseMarker: "## Independent AI PR Review (Round 1)\n\n**Verdict:** `REQUEST_CHANGES`\n**Checked Head:** `deadbeef`",
		},
		{
			name:          "explicit_review_released_ends_epoch",
			releaseMarker: "Review released — submitted REQUEST_CHANGES for deadbeef",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mEpoch := &mockReviewCASRunner{
				pr:          basePR,
				currentUser: "reviewer-round2",
				diff:        "diff --git a/a.go b/a.go\n",
				apiComments: map[int][]board.APIComment{
					45: {
						{
							ID:   900,
							Body: "Review-Claimed-By: @reviewer-a (rev-bot)\nReview-Nonce: 00112233445566778899aabbccddeeff\nReview-Lease-Expires: 2026-01-10T12:55:00Z",
						},
						{
							ID:   905,
							Body: tc.releaseMarker,
						},
					},
				},
			}
			var r2Out, r2Err bytes.Buffer
			r2RC := RunReviewPack([]string{
				"45", "--repo", "acme/demo", "--claim", "--agent", "r2-bot", "--now", "2026-01-10T12:05:00Z",
			}, board.Deps{
				Runner:  mEpoch,
				Stdout:  &r2Out,
				Stderr:  &r2Err,
				WorkDir: t.TempDir(),
			})
			if r2RC != 0 {
				t.Fatalf("Round 2 --claim after %s should win immediately without waiting 60m, rc=%d err=%s", tc.name, r2RC, r2Err.String())
			}
			if len(mEpoch.deletedComments) != 0 {
				t.Fatalf("expected Round 2 claim to win without deletion, deleted=%v", mEpoch.deletedComments)
			}
		})
	}
}
