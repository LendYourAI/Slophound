package board

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"
)

// ErrClaimRaceLost indicates that another competing agent won the monotonic comment.id CAS race.
var ErrClaimRaceLost = errors.New("claim CAS race lost")

// ClaimRaceLostError describes a lost CAS claim attempt after deleting the losing comment.
type ClaimRaceLostError struct {
	Number          int
	MyCommentID     int64
	WinnerCommentID int64
	WinnerBy        string
}

// Error returns a clear race-loss diagnostic.
func (e *ClaimRaceLostError) Error() string {
	if e.WinnerCommentID > 0 {
		who := e.WinnerBy
		if who == "" {
			who = "another agent"
		}
		return fmt.Sprintf("lost CAS claim race on #%d to %s (comment %d < %d)", e.Number, who, e.WinnerCommentID, e.MyCommentID)
	}
	return fmt.Sprintf("lost CAS claim race on #%d (comment %d)", e.Number, e.MyCommentID)
}

// Unwrap returns ErrClaimRaceLost so callers can match with errors.Is.
func (e *ClaimRaceLostError) Unwrap() error {
	return ErrClaimRaceLost
}

// CASResolveOptions configures epoch boundary detection and claim parsing for comment.id CAS.
type CASResolveOptions struct {
	ClaimPrefix    string
	NoncePrefix    string
	ExpiresPrefix  string
	ReleaseMarkers []string
	CheckExpiry    bool
	DefaultTTL     time.Duration
}

// CASWinner identifies the winning claim comment in the active lease epoch.
type CASWinner struct {
	CommentID int64
	Nonce     string
	ClaimedBy string
}

// IssueCASOptions returns the CAS resolution rules for GitHub issue claims.
func IssueCASOptions() CASResolveOptions {
	return CASResolveOptions{
		ClaimPrefix: "Claimed-By:",
		NoncePrefix: "Claim-Nonce:",
		ReleaseMarkers: []string{
			"Lease expired",
			"Returning to status:ready",
			"Claim released",
			"Released-By:",
		},
	}
}

// GenerateNonceHex returns a 32-character lowercase hex string from 16 crypto/rand bytes.
func GenerateNonceHex() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate crypto/rand nonce: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

// CryptoShuffle shuffles items in-place using crypto/rand Fisher-Yates.
func CryptoShuffle[T any](items []T) error {
	for i := len(items) - 1; i > 0; i-- {
		nBig, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return fmt.Errorf("crypto/rand shuffle: %w", err)
		}
		j := int(nBig.Int64())
		items[i], items[j] = items[j], items[i]
	}
	return nil
}

// PriorityTier returns 0 for critical/high, 1 for normal/default, and 2 for low priority labels.
func PriorityTier(labels []Label) int {
	names := make([]string, 0, len(labels))
	for _, l := range labels {
		names = append(names, l.Name)
	}
	return PriorityTierNames(names)
}

// PriorityTierNames returns 0 for critical/high, 1 for normal/default, and 2 for low priority label names.
func PriorityTierNames(labels []string) int {
	best := 99
	for _, raw := range labels {
		norm := strings.ToLower(strings.TrimSpace(raw))
		switch norm {
		case "critical", "high", "priority:critical", "priority:high", "p0", "p1":
			if 0 < best {
				best = 0
			}
		case "normal", "medium", "priority:normal", "priority:medium", "p2":
			if 1 < best {
				best = 1
			}
		case "low", "priority:low", "p3":
			if 2 < best {
				best = 2
			}
		}
	}
	if best == 99 {
		return 1
	}
	return best
}

// SortAndShuffleByPriority groups issues into critical/high -> normal -> low tiers and shuffles each tier via crypto/rand.
func SortAndShuffleByPriority(issues []Issue) ([]Issue, error) {
	var tiers [3][]Issue
	for _, iss := range issues {
		t := PriorityTier(iss.Labels)
		tiers[t] = append(tiers[t], iss)
	}
	out := make([]Issue, 0, len(issues))
	for idx := 0; idx < 3; idx++ {
		if len(tiers[idx]) > 1 {
			if err := CryptoShuffle(tiers[idx]); err != nil {
				return nil, err
			}
		}
		out = append(out, tiers[idx]...)
	}
	return out, nil
}

// SortAndShuffleLocalByPriority groups local board items into priority tiers and shuffles each tier via crypto/rand.
func SortAndShuffleLocalByPriority(items []LocalBoardItem) ([]LocalBoardItem, error) {
	var tiers [3][]LocalBoardItem
	for _, it := range items {
		t := PriorityTierNames(it.Labels)
		tiers[t] = append(tiers[t], it)
	}
	out := make([]LocalBoardItem, 0, len(items))
	for idx := 0; idx < 3; idx++ {
		if len(tiers[idx]) > 1 {
			if err := CryptoShuffle(tiers[idx]); err != nil {
				return nil, err
			}
		}
		out = append(out, tiers[idx]...)
	}
	return out, nil
}

// ResolveCASWinner finds the lowest numeric comment.id among valid active claim comments in the current lease epoch.
func ResolveCASWinner(comments []APIComment, now time.Time, opts CASResolveOptions) (*CASWinner, bool) {
	if len(comments) == 0 {
		return nil, false
	}
	sorted := make([]APIComment, len(comments))
	copy(sorted, comments)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})

	epochStart := 0
	for i, c := range sorted {
		if hasAnyReleaseMarker(c.Body, opts.ReleaseMarkers) {
			epochStart = i + 1
		}
	}

	for _, c := range sorted[epochStart:] {
		if c.ID <= 0 {
			continue
		}
		claimedBy, nonce, expiresAt, ok := parseCASComment(c.Body, opts)
		if !ok {
			continue
		}
		if opts.CheckExpiry && !now.IsZero() {
			if expiresAt != nil {
				if now.After(*expiresAt) {
					continue
				}
			} else if opts.DefaultTTL > 0 {
				if created, createdOK := parseISO8601(c.CreatedAt); createdOK {
					if now.After(created.Add(opts.DefaultTTL)) {
						continue
					}
				}
			}
		}
		return &CASWinner{
			CommentID: c.ID,
			Nonce:     nonce,
			ClaimedBy: claimedBy,
		}, true
	}
	return nil, false
}

func hasAnyReleaseMarker(body string, markers []string) bool {
	for _, m := range markers {
		if m != "" && strings.Contains(body, m) {
			return true
		}
	}
	return false
}

func parseCASComment(body string, opts CASResolveOptions) (claimedBy, nonce string, expiresAt *time.Time, ok bool) {
	norm := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, ">") {
			continue
		}
		if opts.ClaimPrefix != "" && strings.HasPrefix(line, opts.ClaimPrefix) {
			val := strings.TrimSpace(strings.TrimPrefix(line, opts.ClaimPrefix))
			if val != "" && !strings.HasPrefix(val, "<!--") {
				claimedBy = val
			}
		} else if opts.NoncePrefix != "" && strings.HasPrefix(line, opts.NoncePrefix) {
			val := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, opts.NoncePrefix)))
			if val != "" {
				nonce = val
			}
		} else if opts.ExpiresPrefix != "" && strings.HasPrefix(line, opts.ExpiresPrefix) {
			val := strings.TrimSpace(strings.TrimPrefix(line, opts.ExpiresPrefix))
			if dt, dtOK := parseISO8601(val); dtOK {
				expiresAt = &dt
			}
		}
	}
	if claimedBy == "" {
		return "", "", nil, false
	}
	return claimedBy, nonce, expiresAt, true
}

// AcquireIssueCASClaim posts a Claim-Nonce comment first, checks paginated comments in the active epoch,
// and deletes its own comment if another claim holds a lower comment.id.
func AcquireIssueCASClaim(
	deps Deps,
	repo string,
	issueNum int,
	ghLogin, agentName, branchName, leaseExpires string,
	now time.Time,
) (APIComment, error) {
	nonce, err := GenerateNonceHex()
	if err != nil {
		return APIComment{}, err
	}
	body := fmt.Sprintf(
		"Claimed-By: @%s (%s)\nClaim-Nonce: %s\nBranch: %s\nLease-Expires: %s",
		ghLogin, agentName, nonce, branchName, leaseExpires,
	)
	posted, err := PostIssueCommentREST(deps, repo, issueNum, body)
	if err != nil {
		return APIComment{}, err
	}

	comments, err := FetchIssueCommentsPaginated(deps, repo, issueNum)
	if err != nil {
		if delErr := DeleteIssueCommentREST(deps, repo, posted.ID); delErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: warning: failed to delete comment %d after fetch error: %v\n", posted.ID, delErr)
		}
		return APIComment{}, err
	}

	winner, found := ResolveCASWinner(comments, now, IssueCASOptions())
	if !found || winner.CommentID != posted.ID || winner.Nonce != nonce {
		if delErr := DeleteIssueCommentREST(deps, repo, posted.ID); delErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: warning: failed to delete losing CAS comment %d: %v\n", posted.ID, delErr)
		}
		raceErr := &ClaimRaceLostError{
			Number:      issueNum,
			MyCommentID: posted.ID,
		}
		if found {
			raceErr.WinnerCommentID = winner.CommentID
			raceErr.WinnerBy = winner.ClaimedBy
		}
		return APIComment{}, raceErr
	}
	return posted, nil
}

// ResolveGHLogin returns the authenticated GitHub user login or "me" as fallback.
func ResolveGHLogin(deps Deps) string {
	deps = deps.withDefaults()
	if userOut, _, uErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "user", "--jq", ".login"); uErr == nil {
		if trimmed := strings.TrimSpace(string(userOut)); trimmed != "" {
			return trimmed
		}
	}
	return "me"
}
