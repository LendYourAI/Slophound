package prmeta

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

var closingIssueRe = regexp.MustCompile(`(?im)\b(?:Closes|Fixes|Resolves)\s+#([1-9][0-9]*)\b`)

type reviewBodyMeta struct {
	verdict     string
	checkedHead string
	defects     int
	nits        int
}

type submitPRView struct {
	Number     int           `json:"number"`
	URL        string        `json:"url"`
	Body       string        `json:"body"`
	Author     board.User    `json:"author"`
	HeadRefOid string        `json:"headRefOid"`
	Labels     []board.Label `json:"labels"`
	Reviews    []gateReview  `json:"reviews"`
	Comments   []gateComment `json:"comments"`
}

// ValidateReviewBody validates the structured tokens and [DEFECT] rules for a PR review body.
func ValidateReviewBody(body string) (reviewBodyMeta, []string) {
	norm := strings.TrimPrefix(strings.ReplaceAll(body, "\r\n", "\n"), "\xef\xbb\xbf")
	var errs []string
	var meta reviewBodyMeta

	if !reviewHeadingRe.MatchString(norm) {
		errs = append(errs, "review body must contain heading '## Independent AI PR Review'")
	}
	if m := verdictRe.FindStringSubmatch(norm); m != nil {
		meta.verdict = strings.ToUpper(m[1])
	} else {
		errs = append(errs, "review body must contain '**Verdict:** APPROVE' or '**Verdict:** REQUEST_CHANGES'")
	}
	if m := checkedHeadRe.FindStringSubmatch(norm); m != nil {
		meta.checkedHead = strings.ToLower(m[1])
	} else {
		errs = append(errs, "review body must contain '**Checked Head:** <sha>' (7-40 hex chars)")
	}

	defects, nits, _ := countFindings(norm)
	lineDefects := 0
	for _, line := range strings.Split(norm, "\n") {
		if defectLineRe.MatchString(line) {
			lineDefects++
		}
	}
	if lineDefects > defects {
		defects = lineDefects
	}
	meta.defects = defects
	meta.nits = nits

	if meta.verdict == "APPROVE" && meta.defects > 0 {
		errs = append(errs, fmt.Sprintf("APPROVE verdict cannot contain [DEFECT]/[BLOCKER]/[MAJOR] findings (found %d)", meta.defects))
	}
	return meta, errs
}

func normalizeReviewDeps(deps board.Deps) board.Deps {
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
	return deps
}

func readReviewBodyInput(bodyFile string, stdin io.Reader, stderr io.Writer) (string, int) {
	if bodyFile == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "slophound review submit: read stdin: %v\n", err)
			return "", 2
		}
		return string(b), 0
	}
	info, err := os.Stat(bodyFile)
	if err != nil || info.IsDir() {
		fmt.Fprintf(stderr, "slophound review submit: --body-file not found: %s\n", bodyFile)
		return "", 2
	}
	b, err := os.ReadFile(bodyFile)
	if err != nil {
		fmt.Fprintf(stderr, "slophound review submit: read %s: %v\n", bodyFile, err)
		return "", 2
	}
	return string(b), 0
}

func fetchPRAndUserForSubmit(deps board.Deps, repo string, prNum int, dryRun, ghAvailable bool) (submitPRView, string, bool, int) {
	if dryRun && (!ghAvailable || repo == "(dry-run)") {
		return submitPRView{Number: prNum}, "", true, 0
	}
	prBytes, prErr, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"pr", "view", strconv.Itoa(prNum),
		"--repo", repo,
		"--json", "number,url,body,author,headRefOid,labels,reviews,comments",
	)
	if err != nil || len(bytes.TrimSpace(prBytes)) == 0 {
		if dryRun {
			return submitPRView{Number: prNum}, "", true, 0
		}
		fmt.Fprintf(deps.Stderr, "slophound review submit: gh pr view #%d: %s\n", prNum, strings.TrimSpace(string(prErr)))
		return submitPRView{}, "", false, 1
	}
	var pr submitPRView
	if err := json.Unmarshal(prBytes, &pr); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: parse PR JSON: %v\n", err)
		return submitPRView{}, "", false, 2
	}

	userBytes, userErr, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "user", "--jq", ".login")
	if err != nil {
		if dryRun {
			return pr, "", true, 0
		}
		fmt.Fprintf(deps.Stderr, "slophound review submit: gh api user: %s\n", strings.TrimSpace(string(userErr)))
		return submitPRView{}, "", false, 1
	}
	currentUser := strings.TrimSpace(string(userBytes))
	if currentUser == "" && !dryRun {
		fmt.Fprintln(deps.Stderr, "slophound review submit: unable to determine current GitHub user")
		return submitPRView{}, "", false, 1
	}
	return pr, currentUser, false, 0
}

func fetchGatePR(deps board.Deps, repo string, prNum int) (gatePR, error) {
	prBytes, prErr, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"pr", "view", strconv.Itoa(prNum),
		"--repo", repo,
		"--json", "number,url,headRefOid,labels,reviews,comments",
	)
	if err != nil {
		return gatePR{}, fmt.Errorf("gh pr view #%d: %s", prNum, strings.TrimSpace(string(prErr)))
	}
	var pr gatePR
	if err := json.Unmarshal(prBytes, &pr); err != nil {
		return gatePR{}, fmt.Errorf("parse PR JSON: %w", err)
	}
	return pr, nil
}

func handleSubmitDryRun(deps board.Deps, repo string, prNum int, reviewFlag, targetLabel string, linkedIssues []int, pr submitPRView, submitBody, currentUser string, offline bool, maxRounds int) int {
	fmt.Fprintf(deps.Stdout, "[dry-run] would run: gh pr review %d --repo %s %s --body-file -\n", prNum, repo, reviewFlag)
	fmt.Fprintf(deps.Stdout, "[dry-run] would sync PR #%d labels -> %s\n", prNum, targetLabel)
	for _, issNum := range linkedIssues {
		fmt.Fprintf(deps.Stdout, "[dry-run] would sync issue #%d labels -> %s\n", issNum, targetLabel)
	}
	if offline {
		fmt.Fprintln(deps.Stdout, "[dry-run] offline: body format validated; skipped live PR head and review-gate lookup")
		return 0
	}
	simPR := gatePR{
		Number:     pr.Number,
		URL:        pr.URL,
		Body:       pr.Body,
		HeadRefOid: pr.HeadRefOid,
		Labels:     append([]board.Label(nil), pr.Labels...),
		Reviews:    append([]gateReview(nil), pr.Reviews...),
		Comments:   append([]gateComment(nil), pr.Comments...),
	}
	simPR.Reviews = append(simPR.Reviews, gateReview{
		Author:      board.User{Login: currentUser},
		Body:        submitBody,
		SubmittedAt: simulatedReviewTimestamp(deps, simPR),
	})
	rep := EvaluateReviewGate(simPR, maxRounds)
	rep.Repo = repo
	writeGateText(deps.Stdout, rep)
	if !rep.OK {
		return 1
	}
	return 0
}

func simulatedReviewTimestamp(deps board.Deps, pr gatePR) string {
	now := time.Now().UTC()
	if deps.Now != nil {
		now = deps.Now().UTC()
	}
	bumpAfter := func(raw string) {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw)); err == nil {
			u := t.UTC()
			if !u.Before(now) {
				now = u.Add(time.Second)
			}
		}
	}
	for _, r := range pr.Reviews {
		bumpAfter(r.SubmittedAt)
	}
	for _, c := range pr.Comments {
		bumpAfter(c.CreatedAt)
	}
	return now.UTC().Format(time.RFC3339Nano)
}

func syncPRLabels(deps board.Deps, repo string, prNum int, existing []board.Label, targetLabel, oppositeLabel string) error {
	editArgs := []string{"pr", "edit", strconv.Itoa(prNum), "--repo", repo}
	if len(existing) == 0 || hasReviewLabel(existing, "status:needs-review") {
		editArgs = append(editArgs, "--remove-label", "status:needs-review")
	}
	if hasReviewLabel(existing, oppositeLabel) {
		editArgs = append(editArgs, "--remove-label", oppositeLabel)
	}
	editArgs = append(editArgs, "--add-label", targetLabel)
	if _, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", editArgs...); err != nil {
		return fmt.Errorf("gh pr edit #%d: %s", prNum, strings.TrimSpace(string(errOut)))
	}
	return nil
}

func syncIssueLabels(deps board.Deps, repo string, issueNum int, targetLabel, oppositeLabel string) error {
	issBytes, _, issErr := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "view", strconv.Itoa(issueNum),
		"--repo", repo, "--json", "state,labels",
	)
	var existing []board.Label
	if issErr == nil && len(bytes.TrimSpace(issBytes)) > 0 {
		var iss board.Issue
		if err := json.Unmarshal(issBytes, &iss); err == nil {
			if strings.EqualFold(iss.State, "CLOSED") || hasReviewLabel(iss.Labels, "status:done") {
				return nil
			}
			existing = iss.Labels
		}
	}

	editArgs := []string{"issue", "edit", strconv.Itoa(issueNum), "--repo", repo}
	if len(existing) == 0 {
		editArgs = append(editArgs, "--remove-label", "status:needs-review")
	} else {
		for _, lbl := range []string{"status:needs-review", oppositeLabel, "status:in-progress"} {
			if hasReviewLabel(existing, lbl) {
				editArgs = append(editArgs, "--remove-label", lbl)
			}
		}
	}
	editArgs = append(editArgs, "--add-label", targetLabel)
	if _, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", editArgs...); err != nil {
		return fmt.Errorf("gh issue edit #%d: %s", issueNum, strings.TrimSpace(string(errOut)))
	}
	return nil
}

func verdictLabels(verdict string) (target, opposite string) {
	if verdict == "APPROVE" {
		return "status:approved", "status:changes-requested"
	}
	return "status:changes-requested", "status:approved"
}

func ensureOwnerOverrideNote(body, login string) string {
	if strings.Contains(strings.ToLower(body), "owner-override note") {
		return body
	}
	note := "**Owner-Override Note:** Isolated subagent review submitted via --comment on shared GitHub login"
	if strings.TrimSpace(login) != "" {
		note += " @" + strings.TrimSpace(login)
	}
	note += "."
	return strings.TrimRight(body, "\n") + "\n\n" + note + "\n"
}

func extractClosingIssues(prBody string) []int {
	matches := closingIssueRe.FindAllStringSubmatch(prBody, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(matches))
	var nums []int
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err == nil && n > 0 && !seen[n] {
			seen[n] = true
			nums = append(nums, n)
		}
	}
	sort.Ints(nums)
	return nums
}

func hasReviewLabel(labels []board.Label, name string) bool {
	for _, l := range labels {
		if l.Name == name {
			return true
		}
	}
	return false
}

func printReviewCLIUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound review <pack|gate|submit> [options]

Subcommands:
  pack <pr-ref>    Build a prompt-injection-fenced blind PR review dossier
  submit <pr-ref>  Validate review body, post review, sync PR/issue labels, and run gate
  gate <pr-ref>    Enforce bounded 3-round AI review convergence and head SHA gate
`)
}

func printReviewSubmitUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound review submit <pr-ref> --body-file <path|-> [options]

Options:
  --body-file <path|->  Path to review Markdown file, or '-' for stdin (required)
  --repo <owner/repo>   Target GitHub repository (defaults to ref or origin remote)
  --allow-same-user     Allow review on shared login (uses --comment + Owner-Override Note)
  --max-rounds <N>      Maximum review rounds before CIRCUIT-BREAKER (default 3)
  --dry-run             Validate review body and preview commands without mutating GitHub
  -h, --help            Show review submit usage
`)
}
