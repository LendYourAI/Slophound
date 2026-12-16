package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/prmeta"
)

var prClosingIssueRe = regexp.MustCompile(`(?im)\b(?:Closes|Fixes|Resolves)\s+#([1-9][0-9]*)\b`)

var prLifecycleLabels = []string{
	"status:ready", "status:in-progress", "status:needs-review", "status:changes-requested",
	"status:approved", "status:blocked", "status:blocked-human", "status:paused-quota",
}

type prCLIOpts struct {
	prArg, title, bodyFile, bodyText, proofPath, baseRef, headRef, repo, repoDir, format string
	ran, result, tests, seeds, notRun                                                    string
	hasBody, hasRan, hasResult, hasTests, hasSeeds, hasNotRun                            bool
	draft, skipPaths, dryRun, autoTrackNITs, deleteBranch                                bool
}

// PROpenResult describes the outcome of `slophound pr open`.
type PROpenResult struct {
	OK           bool     `json:"ok"`
	Action       string   `json:"action"`
	Repo         string   `json:"repo"`
	PRNumber     int      `json:"pr_number,omitempty"`
	PRURL        string   `json:"pr_url,omitempty"`
	Title        string   `json:"title"`
	Branch       string   `json:"branch"`
	Base         string   `json:"base"`
	Draft        bool     `json:"draft,omitempty"`
	DryRun       bool     `json:"dry_run,omitempty"`
	TargetLabel  string   `json:"target_label,omitempty"`
	SyncedIssues []int    `json:"synced_issues,omitempty"`
	MetaNotices  []string `json:"meta_notices,omitempty"`
}

// PRReadyResult describes the outcome of `slophound pr ready`.
type PRReadyResult struct {
	OK           bool     `json:"ok"`
	Repo         string   `json:"repo"`
	PRNumber     int      `json:"pr_number"`
	PRURL        string   `json:"pr_url,omitempty"`
	WasDraft     bool     `json:"was_draft"`
	BodySynced   bool     `json:"body_synced"`
	DryRun       bool     `json:"dry_run,omitempty"`
	SyncedIssues []int    `json:"synced_issues,omitempty"`
	MetaNotices  []string `json:"meta_notices,omitempty"`
}

// PRSyncBodyResult describes the outcome of `slophound pr sync-body`.
type PRSyncBodyResult struct {
	OK           bool   `json:"ok"`
	Repo         string `json:"repo"`
	PRNumber     int    `json:"pr_number"`
	PRURL        string `json:"pr_url,omitempty"`
	DryRun       bool   `json:"dry_run,omitempty"`
	Verification string `json:"verification,omitempty"`
	Body         string `json:"body,omitempty"`
}

// PRMergeResult describes the outcome of `slophound pr merge`.
type PRMergeResult struct {
	OK                 bool               `json:"ok"`
	BlockedHuman       bool               `json:"blocked_human,omitempty"`
	Repo               string             `json:"repo"`
	PRNumber           int                `json:"pr_number"`
	PRURL              string             `json:"pr_url,omitempty"`
	HeadRefName        string             `json:"head_ref_name,omitempty"`
	BaseRefName        string             `json:"base_ref_name,omitempty"`
	DryRun             bool               `json:"dry_run,omitempty"`
	Merged             bool               `json:"merged"`
	DeleteBranch       bool               `json:"delete_branch"`
	LocalBranchDeleted bool               `json:"local_branch_deleted,omitempty"`
	LocalBranchNote    string             `json:"local_branch_note,omitempty"`
	CIChecksTotal      int                `json:"ci_checks_total"`
	CIFailing          []string           `json:"ci_failing,omitempty"`
	CIPending          []string           `json:"ci_pending,omitempty"`
	ReviewGate         *prmeta.GateReport `json:"review_gate,omitempty"`
	AutoTrackedNITs    []string           `json:"auto_tracked_nits,omitempty"`
	TrackedNITIssue    int                `json:"tracked_nit_issue,omitempty"`
	UnblockedIssues    []int              `json:"unblocked_issues,omitempty"`
	Errors             []string           `json:"errors,omitempty"`
}

type prViewPayload struct {
	Number            int            `json:"number"`
	URL               string         `json:"url"`
	Title             string         `json:"title"`
	Body              string         `json:"body"`
	IsDraft           bool           `json:"isDraft"`
	HeadRefName       string         `json:"headRefName"`
	HeadRefOid        string         `json:"headRefOid"`
	BaseRefName       string         `json:"baseRefName"`
	Labels            []board.Label  `json:"labels"`
	StatusCheckRollup []prStatusItem `json:"statusCheckRollup"`
}

type prStatusItem struct {
	Typename, Name, Context, Status, Conclusion, State string
}

type prStrFlag struct {
	names      []string
	dst        *string
	set        *bool
	allowEmpty bool
}

type prBoolFlag struct {
	name string
	dst  *bool
	val  bool
}

func (a *App) runPR(args []string) int {
	if len(args) == 0 {
		printPRUsage(a.Stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		printPRUsage(a.Stdout)
		return 0
	case "open":
		return a.runPROpen(args[1:])
	case "ready":
		return a.runPRReady(args[1:])
	case "sync-body":
		return a.runPRSyncBody(args[1:])
	case "merge":
		return a.runPRMerge(args[1:])
	default:
		fmt.Fprintf(a.Stderr, "slophound pr: unknown subcommand %q\n", args[0])
		printPRUsage(a.Stderr)
		return 2
	}
}

func (a *App) parsePRSubArgs(sub string, args []string) (prCLIOpts, int) {
	opts := prCLIOpts{repoDir: ".", format: "text", deleteBranch: true}
	strFlags := []prStrFlag{
		{names: []string{"--repo", "-R"}, dst: &opts.repo},
		{names: []string{"--repo-dir"}, dst: &opts.repoDir},
		{names: []string{"--format"}, dst: &opts.format},
	}
	boolFlags := []prBoolFlag{{name: "--dry-run", dst: &opts.dryRun, val: true}}
	positional := &opts.prArg
	helpFn := printPRMergeUsage

	switch sub {
	case "open":
		positional, helpFn = nil, printPROpenUsage
		strFlags = append(strFlags,
			prStrFlag{names: []string{"--title"}, dst: &opts.title},
			prStrFlag{names: []string{"--body-file"}, dst: &opts.bodyFile},
			prStrFlag{names: []string{"--body"}, dst: &opts.bodyText, set: &opts.hasBody, allowEmpty: true},
			prStrFlag{names: []string{"--proof"}, dst: &opts.proofPath},
			prStrFlag{names: []string{"--base"}, dst: &opts.baseRef},
			prStrFlag{names: []string{"--head"}, dst: &opts.headRef},
		)
		boolFlags = append(boolFlags, prBoolFlag{"--draft", &opts.draft, true}, prBoolFlag{"--skip-paths", &opts.skipPaths, true})
	case "ready":
		helpFn = printPRReadyUsage
		strFlags = append(strFlags, prStrFlag{names: []string{"--proof"}, dst: &opts.proofPath}, prStrFlag{names: []string{"--base"}, dst: &opts.baseRef}, prStrFlag{names: []string{"--head"}, dst: &opts.headRef})
		boolFlags = append(boolFlags, prBoolFlag{"--skip-paths", &opts.skipPaths, true})
	case "sync-body":
		helpFn = printPRSyncBodyUsage
		strFlags = append(strFlags,
			prStrFlag{names: []string{"--proof"}, dst: &opts.proofPath},
			prStrFlag{names: []string{"--ran"}, dst: &opts.ran, set: &opts.hasRan},
			prStrFlag{names: []string{"--result"}, dst: &opts.result, set: &opts.hasResult},
			prStrFlag{names: []string{"--tests"}, dst: &opts.tests, set: &opts.hasTests},
			prStrFlag{names: []string{"--seeds"}, dst: &opts.seeds, set: &opts.hasSeeds},
			prStrFlag{names: []string{"--not-run"}, dst: &opts.notRun, set: &opts.hasNotRun},
		)
	case "merge":
		boolFlags = append(boolFlags, prBoolFlag{"--auto-track-nits", &opts.autoTrackNITs, true}, prBoolFlag{"--delete-branch", &opts.deleteBranch, true}, prBoolFlag{"--no-delete-branch", &opts.deleteBranch, false})
	}

	if code := a.parsePRFlags(sub, args, strFlags, boolFlags, &opts.format, positional, helpFn); code >= 0 {
		return opts, code
	}
	if sub == "open" {
		if strings.TrimSpace(opts.title) == "" {
			return opts, a.failPRUsage("open", "--title is required")
		}
		if opts.bodyFile != "" && opts.hasBody {
			return opts, a.failPRUsage("open", "--body and --body-file are mutually exclusive")
		}
	}
	return opts, -1
}

func (a *App) parsePRFlags(sub string, args []string, strFlags []prStrFlag, boolFlags []prBoolFlag, format, positional *string, helpFn func(io.Writer)) int {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			helpFn(a.Stdout)
			return 0
		}
		handled := false
		for _, bf := range boolFlags {
			if arg == bf.name {
				*bf.dst, handled = bf.val, true
				break
			}
		}
		if handled {
			continue
		}
		val, next, hasEq, ok := parseFlagArg(args, i)
		for _, sf := range strFlags {
			for _, name := range sf.names {
				if matchValueFlag(arg, name) {
					if !ok || (!sf.allowEmpty && strings.TrimSpace(val) == "") {
						return a.failPRUsage(sub, fmt.Sprintf("%s requires a value", name))
					}
					*sf.dst = val
					if sf.set != nil {
						*sf.set = true
					}
					if !hasEq {
						i = next
					}
					handled = true
					break
				}
			}
			if handled {
				break
			}
		}
		if handled {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return a.failPRUsage(sub, fmt.Sprintf("unknown option: %s", arg))
		}
		if positional == nil || *positional != "" {
			return a.failPRUsage(sub, fmt.Sprintf("unexpected argument: %s", arg))
		}
		*positional = arg
	}
	if *format != "text" && *format != "json" {
		return a.failPRUsage(sub, fmt.Sprintf("invalid --format %q (expected text or json)", *format))
	}
	return -1
}

func (a *App) failPRUsage(sub, msg string) int {
	fmt.Fprintf(a.Stderr, "slophound pr %s: %s\n", sub, msg)
	return 2
}

func readPRBodyInput(bodyFile, bodyText string, hasBody bool, stdin io.Reader) (string, int, error) {
	if hasBody {
		return strings.TrimPrefix(bodyText, "\xef\xbb\xbf"), 0, nil
	}
	if bodyFile == "-" || (bodyFile == "" && stdin != nil && stdin != os.Stdin) {
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			return "", 2, fmt.Errorf("read stdin: %w", err)
		}
		return strings.TrimPrefix(string(b), "\xef\xbb\xbf"), 0, nil
	}
	if bodyFile != "" {
		info, err := os.Stat(bodyFile)
		if err != nil || info.IsDir() {
			return "", 2, fmt.Errorf("--body-file not found: %s", bodyFile)
		}
		b, err := os.ReadFile(bodyFile)
		if err != nil {
			return "", 2, fmt.Errorf("read %s: %w", bodyFile, err)
		}
		return strings.TrimPrefix(string(b), "\xef\xbb\xbf"), 0, nil
	}
	return "", 2, fmt.Errorf("--body or --body-file is required")
}

func resolvePRRepoAndGH(deps board.Deps, explicitRepo string, allowDryOffline bool) (string, error) {
	if _, isExec := deps.Runner.(board.ExecRunner); isExec && !allowDryOffline {
		if _, err := exec.LookPath("gh"); err != nil {
			return "", fmt.Errorf("gh CLI is required")
		}
	}
	repo, err := board.ResolveRepo(deps, explicitRepo)
	if err != nil && allowDryOffline {
		if t := strings.TrimSpace(explicitRepo); t != "" {
			return t, nil
		}
		return "(dry-run)", nil
	}
	return repo, err
}

func fetchPRView(deps board.Deps, repo string, prNum int, fields string) (prViewPayload, error) {
	out, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "pr", "view", "--repo", repo, "--json", fields, "--", strconv.Itoa(prNum))
	if err != nil {
		return prViewPayload{}, fmt.Errorf("gh pr view #%d: %s", prNum, firstNonEmptyErrCLI(errOut, err))
	}
	var pr prViewPayload
	if err := json.Unmarshal(out, &pr); err != nil {
		return prViewPayload{}, fmt.Errorf("parse PR #%d JSON: %w", prNum, err)
	}
	if pr.Number <= 0 {
		pr.Number = prNum
	}
	return pr, nil
}

func findOpenPRForBranch(deps board.Deps, repo, branch string) (prViewPayload, bool, error) {
	out, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "pr", "list", "--repo", repo, "--head", branch, "--state", "open", "--json", "number,url,labels", "--")
	if err != nil {
		return prViewPayload{}, false, fmt.Errorf("gh pr list: %s", firstNonEmptyErrCLI(errOut, err))
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return prViewPayload{}, false, nil
	}
	var prs []prViewPayload
	if err := json.Unmarshal(out, &prs); err != nil {
		return prViewPayload{}, false, fmt.Errorf("parse gh pr list JSON: %w", err)
	}
	if len(prs) == 0 {
		return prViewPayload{}, false, nil
	}
	return prs[0], true, nil
}

func runGHPREditBody(deps board.Deps, repo string, prNum int, title, body string) error {
	args := []string{"pr", "edit", "--repo", repo}
	if title != "" {
		args = append(args, "--title", title)
	}
	args = append(args, "--body-file", "-", "--", strconv.Itoa(prNum))
	if _, errOut, err := deps.Runner.Run(deps.WorkDir, []byte(body), "gh", args...); err != nil {
		return fmt.Errorf("gh pr edit #%d: %s", prNum, firstNonEmptyErrCLI(errOut, err))
	}
	return nil
}

func syncLifecycleLabelNeedsReview(deps board.Deps, kind, repo string, num int, existing []board.Label, removeDefault bool) error {
	args := []string{kind, "edit", "--repo", repo}
	if len(existing) == 0 && removeDefault {
		args = append(args, "--remove-label", "status:in-progress")
	} else {
		for _, lbl := range prLifecycleLabels {
			if lbl != "status:needs-review" && hasLabelCLI(existing, lbl) {
				args = append(args, "--remove-label", lbl)
			}
		}
	}
	args = append(args, "--add-label", "status:needs-review", "--", strconv.Itoa(num))
	if _, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", args...); err != nil {
		return fmt.Errorf("gh %s edit #%d labels: %s", kind, num, firstNonEmptyErrCLI(errOut, err))
	}
	return nil
}

func syncClosingIssuesNeedsReview(deps board.Deps, repo string, issues []int) error {
	for _, issNum := range issues {
		issBytes, _, issErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "issue", "view", "--repo", repo, "--json", "state,labels", "--", strconv.Itoa(issNum))
		var existing []board.Label
		if issErr == nil && len(bytes.TrimSpace(issBytes)) > 0 {
			var iss board.Issue
			if err := json.Unmarshal(issBytes, &iss); err == nil {
				if strings.EqualFold(iss.State, "CLOSED") || hasLabelCLI(iss.Labels, "status:done") {
					continue
				}
				existing = iss.Labels
			}
		}
		if err := syncLifecycleLabelNeedsReview(deps, "issue", repo, issNum, existing, true); err != nil {
			return err
		}
	}
	return nil
}

func extractClosingIssuesCLI(body string) []int {
	matches := prClosingIssueRe.FindAllStringSubmatch(body, -1)
	seen := make(map[int]bool, len(matches))
	var nums []int
	for _, m := range matches {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && !seen[n] {
			seen[n] = true
			nums = append(nums, n)
		}
	}
	sort.Ints(nums)
	return nums
}

func detectBranchViaRunner(repoDir string, runner board.Runner) string {
	out, _, err := runner.Run(repoDir, nil, "git", "-C", repoDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	if b := strings.TrimSpace(string(out)); b != "" && b != "HEAD" {
		return b
	}
	return ""
}

func resolveLocalDiffBase(repoDir string, runner board.Runner, explicitBase, prBase string) string {
	if t := strings.TrimSpace(explicitBase); t != "" {
		if !gitCommitExistsViaRunner(repoDir, runner, t) && !strings.HasPrefix(t, "origin/") && gitCommitExistsViaRunner(repoDir, runner, "origin/"+t) {
			return "origin/" + t
		}
		return t
	}
	var cands []string
	if t := strings.TrimSpace(prBase); t != "" && isSafeGitRefCLI(t) {
		if !strings.HasPrefix(t, "origin/") {
			cands = append(cands, "origin/"+t)
		}
		cands = append(cands, t)
	}
	if out, _, err := runner.Run(repoDir, nil, "git", "-C", repoDir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		cands = append(cands, strings.TrimSpace(string(out)))
	}
	for _, cand := range append(cands, "origin/main", "main") {
		if gitCommitExistsViaRunner(repoDir, runner, cand) {
			return cand
		}
	}
	return ""
}

func gitCommitExistsViaRunner(repoDir string, runner board.Runner, ref string) bool {
	if !isSafeGitRefCLI(ref) {
		return false
	}
	_, _, err := runner.Run(repoDir, nil, "git", "-C", repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return err == nil
}

func cleanupLocalBranch(repoDir string, runner board.Runner, branch string) (bool, string) {
	b := strings.TrimSpace(branch)
	if !isSafeGitRefCLI(b) || b == "main" || b == "master" {
		return false, "skipped protected or empty branch"
	}
	if detectBranchViaRunner(repoDir, runner) == b {
		return false, "skipped (currently checked out)"
	}
	if _, _, err := runner.Run(repoDir, nil, "git", "-C", repoDir, "show-ref", "--verify", "--quiet", "--", "refs/heads/"+b); err != nil {
		return false, "local branch not present"
	}
	if _, errOut, err := runner.Run(repoDir, nil, "git", "-C", repoDir, "branch", "-D", "--", b); err != nil {
		return false, "local branch delete skipped: " + firstNonEmptyErrCLI(errOut, err)
	}
	return true, "deleted"
}

func parsePRURLNumber(raw string) (string, int, error) {
	lines := strings.FieldsFunc(strings.ReplaceAll(raw, "\r\n", "\n"), func(r rune) bool { return r == '\n' })
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			if idx := strings.LastIndex(t, "/"); idx >= 0 && idx+1 < len(t) {
				if n, err := strconv.Atoi(t[idx+1:]); err == nil && n > 0 {
					return t, n, nil
				}
			}
			return "", 0, fmt.Errorf("unexpected PR URL %q", t)
		}
	}
	return "", 0, fmt.Errorf("empty output from gh pr create")
}
