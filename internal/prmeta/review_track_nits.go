package prmeta

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/secrets"
)

// TrackNITsOptions configures TrackUntrackedNITs and `slophound review track-nits`.
type TrackNITsOptions struct {
	PRNumber int
	Repo     string
	IssueNum int
	DryRun   bool
	Format   string
}

// TrackNITsResult describes the outcome of tracking untracked NITs on a PR.
type TrackNITsResult struct {
	PRNumber      int      `json:"pr_number"`
	Repo          string   `json:"repo,omitempty"`
	UntrackedNITs []string `json:"untracked_nits,omitempty"`
	IssueNumber   int      `json:"issue_number,omitempty"`
	IssueURL      string   `json:"issue_url,omitempty"`
	IssueTitle    string   `json:"issue_title,omitempty"`
	IssueBody     string   `json:"issue_body,omitempty"`
	PRComment     string   `json:"pr_comment,omitempty"`
	DryRun        bool     `json:"dry_run,omitempty"`
	NoOp          bool     `json:"no_op"`
	Reason        string   `json:"reason,omitempty"`
}

// RunReviewTrackNITs parses `slophound review track-nits` arguments and tracks untracked NITs.
func RunReviewTrackNITs(args []string, deps board.Deps) int {
	deps = normalizeReviewDeps(deps)

	var prArg, explicitRepo string
	opts := TrackNITsOptions{Format: "text"}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			printReviewTrackNITsUsage(deps.Stdout)
			return 0
		}
		if arg == "--dry-run" {
			opts.DryRun = true
			continue
		}
		if val, matched, err := readFlagValue(args, &i, "--repo", "-R"); matched {
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
				return 2
			}
			explicitRepo = val
			continue
		}
		if val, matched, err := readFlagValue(args, &i, "--issue"); matched {
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
				return 2
			}
			n, err := parsePositiveFlagInt(val)
			if err != nil {
				fmt.Fprintln(deps.Stderr, "slophound review track-nits: --issue must be a positive integer")
				return 2
			}
			opts.IssueNum = n
			continue
		}
		if val, matched, err := readFlagValue(args, &i, "--format"); matched {
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
				return 2
			}
			opts.Format = val
			continue
		}
		if strings.HasPrefix(arg, "-") {
			fmt.Fprintf(deps.Stderr, "slophound review track-nits: unknown option: %s\n", arg)
			return 2
		}
		if prArg != "" {
			fmt.Fprintf(deps.Stderr, "slophound review track-nits: unexpected argument: %s\n", arg)
			return 2
		}
		prArg = arg
	}

	if opts.Format != "text" && opts.Format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound review track-nits: invalid --format %q (expected text or json)\n", opts.Format)
		return 2
	}

	prNum, resolvedRepo, err := board.ParseRef(prArg, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
		return 2
	}
	opts.PRNumber = prNum

	if _, isExec := deps.Runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			fmt.Fprintln(deps.Stderr, "slophound review track-nits: gh CLI is required")
			return 2
		}
	}

	repo, err := board.ResolveRepo(deps, resolvedRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
		return 2
	}
	opts.Repo = repo

	res, err := TrackUntrackedNITs(opts, deps)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
		return 1
	}

	if opts.Format == "json" {
		enc := json.NewEncoder(deps.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review track-nits: %v\n", err)
			return 2
		}
		return 0
	}

	writeTrackNITsText(deps.Stdout, res)
	return 0
}

// TrackUntrackedNITs extracts untracked [NIT]/[MINOR] lines from the latest review entry on a PR,
// scans outgoing payloads for secrets, and opens/updates a follow-up issue plus PR Tracked-In comment.
func TrackUntrackedNITs(opts TrackNITsOptions, deps board.Deps) (TrackNITsResult, error) {
	deps = normalizeReviewDeps(deps)
	if opts.PRNumber <= 0 {
		return TrackNITsResult{}, errors.New("positive PR number is required")
	}

	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		resolved, err := board.ResolveRepo(deps, "")
		if err != nil {
			return TrackNITsResult{}, err
		}
		repo = resolved
	}

	res := TrackNITsResult{
		PRNumber: opts.PRNumber,
		Repo:     repo,
		DryRun:   opts.DryRun,
	}

	pr, err := fetchGatePR(deps, repo, opts.PRNumber)
	if err != nil {
		return TrackNITsResult{}, err
	}

	entries, _, commentTracked := collectReviewsAndTracking(pr)
	if len(entries) == 0 {
		res.NoOp = true
		res.Reason = "no Independent AI PR Review entries found on PR"
		return res, nil
	}
	if commentTracked {
		res.NoOp = true
		res.Reason = "NITs already tracked via standalone PR comment"
		return res, nil
	}

	latest := entries[len(entries)-1]
	nits := extractUntrackedNITLines(latest.rawBody)
	if len(nits) == 0 {
		res.NoOp = true
		res.Reason = "no untracked [NIT]/[MINOR] items in latest review"
		return res, nil
	}
	res.UntrackedNITs = nits

	issueTitle := fmt.Sprintf("chore(review): track %d follow-up NIT(s) from PR #%d", len(nits), opts.PRNumber)
	issueBody := buildNITTrackingIssueBody(pr, latest.checkedHead, nits)

	previewNum := opts.IssueNum
	if previewNum <= 0 {
		res.IssueTitle = issueTitle
	}
	res.IssueBody = issueBody

	var prCommentPreview string
	if previewNum > 0 {
		res.IssueNumber = previewNum
		prCommentPreview = formatTrackedInPRComment(previewNum, len(nits))
	} else {
		prCommentPreview = fmt.Sprintf("Tracked-In: #<new-issue>\n\nDeferred %d [NIT]/[MINOR] item(s) from latest review.", len(nits))
	}
	res.PRComment = prCommentPreview

	if err := scanTextForSecrets(issueTitle, issueBody, prCommentPreview); err != nil {
		return TrackNITsResult{}, err
	}

	if opts.DryRun {
		return res, nil
	}

	issueNum := opts.IssueNum
	if issueNum <= 0 {
		out, errOut, err := deps.Runner.Run(
			deps.WorkDir,
			[]byte(issueBody+"\n"),
			"gh", "issue", "create", "--repo", repo, "--title", issueTitle, "--body-file", "-",
		)
		if err != nil {
			return TrackNITsResult{}, fmt.Errorf("gh issue create: %s", firstNonEmptyErr(errOut, err))
		}
		issueURL, parsedNum, err := parseCreatedIssueURL(string(out))
		if err != nil {
			return TrackNITsResult{}, fmt.Errorf("parse created issue URL: %w", err)
		}
		issueNum = parsedNum
		res.IssueURL = issueURL
		res.IssueNumber = issueNum
	} else {
		_, errOut, err := deps.Runner.Run(
			deps.WorkDir,
			[]byte(issueBody+"\n"),
			"gh", "issue", "comment", strconv.Itoa(issueNum), "--repo", repo, "--body-file", "-",
		)
		if err != nil {
			return TrackNITsResult{}, fmt.Errorf("gh issue comment #%d: %s", issueNum, firstNonEmptyErr(errOut, err))
		}
		res.IssueNumber = issueNum
	}

	prComment := formatTrackedInPRComment(issueNum, len(nits))
	res.PRComment = prComment
	if err := scanTextForSecrets(prComment); err != nil {
		return TrackNITsResult{}, err
	}

	_, errOut, err := deps.Runner.Run(
		deps.WorkDir,
		[]byte(prComment+"\n"),
		"gh", "pr", "comment", strconv.Itoa(opts.PRNumber), "--repo", repo, "--body-file", "-",
	)
	if err != nil {
		return TrackNITsResult{}, fmt.Errorf("gh pr comment #%d: %s", opts.PRNumber, firstNonEmptyErr(errOut, err))
	}

	return res, nil
}

func extractUntrackedNITLines(body string) []string {
	_, _, untracked := scanFindingsSection(body)
	return untracked
}

func scanFindingsSection(body string) (defects int, nits int, untrackedNITs []string) {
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
				untrackedNITs = append(untrackedNITs, strings.TrimSpace(line))
			}
		}
	}
	return defects, nits, untrackedNITs
}

func buildNITTrackingIssueBody(pr gatePR, checkedHead string, nits []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Follow-up `[NIT]` / `[MINOR]` items deferred from PR #%d", pr.Number)
	if strings.TrimSpace(pr.URL) != "" {
		fmt.Fprintf(&b, " (%s)", strings.TrimSpace(pr.URL))
	}
	if strings.TrimSpace(checkedHead) != "" {
		fmt.Fprintf(&b, " at commit `%s`", shortSHA(checkedHead))
	}
	b.WriteString(":\n\n")
	for _, item := range nits {
		b.WriteString(item)
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatTrackedInPRComment(issueNum, count int) string {
	return fmt.Sprintf("Tracked-In: #%d\n\nDeferred %d [NIT]/[MINOR] item(s) from latest review.", issueNum, count)
}

func scanTextForSecrets(texts ...string) error {
	for _, text := range texts {
		norm := strings.ReplaceAll(text, "\r\n", "\n")
		for _, line := range strings.Split(norm, "\n") {
			if ruleID, ok := secrets.MatchLine(line); ok {
				return fmt.Errorf("refusing to post outgoing GitHub payload: potential secret detected (%s)", ruleID)
			}
		}
	}
	return nil
}

func parseCreatedIssueURL(raw string) (string, int, error) {
	var lastLine string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			lastLine = t
		}
	}
	if lastLine == "" {
		return "", 0, errors.New("empty output from gh issue create")
	}
	idx := strings.LastIndex(lastLine, "/")
	if idx < 0 || idx+1 >= len(lastLine) {
		return "", 0, fmt.Errorf("unexpected issue URL %q", lastLine)
	}
	n, err := parsePositiveFlagInt(lastLine[idx+1:])
	if err != nil {
		return "", 0, fmt.Errorf("invalid issue number in URL %q", lastLine)
	}
	return lastLine, n, nil
}

func parsePositiveFlagInt(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0, errors.New("must be a positive integer")
	}
	return n, nil
}

func readFlagValue(args []string, idx *int, names ...string) (string, bool, error) {
	arg := args[*idx]
	for _, name := range names {
		if arg == name {
			if *idx+1 >= len(args) {
				return "", true, fmt.Errorf("%s requires a value", name)
			}
			*idx++
			return args[*idx], true, nil
		}
		if strings.HasPrefix(name, "--") && strings.HasPrefix(arg, name+"=") {
			return strings.TrimPrefix(arg, name+"="), true, nil
		}
	}
	return "", false, nil
}

func firstNonEmptyErr(errOut []byte, err error) string {
	msg := strings.TrimSpace(string(errOut))
	if msg != "" {
		return msg
	}
	return err.Error()
}

func writeTrackNITsText(w io.Writer, res TrackNITsResult) {
	if res.NoOp {
		fmt.Fprintf(w, "slophound review track-nits: NO-OP | pr=#%d | %s\n", res.PRNumber, res.Reason)
		return
	}
	if res.DryRun {
		fmt.Fprintf(w, "slophound review track-nits: DRY-RUN | pr=#%d | nits=%d\n", res.PRNumber, len(res.UntrackedNITs))
		if res.IssueTitle != "" {
			fmt.Fprintf(w, "Proposed Issue Title: %s\n", res.IssueTitle)
		} else if res.IssueNumber > 0 {
			fmt.Fprintf(w, "Target Issue: #%d\n", res.IssueNumber)
		}
		fmt.Fprintf(w, "Proposed Body:\n%s\n", res.IssueBody)
		fmt.Fprintf(w, "Proposed PR Comment:\n%s\n", res.PRComment)
		return
	}
	fmt.Fprintf(w, "slophound review track-nits: TRACKED | pr=#%d | issue=#%d | nits=%d\n", res.PRNumber, res.IssueNumber, len(res.UntrackedNITs))
}

func printReviewTrackNITsUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound review track-nits <pr-ref> [options]

Options:
  --repo <owner/repo>    Target GitHub repository (defaults to origin remote)
  --issue <N>            Append untracked NITs to existing issue #N instead of creating a new issue
  --dry-run              Preview proposed issue and PR Tracked-In comment without mutating GitHub
  --format <text|json>   Output format (default 'text')
  -h, --help             Show track-nits usage
`)
}
