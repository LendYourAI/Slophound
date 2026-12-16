package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

// StatusIssue summarizes an open task-board issue with optional lease telemetry.
type StatusIssue struct {
	Number       int      `json:"number"`
	Status       string   `json:"status"`
	Assignees    []string `json:"assignees"`
	Branch       string   `json:"branch,omitempty"`
	Title        string   `json:"title"`
	TTLRemaining string   `json:"ttl_remaining,omitempty"`
	Expired      bool     `json:"expired"`
}

// StatusPR summarizes an open pull request awaiting or undergoing blind review.
type StatusPR struct {
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	Author      string   `json:"author"`
	HeadRefName string   `json:"head_ref_name"`
	Status      string   `json:"status"`
	IsDraft     bool     `json:"is_draft"`
	URL         string   `json:"url,omitempty"`
	Labels      []string `json:"labels"`
}

// StatusReport is the structured payload emitted by `slophound status`.
type StatusReport struct {
	Repo         string        `json:"repo"`
	Now          string        `json:"now"`
	Issues       []StatusIssue `json:"issues"`
	PullRequests []StatusPR    `json:"pull_requests"`
	Next         string        `json:"next,omitempty"`
}

type ghPR struct {
	Number      int     `json:"number"`
	Title       string  `json:"title"`
	Author      User    `json:"author"`
	HeadRefName string  `json:"headRefName"`
	Labels      []Label `json:"labels"`
	IsDraft     bool    `json:"isDraft"`
	URL         string  `json:"url"`
}

var (
	statusIssueLabels = []string{
		"status:in-progress",
		"status:paused-quota",
		"status:needs-review",
		"status:changes-requested",
		"status:approved",
		"status:blocked-human",
		"status:blocked",
		"status:ready",
	}
	statusPRLabelSet = map[string]bool{
		"status:needs-review":      true,
		"status:changes-requested": true,
		"status:approved":          true,
		"status:blocked-human":     true,
	}
	commentBranchRe = regexp.MustCompile(`(?m)^Branch:\s*(\S+)`)
	pauseBranchRe   = regexp.MustCompile(`(?m)^Branch / Draft PR:\s*([^\s(]+)`)
)

// RunStatus parses `slophound status` flags and renders task-board and PR status.
func RunStatus(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var explicitRepo, nowArg string
	format := "text"
	localMode := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printStatusUsage(deps.Stdout)
			return 0
		case arg == "--local":
			localMode = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound status: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound status: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case arg == "--now":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound status: --now requires a value")
				return 2
			}
			nowArg = args[i+1]
			i++
		case strings.HasPrefix(arg, "--now="):
			nowArg = strings.TrimPrefix(arg, "--now=")
		default:
			fmt.Fprintf(deps.Stderr, "slophound status: unknown argument: %s\n", arg)
			return 2
		}
	}

	if format != "text" && format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound status: invalid --format %q (expected text or json)\n", format)
		return 2
	}
	mode, cfg, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound status: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		return runLocalStatus(deps, cfg, explicitRepo, nowArg, format)
	}
	if err := requireGH(deps); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	repo, err := resolveRepo(deps, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound status: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	openIssues, err := fetchOpenIssues(deps, repo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound status: %v\n", err)
		return 1
	}

	byStatus := make(map[string][]Issue, len(statusIssueLabels))
	for _, iss := range openIssues {
		if iss.Number <= 0 {
			continue
		}
		for _, lbl := range statusIssueLabels {
			if hasLabel(iss, lbl) {
				byStatus[lbl] = append(byStatus[lbl], iss)
				break
			}
		}
	}

	activeNums := collectIssueNumbers(byStatus["status:in-progress"], byStatus["status:paused-quota"])
	branchDates := make(map[int][]branchTimestamp)
	if len(activeNums) > 0 {
		branchDates, err = fetchActiveBranchDates(deps, repo, activeNums)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound status: %v\n", err)
			return 1
		}
	}

	ttlRecords := evaluateSweepRecords(
		nowTime,
		cfg.LeaseTTLHours,
		cfg.QuotaPauseTTLHours,
		byStatus["status:in-progress"],
		byStatus["status:paused-quota"],
		branchDates,
	)
	ttlByNum := make(map[int]sweepRecord, len(ttlRecords))
	for _, rec := range ttlRecords {
		ttlByNum[rec.Number] = rec
	}

	seenIssues := make(map[int]bool)
	statusIssues := make([]StatusIssue, 0)
	for _, lbl := range statusIssueLabels {
		issues := byStatus[lbl]
		sort.Slice(issues, func(i, j int) bool { return issues[i].Number < issues[j].Number })
		for _, iss := range issues {
			if iss.Number <= 0 || seenIssues[iss.Number] {
				continue
			}
			seenIssues[iss.Number] = true

			assignees := make([]string, 0, len(iss.Assignees))
			for _, a := range iss.Assignees {
				if a.Login != "" {
					assignees = append(assignees, a.Login)
				}
			}

			si := StatusIssue{
				Number:    iss.Number,
				Status:    lbl,
				Assignees: assignees,
				Branch:    extractIssueBranch(iss, branchDates[iss.Number]),
				Title:     iss.Title,
			}
			if rec, ok := ttlByNum[iss.Number]; ok {
				si.Expired = rec.Expired
				si.TTLRemaining = formatTTLRemaining(nowTime, rec)
			}
			statusIssues = append(statusIssues, si)
		}
	}

	prs, err := fetchStatusPRs(deps, repo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound status: %v\n", err)
		return 1
	}

	report := StatusReport{
		Repo:         repo,
		Now:          nowTime.UTC().Format(time.RFC3339),
		Issues:       statusIssues,
		PullRequests: prs,
	}
	if deps.NextHint != nil {
		report.Next = deps.NextHint(report)
	}

	if format == "json" {
		enc := json.NewEncoder(deps.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound status: encode JSON: %v\n", err)
			return 2
		}
		return 0
	}

	renderStatusText(deps.Stdout, report)
	return 0
}

func fetchStatusPRs(deps Deps, repo string) ([]StatusPR, error) {
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"pr", "list",
		"--repo", repo,
		"--state", "open",
		"--limit", "100",
		"--json", "number,title,author,headRefName,labels,isDraft,url",
	)
	if err != nil {
		return nil, fmt.Errorf("gh pr list: %s", errMsg(err, errOut))
	}
	var rawPRs []ghPR
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &rawPRs); err != nil {
			return nil, fmt.Errorf("parse gh pr list: %w", err)
		}
	}

	prs := make([]StatusPR, 0)
	for _, pr := range rawPRs {
		labels := make([]string, 0, len(pr.Labels))
		matchedStatus := ""
		for _, l := range pr.Labels {
			if l.Name != "" {
				labels = append(labels, l.Name)
				if statusPRLabelSet[l.Name] && matchedStatus == "" {
					matchedStatus = l.Name
				}
			}
		}
		if matchedStatus == "" {
			continue
		}
		prs = append(prs, StatusPR{
			Number:      pr.Number,
			Title:       pr.Title,
			Author:      pr.Author.Login,
			HeadRefName: pr.HeadRefName,
			Status:      matchedStatus,
			IsDraft:     pr.IsDraft,
			URL:         pr.URL,
			Labels:      labels,
		})
	}
	sort.Slice(prs, func(i, j int) bool { return prs[i].Number < prs[j].Number })
	return prs, nil
}

func extractIssueBranch(iss Issue, branches []branchTimestamp) string {
	if len(branches) > 0 {
		return branches[len(branches)-1].Name
	}
	for i := len(iss.Comments) - 1; i >= 0; i-- {
		body := iss.Comments[i].Body
		if m := commentBranchRe.FindStringSubmatch(body); m != nil {
			return m[1]
		}
		if m := pauseBranchRe.FindStringSubmatch(body); m != nil && m[1] != "(none)" && !strings.HasPrefix(m[1], "#") {
			return m[1]
		}
	}
	return ""
}

func formatTTLRemaining(now time.Time, rec sweepRecord) string {
	if rec.Latest == nil {
		return "EXPIRED (no heartbeat)"
	}
	ttl := time.Duration(rec.TTLHours) * time.Hour
	remaining := rec.Latest.Add(ttl).Sub(now)
	if remaining < 0 {
		overdue := (-remaining).Round(time.Minute)
		return fmt.Sprintf("EXPIRED (%s overdue)", formatDurationCompact(overdue))
	}
	return formatDurationCompact(remaining.Round(time.Minute)) + " left"
}

func formatDurationCompact(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	if h > 0 {
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}

func renderStatusText(w io.Writer, rep StatusReport) {
	fmt.Fprintf(w, "Task Board Status: %s (as of %s)\n\n", rep.Repo, rep.Now)
	fmt.Fprintln(w, "Issues:")
	if len(rep.Issues) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "  ISSUE\tSTATUS\tASSIGNEE\tTTL\tBRANCH\tTITLE")
		for _, iss := range rep.Issues {
			assignee := "-"
			if len(iss.Assignees) > 0 {
				assignee = strings.Join(iss.Assignees, ",")
			}
			ttl := "-"
			if iss.TTLRemaining != "" {
				ttl = iss.TTLRemaining
			}
			branch := "-"
			if iss.Branch != "" {
				branch = iss.Branch
			}
			fmt.Fprintf(tw, "  #%d\t%s\t%s\t%s\t%s\t%s\n",
				iss.Number, iss.Status, assignee, ttl, branch, truncateText(iss.Title, 60))
		}
		_ = tw.Flush()
	}

	fmt.Fprintln(w, "\nPull Requests (review queue):")
	if len(rep.PullRequests) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "  PR\tSTATUS\tAUTHOR\tBRANCH\tTITLE")
		for _, pr := range rep.PullRequests {
			author := pr.Author
			if author == "" {
				author = "-"
			}
			fmt.Fprintf(tw, "  #%d\t%s\t@%s\t%s\t%s\n",
				pr.Number, pr.Status, author, pr.HeadRefName, truncateText(pr.Title, 60))
		}
		_ = tw.Flush()
	}
	if strings.TrimSpace(rep.Next) != "" {
		fmt.Fprintf(w, "\nNext: %s\n", rep.Next)
	}
}

func truncateText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func printStatusUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound status [--repo <owner/repo>] [--format text|json] [--now <ISO8601>]

Options:
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  --format <text|json> Output format (default 'text')
  --local              Force local .slophound/board.json mode
  --now <ISO8601>      Override current UTC timestamp for TTL calculation
  -h, --help           Show status usage
`)
}
