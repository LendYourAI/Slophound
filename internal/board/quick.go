package board

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

type quickOpts struct {
	title        string
	branchType   string
	allowedPaths []string
	localMode    bool
	explicitRepo string
	baseBranch   string
	agentName    string
	nowArg       string
}

// RunQuick creates a GitHub or local task, claims it, checks out <type>/<N>-<slug>,
// and binds .slophound/active-task.json in one command.
func RunQuick(args []string, deps Deps) int {
	deps = deps.withDefaults()
	opts, code := parseQuickArgs(args, deps.Stdout, deps.Stderr)
	if code >= 0 {
		return code
	}

	nowTime, err := resolveNow(deps.Now, opts.nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: invalid --now timestamp: %s\n", opts.nowArg)
		return 2
	}

	mode, cfg, err := ResolveBoardMode(deps, opts.localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		return runLocalQuick(deps, cfg, opts, nowTime)
	}
	return runGitHubQuick(deps, cfg, opts, nowTime)
}

func parseQuickArgs(args []string, stdout, stderr io.Writer) (quickOpts, int) {
	opts := quickOpts{branchType: "feat", agentName: "slophound", baseBranch: "main"}
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			if arg == "--" {
				endOfOpts = true
				continue
			}
			if arg == "-h" || arg == "--help" {
				printQuickUsage(stdout)
				return quickOpts{}, 0
			}
			if arg == "--local" {
				opts.localMode = true
				continue
			}
			key, val, hasEq := splitFlagEq(arg)
			switch key {
			case "--type", "--repo", "-R", "--base", "--agent", "--now", "--allow", "--allowed":
				if !hasEq {
					if i+1 >= len(args) {
						fmt.Fprintf(stderr, "slophound quick: %s requires a value\n", key)
						return quickOpts{}, 2
					}
					i++
					val = args[i]
				}
				switch key {
				case "--type":
					opts.branchType = val
				case "--repo", "-R":
					opts.explicitRepo = val
				case "--base":
					opts.baseBranch = val
				case "--agent":
					opts.agentName = val
				case "--now":
					opts.nowArg = val
				case "--allow", "--allowed":
					if strings.TrimSpace(val) == "" {
						fmt.Fprintf(stderr, "slophound quick: %s requires a non-empty value\n", key)
						return quickOpts{}, 2
					}
					opts.allowedPaths = append(opts.allowedPaths, val)
				}
				continue
			}
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(stderr, "slophound quick: unknown option: %s\n", arg)
				return quickOpts{}, 2
			}
		}
		if opts.title != "" {
			fmt.Fprintf(stderr, "slophound quick: unexpected argument: %s\n", arg)
			return quickOpts{}, 2
		}
		opts.title = arg
	}

	opts.title = strings.TrimSpace(opts.title)
	if opts.title == "" {
		fmt.Fprintln(stderr, "slophound quick: title is required")
		printQuickUsage(stderr)
		return quickOpts{}, 2
	}
	if !allowedBranchTypes[opts.branchType] {
		fmt.Fprintf(stderr, "slophound quick: invalid --type: %s\n", opts.branchType)
		return quickOpts{}, 2
	}
	if strings.TrimSpace(opts.baseBranch) == "" {
		fmt.Fprintf(stderr, "slophound quick: invalid --base branch: %s\n", opts.baseBranch)
		return quickOpts{}, 2
	}
	if err := config.ValidateGlobList(opts.allowedPaths, "allowed_paths"); err != nil {
		fmt.Fprintf(stderr, "slophound quick: %v\n", err)
		return quickOpts{}, 2
	}
	return opts, -1
}

func splitFlagEq(arg string) (string, string, bool) {
	if idx := strings.IndexByte(arg, '='); idx > 0 && strings.HasPrefix(arg, "--") {
		return arg[:idx], arg[idx+1:], true
	}
	return arg, "", false
}

func runLocalQuick(deps Deps, cfg config.Config, opts quickOpts, nowTime time.Time) int {
	inGitRepo := false
	if _, _, gitErr := runGit(deps, "rev-parse", "--is-inside-work-tree"); gitErr == nil {
		inGitRepo = true
		if _, _, err := runGit(deps, "check-ref-format", "--branch", opts.baseBranch); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound quick: invalid --base branch: %s\n", opts.baseBranch)
			return 2
		}
	}

	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 2
	}
	if !found {
		lb = LocalBoard{Version: LocalBoardVersion, Repo: "local", NextID: 1, Items: []LocalBoardItem{}}
	}

	issueNum := lb.NextID
	lb.NextID++
	branchName, err := quickBranchName(opts.title, opts.branchType, issueNum)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 2
	}
	if inGitRepo {
		if err := checkoutLocalClaimBranch(deps, branchName, opts.baseBranch, false); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
			return 1
		}
	}

	ts := nowTime.UTC().Format(time.RFC3339)
	leaseExpires := nowTime.UTC().Add(time.Duration(cfg.LeaseTTLHours) * time.Hour).Format(time.RFC3339)
	item := LocalBoardItem{
		Number:         issueNum,
		Title:          opts.title,
		Status:         LocalStatusInProgress,
		Labels:         SetStatusLabel(nil, LocalStatusInProgress),
		Assignee:       opts.agentName,
		ClaimedAt:      ts,
		LastHeartbeat:  ts,
		LeaseExpiresAt: leaseExpires,
		Branch:         branchName,
		Body:           buildQuickIssueBody(opts.title, opts.allowedPaths),
		UpdatedAt:      ts,
		Comments: []Comment{{
			CreatedAt: ts,
			Body:      fmt.Sprintf("Claimed-By: @%s (%s)\nBranch: %s\nLease-Expires: %s", opts.agentName, opts.agentName, branchName, leaseExpires),
		}},
	}
	if len(opts.allowedPaths) > 0 {
		item.Contract = &LocalContract{Objective: opts.title, AllowedPaths: append([]string(nil), opts.allowedPaths...)}
	}
	lb.Items = append(lb.Items, item)
	lb.UpdatedAt = ts

	if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 1
	}

	repoLabel := strings.TrimSpace(lb.Repo)
	if repoLabel == "" {
		repoLabel = "local"
	}
	if err := writeQuickActiveTask(deps.WorkDir, repoLabel, issueNum, opts.title, branchName, opts.allowedPaths, ts); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: write active task: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound quick: created & claimed #%d on branch %s (expires %s)\n", issueNum, branchName, leaseExpires)
	return 0
}

func createQuickGitHubIssue(deps Deps, repo, title, body string) (int, error) {
	args := []string{"issue", "create", "--repo", repo, "--title", title, "--label", "status:ready", "--body-file", "-"}
	out, errOut, err := deps.Runner.Run(deps.WorkDir, []byte(body), "gh", args...)
	if err != nil && strings.Contains(strings.ToLower(string(errOut)), "label") {
		ensureExportLabels(deps, repo)
		out, errOut, err = deps.Runner.Run(deps.WorkDir, []byte(body), "gh", args...)
	}
	if err != nil {
		return 0, fmt.Errorf("gh issue create: %s", errMsg(err, errOut))
	}
	issueNum := parseExportIssueNumber(string(out))
	if issueNum <= 0 {
		return 0, fmt.Errorf("unexpected gh issue create output %q", strings.TrimSpace(string(out)))
	}
	return issueNum, nil
}

func runGitHubQuick(deps Deps, cfg config.Config, opts quickOpts, nowTime time.Time) int {
	if _, _, err := runGit(deps, "check-ref-format", "--branch", opts.baseBranch); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: invalid --base branch: %s\n", opts.baseBranch)
		return 2
	}
	if _, _, err := runGit(deps, "rev-parse", "--is-inside-work-tree"); err != nil {
		fmt.Fprintln(deps.Stderr, "slophound quick: must be run inside a git working tree")
		return 2
	}
	if err := requireGH(deps); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	repo, err := resolveRepo(deps, opts.explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}

	issueNum, err := createQuickGitHubIssue(deps, repo, opts.title, buildQuickIssueBody(opts.title, opts.allowedPaths))
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 1
	}
	branchName, err := quickBranchName(opts.title, opts.branchType, issueNum)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 2
	}
	if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: local branch %s already exists\n", branchName)
		return 1
	}

	if _, _, remoteErr := runGit(deps, "remote", "get-url", "origin"); remoteErr == nil {
		refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", opts.baseBranch, opts.baseBranch)
		if _, _, fetchErr := runGit(deps, "fetch", "origin", "--", refspec); fetchErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound quick: git fetch origin %s failed\n", opts.baseBranch)
			return 1
		}
		if _, errOut, coErr := runGit(deps, "checkout", "-b", branchName, "origin/"+opts.baseBranch); coErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound quick: git checkout -b %s: %s\n", branchName, errMsg(coErr, errOut))
			return 1
		}
	} else if err := checkoutLocalClaimBranch(deps, branchName, opts.baseBranch, false); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 1
	}

	if _, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "edit", strconv.Itoa(issueNum), "--repo", repo,
		"--add-assignee", "@me", "--remove-label", "status:ready", "--add-label", "status:in-progress",
	); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: gh issue edit #%d: %s\n", issueNum, errMsg(err, errOut))
		return 1
	}

	ghLogin := "me"
	if userOut, _, uErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "user", "--jq", ".login"); uErr == nil {
		if trimmed := strings.TrimSpace(string(userOut)); trimmed != "" {
			ghLogin = trimmed
		}
	}

	ts := nowTime.UTC().Format(time.RFC3339)
	leaseExpires := nowTime.UTC().Add(time.Duration(cfg.LeaseTTLHours) * time.Hour).Format(time.RFC3339)
	claimComment := fmt.Sprintf("Claimed-By: @%s (%s)\nBranch: %s\nLease-Expires: %s", ghLogin, opts.agentName, branchName, leaseExpires)
	if err := postIssueComment(deps, repo, issueNum, claimComment); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: %v\n", err)
		return 1
	}
	if err := writeQuickActiveTask(deps.WorkDir, repo, issueNum, opts.title, branchName, opts.allowedPaths, ts); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound quick: write active task: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound quick: created & claimed #%d on branch %s (expires %s)\n", issueNum, branchName, leaseExpires)
	return 0
}

func quickBranchName(title, branchType string, issueNum int) (string, error) {
	slug, err := deriveSlug(title, branchType, issueNum)
	if err != nil {
		return "", err
	}
	branchName := fmt.Sprintf("%s/%d-%s", branchType, issueNum, slug)
	if !IsValidBranchName(branchName) {
		return "", fmt.Errorf("derived invalid branch name: %s", branchName)
	}
	return branchName, nil
}

func writeQuickActiveTask(workDir, repo string, issueNum int, title, branchName string, allowedPaths []string, ts string) error {
	return WriteActiveTask(workDir, ActiveTask{
		Version:        ActiveTaskVersion,
		Issue:          issueNum,
		Title:          title,
		Repo:           repo,
		Branch:         branchName,
		AllowedPaths:   append([]string(nil), allowedPaths...),
		ProtectedPaths: []string{},
		ClaimedAt:      ts,
		UpdatedAt:      ts,
	})
}

func buildQuickIssueBody(title string, allowedPaths []string) string {
	var b strings.Builder
	b.WriteString("## Objective\n" + title + "\n")
	if len(allowedPaths) > 0 {
		b.WriteString("\n## Task Contract\n- allowed_paths:\n")
		for _, g := range allowedPaths {
			b.WriteString("  - " + g + "\n")
		}
	}
	return b.String()
}

func printQuickUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound quick "<title>" [options]

Options:
  --type <type>        Branch prefix (fix|feat|chore|docs|refactor; default feat)
  --allow <glob>       Allowed path glob for active-task contract (repeatable)
  --local              Force local .slophound/board.json mode
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  --base <branch>      Base branch to branch from (default main)
  --agent <name>       Agent label recorded in Claimed-By comment (default slophound)
  --now <ISO8601>      Override current UTC timestamp
  -h, --help           Show quick usage
`)
}
