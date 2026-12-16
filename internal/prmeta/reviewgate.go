package prmeta

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
)

// GateReport captures the deterministic evaluation of `slophound review-gate`.
type GateReport struct {
	OK                   bool     `json:"ok"`
	Status               string   `json:"status"`
	PRNumber             int      `json:"pr_number"`
	Repo                 string   `json:"repo,omitempty"`
	BaseRefName          string   `json:"base_ref_name,omitempty"`
	HeadRefOid           string   `json:"head_ref_oid"`
	CheckedHead          string   `json:"checked_head,omitempty"`
	Verdict              string   `json:"verdict,omitempty"`
	Rounds               int      `json:"rounds"`
	RequestChangesRounds int      `json:"request_changes_rounds"`
	MaxRounds            int      `json:"max_rounds"`
	Defects              int      `json:"defects"`
	NITs                 int      `json:"nits"`
	TrackedIssues        []string `json:"tracked_issues,omitempty"`
	RebaseCarryover      bool     `json:"rebase_carryover,omitempty"`
	RebaseReason         string   `json:"rebase_reason,omitempty"`
	Errors               []string `json:"errors,omitempty"`
}

// GateOptions configures EvaluateReviewGateWithOptions.
type GateOptions struct {
	MaxRounds            int
	AllowRebaseCarryover bool
	RepoDir              string
	Deps                 board.Deps
	CheckRebase          func(baseRef, checkedHead, currentHead string) RebaseCheckResult
}

type gateReview struct {
	Author      board.User `json:"author"`
	Body        string     `json:"body"`
	State       string     `json:"state"`
	SubmittedAt string     `json:"submittedAt"`
	Commit      struct {
		Oid string `json:"oid"`
	} `json:"commit"`
}

type gateComment struct {
	Author    board.User `json:"author"`
	Body      string     `json:"body"`
	CreatedAt string     `json:"createdAt"`
}

type gatePR struct {
	Number      int           `json:"number"`
	URL         string        `json:"url"`
	Body        string        `json:"body"`
	BaseRefName string        `json:"baseRefName"`
	HeadRefOid  string        `json:"headRefOid"`
	Labels      []board.Label `json:"labels"`
	Reviews     []gateReview  `json:"reviews"`
	Comments    []gateComment `json:"comments"`
}

type parsedReviewEntry struct {
	timestamp          string
	parsedTime         time.Time
	hasTime            bool
	orderIdx           int
	checkedHead        string
	verdict            string
	defects            int
	nits               int
	untrackedInlineNIT int
	rawBody            string
}

var (
	reviewHeadingRe   = regexp.MustCompile(`(?im)^##\s+Independent\s+AI\s+PR\s+Review\b`)
	checkedHeadRe     = regexp.MustCompile("(?im)^\\*\\*Checked Head:\\*\\*\\s*`?([0-9a-f]{7,40})`?(?:\\s|$)")
	verdictRe         = regexp.MustCompile("(?im)^\\*\\*Verdict:\\*\\*\\s*`?(APPROVE|REQUEST_CHANGES)`?(?:\\s|$)")
	findingsHeadingRe = regexp.MustCompile(`(?im)^###\s+Findings\s*$`)
	anySubHeadingRe   = regexp.MustCompile(`(?m)^#{1,3}\s+`)
	defectLineRe      = regexp.MustCompile("(?i)^\\s*(?:[-*]|[0-9]+\\.)\\s+(?:\\*\\*|`)*\\[(DEFECT|BLOCKER|MAJOR)\\](?:\\*\\*|`)*")
	nitLineRe         = regexp.MustCompile("(?i)^\\s*(?:[-*]|[0-9]+\\.)\\s+(?:\\*\\*|`)*\\[(NIT|MINOR)\\](?:\\*\\*|`)*")
	trackedIssueRe    = regexp.MustCompile(`(?i)\b(?:Tracked-In|Deferred-Issue)\s*:\s*#([1-9][0-9]*)\b`)
)

// RunReviewGate parses `slophound review-gate` arguments and verifies bounded convergence before merge.
func RunReviewGate(args []string, deps board.Deps) int {
	deps = normalizeReviewDeps(deps)

	cliArgs, showHelp, err := parseReviewGateArgs(args)
	if showHelp {
		printReviewGateUsage(deps.Stdout)
		return 0
	}
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
		return 2
	}

	repoDir := deps.WorkDir
	if cliArgs.hasRepoDir {
		repoDir = cliArgs.repoDir
		deps.WorkDir = repoDir
	}

	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
		return 2
	}
	maxRounds := cliArgs.maxRounds
	if !cliArgs.hasMaxRounds {
		maxRounds = cfg.ReviewMaxRounds()
	}

	prNum, resolvedRepo, err := board.ParseRef(cliArgs.prArg, cliArgs.explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
		return 2
	}

	if _, isExec := deps.Runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			fmt.Fprintln(deps.Stderr, "slophound review-gate: gh CLI is required")
			return 2
		}
	}

	repo, err := board.ResolveRepo(deps, resolvedRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
		return 2
	}

	pr, err := fetchGatePRWithBase(deps, repo, prNum)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
		var parseErr *gateJSONParseError
		if errors.As(err, &parseErr) {
			return 2
		}
		return 1
	}

	rep := EvaluateReviewGateWithOptions(pr, GateOptions{
		MaxRounds:            maxRounds,
		AllowRebaseCarryover: cfg.ReviewAllowRebaseCarryover(),
		RepoDir:              repoDir,
		Deps:                 deps,
	})
	rep.Repo = repo

	if cliArgs.format == "json" {
		enc := json.NewEncoder(deps.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
			return 2
		}
	} else {
		writeGateText(deps.Stdout, rep)
	}

	if !rep.OK {
		return 1
	}
	return 0
}

// EvaluateReviewGate applies bounded convergence rules to a fetched PR payload.
func EvaluateReviewGate(pr gatePR, maxRounds int) GateReport {
	return EvaluateReviewGateWithOptions(pr, GateOptions{MaxRounds: maxRounds})
}

// EvaluateReviewGateWithOptions applies bounded convergence and optional rebase carryover checks.
func EvaluateReviewGateWithOptions(pr gatePR, opts GateOptions) GateReport {
	maxRounds := opts.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 3
	}

	rep := GateReport{
		OK:          false,
		PRNumber:    pr.Number,
		BaseRefName: pr.BaseRefName,
		HeadRefOid:  pr.HeadRefOid,
		MaxRounds:   maxRounds,
	}

	for _, lbl := range pr.Labels {
		if lbl.Name == "status:blocked-human" {
			rep.Status = "CIRCUIT-BREAKER"
			rep.Errors = append(rep.Errors, "PR is labelled status:blocked-human; human CODEOWNERS intervention required")
			return rep
		}
	}

	entries, trackedIssues, commentTracked := collectReviewsAndTracking(pr)
	rep.Rounds = len(entries)
	rep.TrackedIssues = trackedIssues

	for _, entry := range entries {
		if entry.verdict == "REQUEST_CHANGES" {
			rep.RequestChangesRounds++
		}
	}

	if len(entries) == 0 {
		rep.Status = "NO-REVIEW"
		rep.Errors = append(rep.Errors, "no Independent AI PR Review found on PR")
		return rep
	}

	latestOverall := entries[len(entries)-1]
	rep.CheckedHead = latestOverall.checkedHead
	rep.Verdict = latestOverall.verdict
	rep.Defects = latestOverall.defects
	rep.NITs = latestOverall.nits

	if rep.RequestChangesRounds > maxRounds ||
		(rep.RequestChangesRounds >= maxRounds && latestOverall.verdict == "REQUEST_CHANGES") ||
		rep.Rounds > maxRounds+3 {
		rep.Status = "CIRCUIT-BREAKER"
		rep.Errors = append(rep.Errors, fmt.Sprintf("CIRCUIT-BREAKER: reached %d review rounds (%d REQUEST_CHANGES, max %d); escalate via status:blocked-human", rep.Rounds, rep.RequestChangesRounds, maxRounds))
		return rep
	}

	if latestOverall.verdict != "APPROVE" {
		if !headMatches(pr.HeadRefOid, latestOverall.checkedHead) {
			rep.Status = "STALE-REVIEW"
			rep.Errors = append(rep.Errors, fmt.Sprintf("latest review is on stale head %s with Verdict=%s (current headRefOid: %s)", shortSHA(latestOverall.checkedHead), latestOverall.verdict, shortSHA(pr.HeadRefOid)))
			return rep
		}
		rep.Status = "REQUEST-CHANGES"
		rep.Errors = append(rep.Errors, fmt.Sprintf("latest review for head %s has Verdict=%s (expected APPROVE)", shortSHA(pr.HeadRefOid), latestOverall.verdict))
		return rep
	}

	rebasedEquivalent := false
	rebaseReason := ""
	if !headMatches(pr.HeadRefOid, latestOverall.checkedHead) {
		var failStatus string
		rebasedEquivalent, failStatus, rebaseReason = resolveGateRebase(pr, latestOverall.checkedHead, opts)
		if failStatus != "" {
			rep.Status = failStatus
			rep.RebaseReason = rebaseReason
			rep.Errors = append(rep.Errors, rebaseReason)
			return rep
		}
	}

	if latestOverall.defects > 0 {
		rep.Status = "UNRESOLVED-DEFECTS"
		rep.Errors = append(rep.Errors, fmt.Sprintf("review approved head %s while still listing %d [DEFECT]/[BLOCKER]/[MAJOR] finding(s)", shortSHA(pr.HeadRefOid), latestOverall.defects))
		return rep
	}

	if latestOverall.untrackedInlineNIT > 0 && !commentTracked {
		rep.Status = "UNTRACKED-NITS"
		rep.Errors = append(rep.Errors, fmt.Sprintf("review lists %d untracked [NIT]/[MINOR] item(s) without any Tracked-In/Deferred-Issue link", latestOverall.untrackedInlineNIT))
		return rep
	}

	rep.OK = true
	if rebasedEquivalent {
		rep.Status = "REBASE-EQUIVALENT"
		rep.RebaseCarryover = true
		rep.RebaseReason = rebaseReason
	} else {
		rep.Status = "PASS"
	}
	return rep
}

func collectReviewsAndTracking(pr gatePR) ([]parsedReviewEntry, []string, bool) {
	var entries []parsedReviewEntry
	trackedSet := make(map[string]bool)
	commentTracked := false
	seq := 0

	scanTracking := func(body string, isStandaloneComment bool) {
		for _, m := range trackedIssueRe.FindAllStringSubmatch(body, -1) {
			trackedSet["#"+m[1]] = true
			if isStandaloneComment {
				commentTracked = true
			}
		}
	}

	// Scan only review and comment bodies (never author-controlled untrusted PR body) for Tracked-In / Deferred-Issue links.
	// Standalone PR comments satisfy untracked [NIT] items collectively; inline links inside a [NIT] line only satisfy that line.
	for _, r := range pr.Reviews {
		scanTracking(r.Body, false)
		if !reviewHeadingRe.MatchString(r.Body) {
			seq++
			continue
		}
		entries = append(entries, parseReviewEntry(r.Body, r.SubmittedAt, r.Commit.Oid, r.State, seq))
		seq++
	}

	for _, c := range pr.Comments {
		isReview := reviewHeadingRe.MatchString(c.Body)
		scanTracking(c.Body, !isReview)
		if !isReview {
			seq++
			continue
		}
		entries = append(entries, parseReviewEntry(c.Body, c.CreatedAt, "", "", seq))
		seq++
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].hasTime && entries[j].hasTime {
			if !entries[i].parsedTime.Equal(entries[j].parsedTime) {
				return entries[i].parsedTime.Before(entries[j].parsedTime)
			}
		} else if entries[i].timestamp != entries[j].timestamp {
			return entries[i].timestamp < entries[j].timestamp
		}
		return entries[i].orderIdx < entries[j].orderIdx
	})

	var tracked []string
	for k := range trackedSet {
		tracked = append(tracked, k)
	}
	sort.Strings(tracked)
	return entries, tracked, commentTracked
}

func parseReviewEntry(body, ts, fallbackSHA, fallbackState string, orderIdx int) parsedReviewEntry {
	entry := parsedReviewEntry{
		timestamp: ts,
		orderIdx:  orderIdx,
		rawBody:   body,
	}
	if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ts)); err == nil {
		entry.parsedTime = parsed.UTC()
		entry.hasTime = true
	}

	if m := checkedHeadRe.FindStringSubmatch(body); m != nil {
		entry.checkedHead = strings.ToLower(m[1])
	} else if fallbackSHA != "" {
		entry.checkedHead = strings.ToLower(fallbackSHA)
	}

	if m := verdictRe.FindStringSubmatch(body); m != nil {
		entry.verdict = strings.ToUpper(m[1])
	} else {
		st := strings.ToUpper(strings.TrimSpace(fallbackState))
		if st == "APPROVED" {
			entry.verdict = "APPROVE"
		} else if st == "CHANGES_REQUESTED" {
			entry.verdict = "REQUEST_CHANGES"
		}
	}

	defects, nits, untrackedInlineNIT := countFindings(body)
	entry.defects = defects
	entry.nits = nits
	entry.untrackedInlineNIT = untrackedInlineNIT
	return entry
}

func countFindings(body string) (defects int, nits int, untrackedInlineNIT int) {
	defects, nits, untracked := scanFindingsSection(body)
	return defects, nits, len(untracked)
}

func headMatches(headRefOid, checkedHead string) bool {
	head := strings.ToLower(strings.TrimSpace(headRefOid))
	checked := strings.ToLower(strings.TrimSpace(checkedHead))
	if head == "" || checked == "" {
		return false
	}
	if head == checked {
		return true
	}
	return len(checked) >= 7 && strings.HasPrefix(head, checked)
}

func shortSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 7 {
		return s[:7]
	}
	if s == "" {
		return "none"
	}
	return s
}

func writeGateText(w io.Writer, rep GateReport) {
	for _, e := range rep.Errors {
		fmt.Fprintf(w, "[%s] PR #%d: %s\n", rep.Status, rep.PRNumber, e)
	}
	if rep.OK {
		fmt.Fprintf(
			w,
			"slophound review-gate: %s | pr=#%d | head=%s | verdict=%s | rounds=%d/%d | defects=%d | nits=%d\n",
			rep.Status,
			rep.PRNumber,
			shortSHA(rep.HeadRefOid),
			rep.Verdict,
			rep.Rounds,
			rep.MaxRounds,
			rep.Defects,
			rep.NITs,
		)
		if rep.RebaseCarryover && rep.RebaseReason != "" {
			fmt.Fprintf(w, "  carryover: %s\n", rep.RebaseReason)
		}
	} else {
		fmt.Fprintf(
			w,
			"slophound review-gate: FAIL (%s) | pr=#%d | head=%s | rounds=%d/%d\n",
			rep.Status,
			rep.PRNumber,
			shortSHA(rep.HeadRefOid),
			rep.Rounds,
			rep.MaxRounds,
		)
	}
}

func printReviewGateUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound review-gate <pr-number> [options]

Options:
  --repo <owner/repo>    Target GitHub repository (defaults to origin remote)
  --repo-dir <dir>       Repository directory for .slophound.json and rebase checks (default '.')
  --max-rounds <N>       Maximum REQUEST_CHANGES rounds before CIRCUIT-BREAKER (default from .slophound.json or 3)
  --format <text|json>   Output format (default 'text')
  -h, --help             Show review-gate usage
`)
}
