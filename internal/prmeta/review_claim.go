package prmeta

import (
	"fmt"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

// ReviewLeaseTTL is the 1-hour TTL for review lease claims.
const ReviewLeaseTTL = time.Hour

// ReviewCASOptions returns the CAS resolution rules for PR review lease claims.
func ReviewCASOptions() board.CASResolveOptions {
	return board.CASResolveOptions{
		ClaimPrefix:   "Review-Claimed-By:",
		NoncePrefix:   "Review-Nonce:",
		ExpiresPrefix: "Review-Lease-Expires:",
		ReleaseMarkers: []string{
			"Review lease expired",
			"Lease expired",
			"Review released",
			"## Independent AI PR Review",
		},
		CheckExpiry: true,
		DefaultTTL:  ReviewLeaseTTL,
	}
}

// AcquireReviewCASClaim posts a 1-hour Review-Claimed-By + Review-Nonce comment on prNum,
// resolves lowest comment.id among active claims in the current epoch, and deletes its own
// comment immediately if another reviewer won the race.
func AcquireReviewCASClaim(
	deps board.Deps,
	repo string,
	prNum int,
	reviewer, agentName string,
	now time.Time,
) (board.APIComment, error) {
	nonce, err := board.GenerateNonceHex()
	if err != nil {
		return board.APIComment{}, err
	}
	if strings.TrimSpace(agentName) == "" {
		agentName = "slophound"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	leaseExpires := now.UTC().Add(ReviewLeaseTTL).Format(time.RFC3339)
	body := fmt.Sprintf(
		"Review-Claimed-By: @%s (%s)\nReview-Nonce: %s\nReview-Lease-Expires: %s",
		reviewer, agentName, nonce, leaseExpires,
	)

	posted, err := board.PostIssueCommentREST(deps, repo, prNum, body)
	if err != nil {
		return board.APIComment{}, err
	}

	comments, err := board.FetchIssueCommentsPaginated(deps, repo, prNum)
	if err != nil {
		if delErr := board.DeleteIssueCommentREST(deps, repo, posted.ID); delErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound review-pack: warning: failed to delete comment %d after fetch error: %v\n", posted.ID, delErr)
		}
		return board.APIComment{}, err
	}

	winner, found := board.ResolveCASWinner(comments, now, ReviewCASOptions())
	if !found || winner.CommentID != posted.ID || winner.Nonce != nonce {
		if delErr := board.DeleteIssueCommentREST(deps, repo, posted.ID); delErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound review-pack: warning: failed to delete losing review claim comment %d: %v\n", posted.ID, delErr)
		}
		raceErr := &board.ClaimRaceLostError{
			Number:      prNum,
			MyCommentID: posted.ID,
		}
		if found {
			raceErr.WinnerCommentID = winner.CommentID
			raceErr.WinnerBy = winner.ClaimedBy
		}
		return board.APIComment{}, raceErr
	}
	return posted, nil
}

// hasActiveReviewLease reports whether prComments contain an active, unreleased
// Review-Claimed-By lease that has not been superseded by a subsequent PR review.
func hasActiveReviewLease(comments []gateComment, reviews []gateReview, now time.Time) bool {
	if len(comments) == 0 {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	apiComments := make([]board.APIComment, 0, len(comments))
	createdByID := make(map[int64]string, len(comments))
	for i, c := range comments {
		id := int64(i + 1)
		apiComments = append(apiComments, board.APIComment{
			ID:        id,
			Body:      c.Body,
			CreatedAt: c.CreatedAt,
			User:      c.Author,
		})
		createdByID[id] = c.CreatedAt
	}
	winner, found := board.ResolveCASWinner(apiComments, now, ReviewCASOptions())
	if !found {
		return false
	}
	claimTime, claimErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(createdByID[winner.CommentID]))
	if claimErr == nil {
		for _, r := range reviews {
			if !reviewHeadingRe.MatchString(r.Body) {
				continue
			}
			if subTime, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(r.SubmittedAt)); err == nil {
				if !subTime.Before(claimTime) {
					return false
				}
			}
		}
	}
	return true
}
