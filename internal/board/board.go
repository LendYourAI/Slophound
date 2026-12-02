package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

// Runner executes external commands (git, gh) without shell interpolation.
type Runner interface {
	Run(dir string, stdin []byte, name string, args ...string) (stdout []byte, stderr []byte, err error)
}

// ExecRunner executes commands via os/exec.Command.
type ExecRunner struct{}

// Run executes name with args in dir, optionally passing stdin.
func (ExecRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.Command(name, args...)
	if strings.TrimSpace(dir) != "" {
		cmd.Dir = dir
	}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

// Deps holds injectable dependencies for deterministic testing.
type Deps struct {
	Runner  Runner
	Stdout  io.Writer
	Stderr  io.Writer
	WorkDir string
	Now     func() time.Time
}

func (d Deps) withDefaults() Deps {
	if d.Runner == nil {
		d.Runner = ExecRunner{}
	}
	if d.Stdout == nil {
		d.Stdout = io.Discard
	}
	if d.Stderr == nil {
		d.Stderr = io.Discard
	}
	if strings.TrimSpace(d.WorkDir) == "" {
		d.WorkDir = "."
	}
	if d.Now == nil {
		d.Now = func() time.Time { return time.Now().UTC() }
	}
	return d
}

// Issue models the subset of GitHub issue fields returned by `gh issue list/view`.
type Issue struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body,omitempty"`
	Assignees []User    `json:"assignees"`
	Labels    []Label   `json:"labels"`
	Comments  []Comment `json:"comments"`
}

// User models a GitHub user object.
type User struct {
	Login string `json:"login"`
}

// Label models a GitHub label object.
type Label struct {
	Name string `json:"name"`
}

// Comment models a GitHub issue comment.
type Comment struct {
	CreatedAt string `json:"createdAt"`
	Body      string `json:"body"`
}

type apiBranch struct {
	Name   string `json:"name"`
	Commit struct {
		Commit struct {
			Committer struct {
				Date string `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

var (
	branchIssueRe = regexp.MustCompile(`^[^/]+/([0-9]+)-`)
	branchNameRe  = regexp.MustCompile(`^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$`)
	titlePrefixRe = regexp.MustCompile(`(?i)^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)(\([^)]*\))?:\s*`)
	nonSlugRe     = regexp.MustCompile(`[^a-z0-9]+`)
	githubURLRe   = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(?:\.git)?/?$`)
)

var allowedBranchTypes = map[string]bool{
	"feat":     true,
	"fix":      true,
	"refactor": true,
	"perf":     true,
	"test":     true,
	"docs":     true,
	"build":    true,
	"ci":       true,
	"chore":    true,
	"revert":   true,
}

var heartbeatMarkers = []string{
	"Claimed-By:",
	"/ping",
	"Status: status:paused-quota",
}

// RunSweep parses `slophound sweep` arguments and executes a stale-lease sweep.
func RunSweep(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var nowArg, explicitRepo string
	var dryRun bool

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printSweepUsage(deps.Stdout)
			return 0
		case arg == "--dry-run":
			dryRun = true
		case arg == "--now":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound sweep: --now requires a value")
				return 2
			}
			nowArg = args[i+1]
			i++
		case strings.HasPrefix(arg, "--now="):
			nowArg = strings.TrimPrefix(arg, "--now=")
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound sweep: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		default:
			fmt.Fprintf(deps.Stderr, "slophound sweep: unknown argument: %s\n", arg)
			return 2
		}
	}

	return execSweep(deps, explicitRepo, nowArg, dryRun)
}

func execSweep(deps Deps, explicitRepo, nowArg string, dryRun bool) int {
	if err := requireGH(deps); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	repo, err := resolveRepo(deps, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	cfg, err := config.Load(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
		return 2
	}
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	inProg, err := fetchIssuesByLabel(deps, repo, "status:in-progress")
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
		return 1
	}
	paused, err := fetchIssuesByLabel(deps, repo, "status:paused-quota")
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
		return 1
	}

	activeNums := collectIssueNumbers(inProg, paused)
	if len(activeNums) == 0 {
		fmt.Fprintln(deps.Stdout, "slophound sweep: no expired claims found")
		return 0
	}

	branchDates, err := fetchActiveBranchDates(deps, repo, activeNums)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
		return 1
	}

	records := evaluateSweepRecords(nowTime, cfg.LeaseTTLHours, cfg.QuotaPauseTTLHours, inProg, paused, branchDates)
	expiredCount := 0
	for _, rec := range records {
		if !rec.Expired {
			continue
		}
		expiredCount++
		var auditMsg string
		if len(rec.Branches) > 0 {
			auditMsg = fmt.Sprintf(
				"Lease expired after inactivity (> %dh with no branch push or /ping). Returning to status:ready. Prior WIP branch(es): %s.",
				rec.TTLHours,
				strings.Join(rec.Branches, ","),
			)
		} else {
			auditMsg = fmt.Sprintf(
				"Lease expired after inactivity (> %dh with no branch push or /ping). Returning to status:ready. Prior WIP branch/PR (if any) remains available for reference.",
				rec.TTLHours,
			)
		}

		if dryRun {
			branchStr := "none"
			if len(rec.Branches) > 0 {
				branchStr = strings.Join(rec.Branches, ",")
			}
			fmt.Fprintf(deps.Stdout, "[dry-run] would expire #%d (%s, branches=%s)\n", rec.Number, rec.StatusLabel, branchStr)
			continue
		}

		if err := postIssueComment(deps, repo, rec.Number, auditMsg); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
			return 1
		}

		editArgs := []string{
			"issue", "edit", strconv.Itoa(rec.Number),
			"--repo", repo,
			"--remove-label", rec.StatusLabel,
			"--add-label", "status:ready",
		}
		for _, login := range rec.Assignees {
			if login != "" {
				editArgs = append(editArgs, "--remove-assignee", login)
			}
		}
		if _, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", editArgs...); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: gh issue edit #%d: %s\n", rec.Number, errMsg(err, errOut))
			return 1
		}
		fmt.Fprintf(deps.Stdout, "slophound sweep: expired #%d -> status:ready\n", rec.Number)
	}

	if expiredCount == 0 {
		fmt.Fprintln(deps.Stdout, "slophound sweep: no expired claims found")
	}
	return 0
}

// RunClaim parses `slophound claim` arguments and claims a status:ready issue.
func RunClaim(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var issueArg, explicitSlug, nowArg, explicitRepo string
	branchType := "feat"
	agentName := "slophound"
	baseBranch := "main"
	noSweep := false
	resume := false
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printClaimUsage(deps.Stdout)
				return 0
			case arg == "--no-sweep":
				noSweep = true
				continue
			case arg == "--resume":
				resume = true
				continue
			case arg == "--type":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --type requires a value")
					return 2
				}
				branchType = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--type="):
				branchType = strings.TrimPrefix(arg, "--type=")
				continue
			case arg == "--slug":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --slug requires a value")
					return 2
				}
				explicitSlug = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--slug="):
				explicitSlug = strings.TrimPrefix(arg, "--slug=")
				continue
			case arg == "--agent":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --agent requires a value")
					return 2
				}
				agentName = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--agent="):
				agentName = strings.TrimPrefix(arg, "--agent=")
				continue
			case arg == "--base":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --base requires a value")
					return 2
				}
				baseBranch = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--base="):
				baseBranch = strings.TrimPrefix(arg, "--base=")
				continue
			case arg == "--now":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --now requires a value")
					return 2
				}
				nowArg = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--now="):
				nowArg = strings.TrimPrefix(arg, "--now=")
				continue
			case arg == "--repo" || arg == "-R":
				if i+1 >= len(args) {
					fmt.Fprintf(deps.Stderr, "slophound claim: %s requires a value\n", arg)
					return 2
				}
				explicitRepo = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--repo="):
				explicitRepo = strings.TrimPrefix(arg, "--repo=")
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(deps.Stderr, "slophound claim: unknown option: %s\n", arg)
				return 2
			}
		}

		if issueArg == "" {
			issueArg = arg
		} else {
			fmt.Fprintf(deps.Stderr, "slophound claim: unexpected argument: %s\n", arg)
			return 2
		}
	}

	issueNum, err := parsePosInt(issueArg)
	if err != nil {
		fmt.Fprintln(deps.Stderr, "slophound claim: issue number must be a positive integer")
		return 2
	}
	if !allowedBranchTypes[branchType] {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --type: %s\n", branchType)
		return 2
	}
	if strings.TrimSpace(baseBranch) == "" {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --base branch: %s\n", baseBranch)
		return 2
	}
	if _, _, err := runGit(deps, "check-ref-format", "--branch", baseBranch); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --base branch: %s\n", baseBranch)
		return 2
	}
	if explicitSlug != "" {
		candidate := fmt.Sprintf("%s/%d-%s", branchType, issueNum, explicitSlug)
		if !IsValidBranchName(candidate) {
			fmt.Fprintf(deps.Stderr, "slophound claim: invalid branch name %s (must be kebab-case and <=60 chars)\n", candidate)
			return 2
		}
	}
	if _, _, err := runGit(deps, "rev-parse", "--is-inside-work-tree"); err != nil {
		fmt.Fprintln(deps.Stderr, "slophound claim: must be run inside a git working tree")
		return 2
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
	cfg, err := config.Load(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 2
	}
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	if !noSweep {
		if rc := execSweep(deps, repo, nowTime.UTC().Format(time.RFC3339), false); rc != 0 {
			return rc
		}
	}

	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "view", strconv.Itoa(issueNum),
		"--repo", repo,
		"--json", "number,title,assignees,labels,body",
	)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: gh issue view #%d: %s\n", issueNum, errMsg(err, errOut))
		return 1
	}

	var iss Issue
	if err := json.Unmarshal(out, &iss); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid issue JSON: %v\n", err)
		return 2
	}

	if ok, reason := canClaimIssue(iss); !ok {
		fmt.Fprintf(deps.Stderr, "slophound claim: cannot claim #%d (%s)\n", issueNum, reason)
		return 1
	}

	var branchName string
	if explicitSlug != "" {
		branchName = fmt.Sprintf("%s/%d-%s", branchType, issueNum, explicitSlug)
	} else {
		slug, err := deriveSlug(iss.Title, branchType, issueNum)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
			return 2
		}
		branchName = fmt.Sprintf("%s/%d-%s", branchType, issueNum, slug)
	}

	if !IsValidBranchName(branchName) {
		fmt.Fprintf(deps.Stderr, "slophound claim: derived invalid branch name: %s\n", branchName)
		return 2
	}

	if !resume {
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: local branch %s already exists (pass --resume to check it out)\n", branchName)
			return 1
		}
	}

	refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", baseBranch, baseBranch)
	if _, _, err := runGit(deps, "fetch", "origin", "--", refspec); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: git fetch origin %s failed\n", baseBranch)
		return 1
	}

	if resume {
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			if _, errOut, err := runGit(deps, "checkout", "--", branchName); err != nil {
				fmt.Fprintf(deps.Stderr, "slophound claim: git checkout %s: %s\n", branchName, errMsg(err, errOut))
				return 1
			}
		} else {
			brRefspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", branchName, branchName)
			_, _, _ = runGit(deps, "fetch", "origin", "--", brRefspec)
			if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branchName); err == nil {
				if _, errOut, err := runGit(deps, "checkout", "-b", branchName, "--track", "origin/"+branchName); err != nil {
					fmt.Fprintf(deps.Stderr, "slophound claim: git checkout -b %s: %s\n", branchName, errMsg(err, errOut))
					return 1
				}
			} else {
				if _, errOut, err := runGit(deps, "checkout", "-b", branchName, "origin/"+baseBranch); err != nil {
					fmt.Fprintf(deps.Stderr, "slophound claim: git checkout -b %s: %s\n", branchName, errMsg(err, errOut))
					return 1
				}
			}
		}
	} else {
		if _, errOut, err := runGit(deps, "checkout", "-b", branchName, "origin/"+baseBranch); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: git checkout -b %s: %s\n", branchName, errMsg(err, errOut))
			return 1
		}
	}

	if _, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "edit", strconv.Itoa(issueNum),
		"--repo", repo,
		"--add-assignee", "@me",
		"--remove-label", "status:ready",
		"--add-label", "status:in-progress",
	); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: gh issue edit #%d: %s\n", issueNum, errMsg(err, errOut))
		return 1
	}

	ghLogin := "me"
	if userOut, _, uErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "user", "--jq", ".login"); uErr == nil {
		if trimmed := strings.TrimSpace(string(userOut)); trimmed != "" {
			ghLogin = trimmed
		}
	}

	leaseExpires := nowTime.UTC().Add(time.Duration(cfg.LeaseTTLHours) * time.Hour).Format(time.RFC3339)
	claimComment := fmt.Sprintf("Claimed-By: @%s (%s)\nBranch: %s\nLease-Expires: %s", ghLogin, agentName, branchName, leaseExpires)
	if err := postIssueComment(deps, repo, issueNum, claimComment); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound claim: claimed #%d on branch %s (expires %s)\n", issueNum, branchName, leaseExpires)
	return 0
}

// RunPing parses `slophound ping` arguments and posts a /ping heartbeat comment.
func RunPing(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var issueArg, explicitRepo string
	var noteParts []string
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printPingUsage(deps.Stdout)
				return 0
			case arg == "--repo" || arg == "-R":
				if i+1 >= len(args) {
					fmt.Fprintf(deps.Stderr, "slophound ping: %s requires a value\n", arg)
					return 2
				}
				explicitRepo = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--repo="):
				explicitRepo = strings.TrimPrefix(arg, "--repo=")
				continue
			case strings.HasPrefix(arg, "-") && issueArg == "":
				fmt.Fprintf(deps.Stderr, "slophound ping: unknown option: %s\n", arg)
				return 2
			}
		}

		if issueArg == "" {
			issueArg = arg
		} else {
			noteParts = append(noteParts, arg)
		}
	}

	issueNum, err := parsePosInt(issueArg)
	if err != nil {
		fmt.Fprintln(deps.Stderr, "slophound ping: issue number must be a positive integer")
		return 2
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

	note := strings.Join(noteParts, " ")
	if note == "" {
		note = fmt.Sprintf("working on issue #%d", issueNum)
	}
	pingBody := "/ping — active: " + note
	if err := postIssueComment(deps, repo, issueNum, pingBody); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound ping: renewed lease on #%d\n", issueNum)
	return 0
}

// RunPause parses `slophound pause` arguments and transitions an issue to status:paused-quota.
func RunPause(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var issueArg, completed, nextStep, verification, prArg, branchName, nowArg, explicitRepo string
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printPauseUsage(deps.Stdout)
				return 0
			case arg == "--completed":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound pause: --completed requires a value")
					return 2
				}
				completed = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--completed="):
				completed = strings.TrimPrefix(arg, "--completed=")
				continue
			case arg == "--next":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound pause: --next requires a value")
					return 2
				}
				nextStep = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--next="):
				nextStep = strings.TrimPrefix(arg, "--next=")
				continue
			case arg == "--verification":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound pause: --verification requires a value")
					return 2
				}
				verification = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--verification="):
				verification = strings.TrimPrefix(arg, "--verification=")
				continue
			case arg == "--pr":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound pause: --pr requires a value")
					return 2
				}
				prArg = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--pr="):
				prArg = strings.TrimPrefix(arg, "--pr=")
				continue
			case arg == "--branch":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound pause: --branch requires a value")
					return 2
				}
				branchName = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--branch="):
				branchName = strings.TrimPrefix(arg, "--branch=")
				continue
			case arg == "--now":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound pause: --now requires a value")
					return 2
				}
				nowArg = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--now="):
				nowArg = strings.TrimPrefix(arg, "--now=")
				continue
			case arg == "--repo" || arg == "-R":
				if i+1 >= len(args) {
					fmt.Fprintf(deps.Stderr, "slophound pause: %s requires a value\n", arg)
					return 2
				}
				explicitRepo = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--repo="):
				explicitRepo = strings.TrimPrefix(arg, "--repo=")
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(deps.Stderr, "slophound pause: unknown option: %s\n", arg)
				return 2
			}
		}

		if issueArg == "" {
			issueArg = arg
		} else {
			fmt.Fprintf(deps.Stderr, "slophound pause: unexpected argument: %s\n", arg)
			return 2
		}
	}

	issueNum, err := parsePosInt(issueArg)
	if err != nil {
		fmt.Fprintln(deps.Stderr, "slophound pause: issue number must be a positive integer")
		return 2
	}
	if completed == "" || nextStep == "" || verification == "" {
		fmt.Fprintln(deps.Stderr, "slophound pause: --completed, --next, and --verification are required")
		return 2
	}
	var prNum int
	if prArg != "" {
		prArg = strings.TrimPrefix(prArg, "#")
		prNum, err = parsePosInt(prArg)
		if err != nil {
			fmt.Fprintln(deps.Stderr, "slophound pause: --pr must be a positive integer")
			return 2
		}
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
	cfg, err := config.Load(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: %v\n", err)
		return 2
	}
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: invalid --now timestamp: %s\n", nowArg)
		return 2
	}
	holdUntil := nowTime.UTC().Add(time.Duration(cfg.QuotaPauseTTLHours) * time.Hour).Format(time.RFC3339)

	if branchName == "" {
		if brOut, _, brErr := runGit(deps, "rev-parse", "--abbrev-ref", "HEAD"); brErr == nil {
			br := strings.TrimSpace(string(brOut))
			if br != "HEAD" {
				branchName = br
			}
		}
	}

	var branchPRRef string
	switch {
	case branchName != "" && prNum > 0:
		branchPRRef = fmt.Sprintf("%s (#%d)", branchName, prNum)
	case branchName != "":
		branchPRRef = branchName
	case prNum > 0:
		branchPRRef = fmt.Sprintf("#%d", prNum)
	default:
		branchPRRef = "(none)"
	}

	if _, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "edit", strconv.Itoa(issueNum),
		"--repo", repo,
		"--remove-label", "status:in-progress",
		"--add-label", "status:paused-quota",
	); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: gh issue edit #%d: %s\n", issueNum, errMsg(err, errOut))
		return 1
	}

	pauseBody := fmt.Sprintf(
		"Status: status:paused-quota (hold extended +%dh to %s)\nBranch / Draft PR: %s\nCompleted: %s\nNext Step: %s\nVerification State: %s",
		cfg.QuotaPauseTTLHours, holdUntil, branchPRRef, completed, nextStep, verification,
	)
	if err := postIssueComment(deps, repo, issueNum, pauseBody); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound pause: paused #%d under status:paused-quota until %s\n", issueNum, holdUntil)
	return 0
}

// IsValidBranchName validates conventional Slophound branch naming (<= 60 chars).
func IsValidBranchName(branch string) bool {
	return len(branch) > 0 && len(branch) <= 60 && branchNameRe.MatchString(branch)
}

// ResolveRepo determines the target GitHub owner/repo from explicit input, git origin remote, or `gh repo view`.
func ResolveRepo(deps Deps, explicit string) (string, error) {
	return resolveRepo(deps.withDefaults(), explicit)
}

func resolveRepo(deps Deps, explicit string) (string, error) {
	if explicit != "" {
		if strings.HasPrefix(explicit, "-") || strings.ContainsAny(explicit, " \t\r\n") || strings.Count(explicit, "/") != 1 {
			return "", fmt.Errorf("invalid --repo value (expected owner/repo): %s", explicit)
		}
		parts := strings.SplitN(explicit, "/", 2)
		if parts[0] == "" || parts[1] == "" {
			return "", fmt.Errorf("invalid --repo value (expected owner/repo): %s", explicit)
		}
		return explicit, nil
	}

	if out, _, err := runGit(deps, "remote", "get-url", "origin"); err == nil {
		u := strings.TrimSpace(string(out))
		if m := githubURLRe.FindStringSubmatch(u); m != nil {
			return m[1] + "/" + m[2], nil
		}
	}

	if out, _, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner"); err == nil {
		repo := strings.TrimSpace(string(out))
		if repo != "" {
			return repo, nil
		}
	}

	return "", errors.New("unable to determine GitHub repository; pass --repo <owner/repo>")
}

func requireGH(deps Deps) error {
	if _, ok := deps.Runner.(ExecRunner); ok {
		if _, err := exec.LookPath("gh"); err != nil {
			return errors.New("gh CLI is required for task-board commands")
		}
	}
	return nil
}

func runGit(deps Deps, args ...string) ([]byte, []byte, error) {
	fullArgs := append([]string{"-C", deps.WorkDir}, args...)
	return deps.Runner.Run(deps.WorkDir, nil, "git", fullArgs...)
}

func postIssueComment(deps Deps, repo string, issueNum int, body string) error {
	_, errOut, err := deps.Runner.Run(
		deps.WorkDir,
		[]byte(body+"\n"),
		"gh", "issue", "comment", strconv.Itoa(issueNum), "--repo", repo, "--body-file", "-",
	)
	if err != nil {
		return fmt.Errorf("failed to post comment on issue #%d: %s", issueNum, errMsg(err, errOut))
	}
	return nil
}

func fetchIssuesByLabel(deps Deps, repo, label string) ([]Issue, error) {
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "list",
		"--repo", repo,
		"--state", "open",
		"--label", label,
		"--limit", "100",
		"--json", "number,title,assignees,labels,comments",
	)
	if err != nil {
		return nil, fmt.Errorf("gh issue list (%s): %s", label, errMsg(err, errOut))
	}
	var issues []Issue
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(out, &issues); err != nil {
		return nil, fmt.Errorf("parse gh issue list (%s): %w", label, err)
	}
	return issues, nil
}

func collectIssueNumbers(groups ...[]Issue) map[int]bool {
	nums := make(map[int]bool)
	for _, g := range groups {
		for _, iss := range g {
			if iss.Number > 0 {
				nums[iss.Number] = true
			}
		}
	}
	return nums
}

type branchTimestamp struct {
	Name string
	Date *time.Time
}

func fetchActiveBranchDates(deps Deps, repo string, activeNums map[int]bool) (map[int][]branchTimestamp, error) {
	out, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "--paginate", "repos/"+repo+"/branches")
	if err != nil {
		return nil, fmt.Errorf("gh api branches: %s", errMsg(err, errOut))
	}
	branches, err := parsePaginatedBranches(out)
	if err != nil {
		return nil, err
	}

	result := make(map[int][]branchTimestamp)
	for _, br := range branches {
		m := branchIssueRe.FindStringSubmatch(br.Name)
		if m == nil {
			continue
		}
		num, convErr := strconv.Atoi(m[1])
		if convErr != nil || !activeNums[num] {
			continue
		}

		cdate := br.Commit.Commit.Committer.Date
		if cdate == "" {
			cdate = br.Commit.Committer.Date
		}
		if cdate == "" {
			encoded := encodeRefPath(br.Name)
			if cOut, _, cErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "repos/"+repo+"/commits/"+encoded); cErr == nil {
				cdate = extractCommitDate(cOut)
			}
		}
		var parsed *time.Time
		if dt, ok := parseISO8601(cdate); ok {
			parsed = &dt
		}
		result[num] = append(result[num], branchTimestamp{
			Name: br.Name,
			Date: parsed,
		})
	}
	return result, nil
}

func parsePaginatedBranches(raw []byte) ([]apiBranch, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var all []apiBranch
	for {
		var tok json.RawMessage
		err := dec.Decode(&tok)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse paginated branches: %w", err)
		}
		trimmed := bytes.TrimSpace(tok)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '[' {
			var page []apiBranch
			if err := json.Unmarshal(trimmed, &page); err != nil {
				return nil, fmt.Errorf("parse branch page: %w", err)
			}
			for _, b := range page {
				if b.Name != "" {
					all = append(all, b)
				}
			}
		} else if trimmed[0] == '{' {
			var b apiBranch
			if err := json.Unmarshal(trimmed, &b); err != nil {
				return nil, fmt.Errorf("parse branch object: %w", err)
			}
			if b.Name != "" {
				all = append(all, b)
			}
		}
	}
	return all, nil
}

func extractCommitDate(raw []byte) string {
	var payload struct {
		Commit struct {
			Committer struct {
				Date string `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(raw, &payload); err == nil {
		return payload.Commit.Committer.Date
	}
	return ""
}

func encodeRefPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

type sweepRecord struct {
	Expired     bool
	Number      int
	StatusLabel string
	TTLHours    int
	Assignees   []string
	Branches    []string
	Latest      *time.Time
}

func evaluateSweepRecords(
	now time.Time,
	inProgTTL, pausedTTL int,
	inProg, paused []Issue,
	branchDates map[int][]branchTimestamp,
) []sweepRecord {
	type issueEntry struct {
		statusLabel string
		ttlHours    int
		issue       Issue
	}
	byNum := make(map[int]issueEntry)
	for _, iss := range inProg {
		if iss.Number > 0 {
			byNum[iss.Number] = issueEntry{statusLabel: "status:in-progress", ttlHours: inProgTTL, issue: iss}
		}
	}
	for _, iss := range paused {
		if iss.Number > 0 {
			if _, exists := byNum[iss.Number]; !exists {
				byNum[iss.Number] = issueEntry{statusLabel: "status:paused-quota", ttlHours: pausedTTL, issue: iss}
			}
		}
	}

	nums := make([]int, 0, len(byNum))
	for n := range byNum {
		nums = append(nums, n)
	}
	sort.Ints(nums)

	records := make([]sweepRecord, 0, len(nums))
	for _, num := range nums {
		entry := byNum[num]
		var heartbeats []time.Time
		for _, c := range entry.issue.Comments {
			if !isHeartbeatComment(c.Body) {
				continue
			}
			if dt, ok := parseISO8601(c.CreatedAt); ok {
				heartbeats = append(heartbeats, dt)
			}
		}

		var branches []string
		for _, br := range branchDates[num] {
			branches = append(branches, br.Name)
			if br.Date != nil {
				heartbeats = append(heartbeats, *br.Date)
			}
		}

		expired := false
		var latestPtr *time.Time
		if len(heartbeats) == 0 {
			expired = true
		} else {
			latest := heartbeats[0]
			for _, dt := range heartbeats[1:] {
				if dt.After(latest) {
					latest = dt
				}
			}
			latestCopy := latest
			latestPtr = &latestCopy
			if now.Sub(latest) > time.Duration(entry.ttlHours)*time.Hour {
				expired = true
			}
		}

		var assignees []string
		for _, a := range entry.issue.Assignees {
			if a.Login != "" {
				assignees = append(assignees, a.Login)
			}
		}

		records = append(records, sweepRecord{
			Expired:     expired,
			Number:      num,
			StatusLabel: entry.statusLabel,
			TTLHours:    entry.ttlHours,
			Assignees:   assignees,
			Branches:    branches,
			Latest:      latestPtr,
		})
	}
	return records
}

func isHeartbeatComment(body string) bool {
	for _, m := range heartbeatMarkers {
		if strings.Contains(body, m) {
			return true
		}
	}
	return false
}

func canClaimIssue(iss Issue) (bool, string) {
	var assignees []string
	for _, a := range iss.Assignees {
		if a.Login != "" {
			assignees = append(assignees, a.Login)
		}
	}
	if len(assignees) > 0 {
		return false, "already assigned to " + strings.Join(assignees, ", ")
	}
	var labels []string
	hasReady := false
	for _, l := range iss.Labels {
		if l.Name != "" {
			labels = append(labels, l.Name)
			if l.Name == "status:ready" {
				hasReady = true
			}
		}
	}
	if !hasReady {
		lblStr := "none"
		if len(labels) > 0 {
			lblStr = strings.Join(labels, ", ")
		}
		return false, "missing status:ready label (labels: " + lblStr + ")"
	}
	return true, "ok"
}

func deriveSlug(title, branchType string, issueNum int) (string, error) {
	prefix := fmt.Sprintf("%s/%d-", branchType, issueNum)
	maxSlugLen := 60 - len(prefix)
	if maxSlugLen < 1 {
		return "", fmt.Errorf("branch prefix %s exceeds 60 chars", prefix)
	}

	stripped := titlePrefixRe.ReplaceAllString(strings.TrimSpace(title), "")
	slug := nonSlugRe.ReplaceAllString(strings.ToLower(stripped), "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > maxSlugLen {
		slug = strings.TrimRight(slug[:maxSlugLen], "-")
	}
	if slug == "" {
		fallback := "task"
		if len(fallback) > maxSlugLen {
			fallback = strings.TrimRight(fallback[:maxSlugLen], "-")
		}
		if fallback == "" {
			fallback = "t"
		}
		slug = fallback
	}
	return slug, nil
}

func resolveNow(clock func() time.Time, raw string) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return clock().UTC(), nil
	}
	dt, ok := parseISO8601(raw)
	if !ok {
		return time.Time{}, fmt.Errorf("invalid timestamp %q", raw)
	}
	return dt, nil
}

func parseISO8601(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func parsePosInt(raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, errors.New("empty integer")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0, errors.New("non-digit")
		}
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n <= 0 {
		return 0, errors.New("must be positive")
	}
	return n, nil
}

func errMsg(err error, stderr []byte) string {
	s := strings.TrimSpace(string(stderr))
	if s != "" {
		return s
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
}

func printSweepUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound sweep [--now <ISO8601>] [--dry-run] [--repo <owner/repo>]

Options:
  --now <ISO8601>      Override current UTC timestamp (for deterministic sweeps)
  --dry-run            Report expired claims without modifying GitHub issues
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show sweep usage
`)
}

func printClaimUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound claim <N> [options]

Options:
  --type <type>        Branch prefix (feat|fix|refactor|perf|test|docs|build|ci|chore|revert; default feat)
  --slug <slug>        Explicit kebab-case branch slug (derived from issue title if omitted)
  --agent <name>       Agent label recorded in Claimed-By comment (default slophound)
  --base <branch>      Base branch to branch from (default main)
  --no-sweep           Skip initial stale-lease sweep
  --resume             Check out existing local/remote branch instead of creating a new one
  --now <ISO8601>      Override current UTC timestamp
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show claim usage
`)
}

func printPingUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound ping <N> [--repo <owner/repo>] [--] [note...]

Options:
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show ping usage
`)
}

func printPauseUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound pause <N> --completed <text> --next <text> --verification <text> [options]

Options:
  --completed <text>     Summary of completed work/invariants (required)
  --next <text>          Exact next step to resume (required)
  --verification <text>  Latest verification command/output summary (required)
  --pr <number>          Linked Draft PR number (optional)
  --branch <name>        Branch name (defaults to current git branch)
  --now <ISO8601>        Override current UTC timestamp
  --repo <owner/repo>    Target GitHub repository (defaults to origin remote)
  -h, --help             Show pause usage
`)
}
