package prmeta

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

// GateReport captures the deterministic evaluation of `slophound review-gate`.
type GateReport struct {
	OK                   bool     `json:"ok"`
	Status               string   `json:"status"`
	PRNumber             int      `json:"pr_number"`
	Repo                 string   `json:"repo,omitempty"`
	HeadRefOid           string   `json:"head_ref_oid"`
	CheckedHead          string   `json:"checked_head,omitempty"`
	Verdict              string   `json:"verdict,omitempty"`
	Rounds               int      `json:"rounds"`
	RequestChangesRounds int      `json:"request_changes_rounds"`
	MaxRounds            int      `json:"max_rounds"`
	Defects              int      `json:"defects"`
	NITs                 int      `json:"nits"`
	TrackedIssues        []string `json:"tracked_issues,omitempty"`
	Errors               []string `json:"errors,omitempty"`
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
	Number     int           `json:"number"`
	URL        string        `json:"url"`
	Body       string        `json:"body"`
	HeadRefOid string        `json:"headRefOid"`
	Labels     []board.Label `json:"labels"`
	Reviews    []gateReview  `json:"reviews"`
	Comments   []gateComment `json:"comments"`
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
	if deps.Runner == nil {
		deps.Runner = board.ExecRunner{}
	}
	if deps.Stdout == nil {
		deps.Stdout = io.Discard
	}
	if deps.Stderr == nil {
		deps.Stderr = io.Discard
	}
	if strings.TrimSpace(deps.WorkDir) == "" {
		deps.WorkDir = "."
	}

	var prArg, explicitRepo string
	maxRounds := 3
	format := "text"

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printReviewGateUsage(deps.Stdout)
			return 0
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound review-gate: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		case arg == "--max-rounds":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound review-gate: --max-rounds requires a value")
				return 2
			}
			n, err := strconv.Atoi(strings.TrimSpace(args[i+1]))
			if err != nil || n <= 0 {
				fmt.Fprintln(deps.Stderr, "slophound review-gate: --max-rounds must be a positive integer")
				return 2
			}
			maxRounds = n
			i++
		case strings.HasPrefix(arg, "--max-rounds="):
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(arg, "--max-rounds=")))
			if err != nil || n <= 0 {
				fmt.Fprintln(deps.Stderr, "slophound review-gate: --max-rounds must be a positive integer")
				return 2
			}
			maxRounds = n
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound review-gate: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(deps.Stderr, "slophound review-gate: unknown option: %s\n", arg)
			return 2
		default:
			if prArg != "" {
				fmt.Fprintf(deps.Stderr, "slophound review-gate: unexpected argument: %s\n", arg)
				return 2
			}
			prArg = arg
		}
	}

	if format != "text" && format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	prArg = strings.TrimPrefix(strings.TrimSpace(prArg), "#")
	prNum, err := strconv.Atoi(prArg)
	if err != nil || prNum <= 0 {
		fmt.Fprintln(deps.Stderr, "slophound review-gate: <pr-number> must be a positive integer")
		return 2
	}

	if _, isExec := deps.Runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			fmt.Fprintln(deps.Stderr, "slophound review-gate: gh CLI is required")
			return 2
		}
	}

	repo, err := board.ResolveRepo(deps, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: %v\n", err)
		return 2
	}

	prBytes, prErr, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"pr", "view", strconv.Itoa(prNum),
		"--repo", repo,
		"--json", "number,url,headRefOid,labels,reviews,comments",
	)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: gh pr view #%d: %s\n", prNum, strings.TrimSpace(string(prErr)))
		return 1
	}

	var pr gatePR
	if err := json.Unmarshal(prBytes, &pr); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-gate: parse PR JSON: %v\n", err)
		return 2
	}

	rep := EvaluateReviewGate(pr, maxRounds)
	rep.Repo = repo

	if format == "json" {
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

// EvaluateReviewGate applies all bounded 3-round convergence rules to a fetched PR payload.
func EvaluateReviewGate(pr gatePR, maxRounds int) GateReport {
	if maxRounds <= 0 {
		maxRounds = 3
	}

	rep := GateReport{
		OK:         false,
		PRNumber:   pr.Number,
		HeadRefOid: pr.HeadRefOid,
		MaxRounds:  maxRounds,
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

	if rep.Rounds > maxRounds || rep.RequestChangesRounds > maxRounds ||
		(rep.RequestChangesRounds >= maxRounds && latestOverall.verdict == "REQUEST_CHANGES") {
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

	if !headMatches(pr.HeadRefOid, latestOverall.checkedHead) {
		rep.Status = "STALE-REVIEW"
		rep.Errors = append(rep.Errors, fmt.Sprintf("latest review checks head %s, which does not match current headRefOid %s", shortSHA(latestOverall.checkedHead), shortSHA(pr.HeadRefOid)))
		return rep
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
	rep.Status = "PASS"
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
	norm := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	inFindings := false
	for _, line := range lines {
		if findingsHeadingRe.MatchString(line) {
			inFindings = true
			continue
		}
		if inFindings && anySubHeadingRe.MatchString(line) {
			break
		}
		if !inFindings {
			continue
		}
		if defectLineRe.MatchString(line) {
			defects++
		} else if nitLineRe.MatchString(line) {
			nits++
			if !trackedIssueRe.MatchString(line) {
				untrackedInlineNIT++
			}
		}
	}
	return defects, nits, untrackedInlineNIT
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
			"slophound review-gate: PASS | pr=#%d | head=%s | verdict=%s | rounds=%d/%d | defects=%d | nits=%d\n",
			rep.PRNumber,
			shortSHA(rep.HeadRefOid),
			rep.Verdict,
			rep.Rounds,
			rep.MaxRounds,
			rep.Defects,
			rep.NITs,
		)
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
  --max-rounds <N>       Maximum review rounds before CIRCUIT-BREAKER (default 3)
  --format <text|json>   Output format (default 'text')
  -h, --help             Show review-gate usage
`)
}
