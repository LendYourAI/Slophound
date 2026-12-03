package board

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var exportIssueURLRe = regexp.MustCompile(`/issues/([1-9][0-9]*)\b`)

// ExportOptions configures `slophound board export-github`.
type ExportOptions struct {
	Repo   string
	DryRun bool
	Format string
}

// ExportItem describes one local item exported (or previewed) to GitHub.
type ExportItem struct {
	LocalNumber int    `json:"local_number"`
	SliceID     string `json:"slice_id,omitempty"`
	GitHubIssue int    `json:"github_issue"`
	Title       string `json:"title"`
	Label       string `json:"label"`
	Closed      bool   `json:"closed,omitempty"`
	URL         string `json:"url,omitempty"`
}

// ExportResult summarizes a `board export-github` execution.
type ExportResult struct {
	DryRun   bool         `json:"dry_run"`
	Repo     string       `json:"repo"`
	Exported []ExportItem `json:"exported"`
	Skipped  int          `json:"skipped"`
}

// RunExportGitHub parses `slophound board export-github` flags and runs the export.
func RunExportGitHub(args []string, deps Deps) int {
	deps = deps.withDefaults()
	opts := ExportOptions{Format: "text"}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printExportUsage(deps.Stdout)
			return 0
		case arg == "--dry-run":
			opts.DryRun = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound board export-github: %s requires a value\n", arg)
				return 2
			}
			opts.Repo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			opts.Repo = strings.TrimPrefix(arg, "--repo=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound board export-github: --format requires a value")
				return 2
			}
			opts.Format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			opts.Format = strings.TrimPrefix(arg, "--format=")
		default:
			fmt.Fprintf(deps.Stderr, "slophound board export-github: unknown option: %s\n", arg)
			return 2
		}
	}

	if opts.Format != "text" && opts.Format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound board export-github: invalid --format %q (expected text or json)\n", opts.Format)
		return 2
	}

	res, err := ExportGitHub(deps, opts)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board export-github: %v\n", err)
		return 1
	}

	if opts.Format == "json" {
		enc := json.NewEncoder(deps.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound board export-github: encode JSON: %v\n", err)
			return 2
		}
		return 0
	}

	mode := "exported"
	if res.DryRun {
		mode = "dry-run"
	}
	fmt.Fprintf(deps.Stdout, "slophound board export-github (%s, repo=%s): %d exported, %d skipped\n",
		mode, res.Repo, len(res.Exported), res.Skipped)
	for _, it := range res.Exported {
		if res.DryRun {
			fmt.Fprintf(deps.Stdout, "  [dry-run] local #%d -> #%d [%s] %s\n", it.LocalNumber, it.GitHubIssue, it.Label, it.Title)
		} else {
			fmt.Fprintf(deps.Stdout, "  local #%d -> #%d [%s] %s\n", it.LocalNumber, it.GitHubIssue, it.Label, it.Title)
		}
	}
	return 0
}

// ExportGitHub promotes unexported items in .slophound/board.json to GitHub Issues idempotently.
func ExportGitHub(deps Deps, opts ExportOptions) (ExportResult, error) {
	deps = deps.withDefaults()
	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		return ExportResult{}, err
	}
	if !found {
		return ExportResult{}, fmt.Errorf("no local board found at %s", LocalBoardRelPath)
	}

	repo, err := resolveExportRepo(deps, lb, opts.Repo, opts.DryRun)
	if err != nil {
		return ExportResult{}, err
	}

	if !opts.DryRun {
		ensureExportLabels(deps, repo)
	}

	localToGH := make(map[int]int, len(lb.Items))
	maxExported := 0
	for _, it := range lb.Items {
		if it.ExportedIssue != nil && *it.ExportedIssue > 0 {
			localToGH[it.Number] = *it.ExportedIssue
			if *it.ExportedIssue > maxExported {
				maxExported = *it.ExportedIssue
			}
		}
	}

	nextDryID := 1001
	if maxExported >= nextDryID {
		nextDryID = maxExported + 1
	}

	order := topoSortLocalItems(lb.Items)
	res := ExportResult{
		DryRun:   opts.DryRun,
		Repo:     repo,
		Exported: make([]ExportItem, 0),
	}

	for _, idx := range order {
		it := &lb.Items[idx]
		if it.ExportedIssue != nil && *it.ExportedIssue > 0 {
			res.Skipped++
			continue
		}

		body := buildExportBody(*it, localToGH)
		statusLabel := "status:" + it.Status

		if opts.DryRun {
			ghNum := nextDryID
			nextDryID++
			localToGH[it.Number] = ghNum
			res.Exported = append(res.Exported, ExportItem{
				LocalNumber: it.Number,
				SliceID:     it.SliceID,
				GitHubIssue: ghNum,
				Title:       it.Title,
				Label:       statusLabel,
				Closed:      it.Status == LocalStatusDone,
			})
			continue
		}

		createArgs := []string{
			"issue", "create",
			"--repo", repo,
			"--title", it.Title,
			"--label", statusLabel,
		}
		for _, lbl := range it.Labels {
			if lbl != "" && !strings.HasPrefix(lbl, "status:") {
				createArgs = append(createArgs, "--label", lbl)
			}
		}
		createArgs = append(createArgs, "--body-file", "-")

		out, errOut, err := deps.Runner.Run(deps.WorkDir, []byte(body), "gh", createArgs...)
		if err != nil {
			return res, fmt.Errorf("create issue for local #%d (%s): %s", it.Number, it.Title, errMsg(err, errOut))
		}
		issueURL := strings.TrimSpace(string(out))
		ghNum := parseExportIssueNumber(issueURL)
		if ghNum <= 0 {
			return res, fmt.Errorf("create issue for local #%d returned unexpected output %q", it.Number, issueURL)
		}

		numCopy := ghNum
		ts := deps.Now().UTC().Format(time.RFC3339)
		it.ExportedIssue = &numCopy
		it.ExportedRepo = repo
		it.UpdatedAt = ts
		lb.UpdatedAt = ts
		localToGH[it.Number] = ghNum

		if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
			return res, fmt.Errorf("persist exported issue #%d for local #%d: %w", ghNum, it.Number, err)
		}

		closed := false
		if it.Status == LocalStatusDone {
			if _, cErrOut, cErr := deps.Runner.Run(
				deps.WorkDir, nil,
				"gh", "issue", "close", strconv.Itoa(ghNum), "--repo", repo,
			); cErr != nil {
				return res, fmt.Errorf("close exported issue #%d for local #%d: %s", ghNum, it.Number, errMsg(cErr, cErrOut))
			}
			closed = true
		}

		res.Exported = append(res.Exported, ExportItem{
			LocalNumber: it.Number,
			SliceID:     it.SliceID,
			GitHubIssue: ghNum,
			Title:       it.Title,
			Label:       statusLabel,
			Closed:      closed,
			URL:         issueURL,
		})
	}

	return res, nil
}

func resolveExportRepo(deps Deps, lb LocalBoard, explicit string, dryRun bool) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		return validateOwnerRepo(explicit)
	}
	if !dryRun {
		if err := requireGH(deps); err != nil {
			return "", err
		}
		if repo, err := resolveRepo(deps, ""); err == nil {
			return repo, nil
		}
		if lb.Repo != "" && lb.Repo != "local" {
			if repo, err := validateOwnerRepo(lb.Repo); err == nil {
				return repo, nil
			}
		}
		return "", fmt.Errorf("unable to determine GitHub repository; pass --repo <owner/repo>")
	}

	if out, _, err := runGit(deps, "remote", "get-url", "origin"); err == nil {
		u := strings.TrimSpace(string(out))
		if m := githubURLRe.FindStringSubmatch(u); m != nil {
			return m[1] + "/" + m[2], nil
		}
	}
	if lb.Repo != "" && lb.Repo != "local" {
		if repo, err := validateOwnerRepo(lb.Repo); err == nil {
			return repo, nil
		}
	}
	return "(dry-run)", nil
}

func ensureExportLabels(deps Deps, repo string) {
	labels := []struct{ name, color, desc string }{
		{"status:ready", "0E8A16", "Unclaimed slice ready for pickup"},
		{"status:in-progress", "1D76DB", "Actively worked with 3h lease"},
		{"status:paused-quota", "FBCA04", "Paused on AI quota window with 6h hold"},
		{"status:needs-review", "D93F0B", "Ready for independent second-AI PR review"},
		{"status:blocked", "6E7781", "Waiting on prerequisite dependency issues"},
		{"status:done", "5319E7", "Completed and merged to main"},
	}
	for _, lbl := range labels {
		_, _, _ = deps.Runner.Run(
			deps.WorkDir, nil,
			"gh", "label", "create", lbl.name,
			"--repo", repo,
			"--color", lbl.color,
			"--description", lbl.desc,
			"--force",
		)
	}
}

func parseExportIssueNumber(out string) int {
	if m := exportIssueURLRe.FindStringSubmatch(out); m != nil {
		n, err := strconv.Atoi(m[1])
		if err == nil && n > 0 {
			return n
		}
	}
	if n, err := parsePosInt(strings.TrimPrefix(strings.TrimSpace(out), "#")); err == nil {
		return n
	}
	return 0
}

func printExportUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound board export-github [--dry-run] [--repo <owner/repo>] [--format text|json]

Options:
  --dry-run             Preview export mapping without creating GitHub issues
  --repo <owner/repo>   Target GitHub repository (defaults to origin remote)
  --format <text|json>  Output format (default 'text')
  -h, --help            Show export-github usage
`)
}
