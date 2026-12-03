package board

import (
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"io"
	"strconv"
	"strings"
	"time"
)

// RunClaim parses `slophound claim` arguments and claims a status:ready issue.
func RunClaim(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var issueArg, explicitSlug, nowArg, explicitRepo string
	branchType := "feat"
	agentName := "slophound"
	baseBranch := "main"
	noSweep := false
	resume := false
	localMode := false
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
			case arg == "--local":
				localMode = true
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

	issueNum, resolvedRepo, err := ParseRef(issueArg, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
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
	if explicitSlug != "" {
		candidate := fmt.Sprintf("%s/%d-%s", branchType, issueNum, explicitSlug)
		if !IsValidBranchName(candidate) {
			fmt.Fprintf(deps.Stderr, "slophound claim: invalid branch name %s (must be kebab-case and <=60 chars)\n", candidate)
			return 2
		}
	}

	mode, cfg, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		return runLocalClaim(deps, cfg, issueNum, branchType, explicitSlug, agentName, baseBranch, nowArg, noSweep, resume)
	}

	if _, _, err := runGit(deps, "check-ref-format", "--branch", baseBranch); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --base branch: %s\n", baseBranch)
		return 2
	}
	if _, _, err := runGit(deps, "rev-parse", "--is-inside-work-tree"); err != nil {
		fmt.Fprintln(deps.Stderr, "slophound claim: must be run inside a git working tree")
		return 2
	}
	if err := requireGH(deps); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	repo, err := resolveRepo(deps, resolvedRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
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
	} else {
		if _, err := ExecUnblock(deps, repo, false); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: unblock check failed: %v\n", err)
			return 1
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
		if hasLabel(iss, "status:blocked") {
			if openDeps := FindOpenDepIssues(deps, repo, iss); len(openDeps) > 0 {
				reason = fmt.Sprintf("issue is still status:blocked by open prerequisite(s) %s", formatIssueTags(openDeps))
			} else {
				reason = "issue is status:blocked (manual block or unmet dependencies)"
			}
		}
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
			if _, errOut, err := runGit(deps, "checkout", branchName, "--"); err != nil {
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
	if err := writeClaimedActiveTask(deps, repo, iss, branchName, nowTime); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: write active task: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound claim: claimed #%d on branch %s (expires %s)\n", issueNum, branchName, leaseExpires)
	return 0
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

func hasLabel(iss Issue, name string) bool {
	for _, l := range iss.Labels {
		if l.Name == name {
			return true
		}
	}
	return false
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

func printClaimUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound claim <N> [options]

Options:
  --type <type>        Branch prefix (feat|fix|refactor|perf|test|docs|build|ci|chore|revert; default feat)
  --slug <slug>        Explicit kebab-case branch slug (derived from issue title if omitted)
  --agent <name>       Agent label recorded in Claimed-By comment (default slophound)
  --base <branch>      Base branch to branch from (default main)
  --no-sweep           Skip initial stale-lease sweep
  --resume             Check out existing local/remote branch instead of creating a new one
  --local              Force local .slophound/board.json mode
  --now <ISO8601>      Override current UTC timestamp
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show claim usage
`)
}
