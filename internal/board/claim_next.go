package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

func fetchIssueForClaim(deps Deps, repo string, issueNum int) (Issue, error) {
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "view", strconv.Itoa(issueNum),
		"--repo", repo,
		"--json", "number,title,assignees,labels,body",
	)
	if err != nil {
		return Issue{}, fmt.Errorf("gh issue view #%d: %s", issueNum, errMsg(err, errOut))
	}
	var iss Issue
	if err := json.Unmarshal(out, &iss); err != nil {
		return Issue{}, fmt.Errorf("invalid issue JSON: %w", err)
	}
	return iss, nil
}

func claimGitHubNext(deps Deps, cfg config.Config, repo string, opts claimOptions, nowTime time.Time) int {
	readyIssues, err := fetchIssuesByLabel(deps, repo, "status:ready")
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 1
	}
	var eligible []Issue
	for _, iss := range readyIssues {
		if ok, _ := canClaimIssue(iss); ok {
			eligible = append(eligible, iss)
		}
	}
	if len(eligible) == 0 {
		fmt.Fprintln(deps.Stderr, "slophound claim: no claimable status:ready issues available")
		return 1
	}

	candidates, err := SortAndShuffleByPriority(eligible)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 2
	}

	refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", opts.baseBranch, opts.baseBranch)
	if _, _, err := runGit(deps, "fetch", "origin", "--", refspec); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: git fetch origin %s failed\n", opts.baseBranch)
		return 1
	}

	for _, cand := range candidates {
		fullIss, vErr := fetchIssueForClaim(deps, repo, cand.Number)
		if vErr != nil {
			continue
		}
		if ok, _ := canClaimIssue(fullIss); !ok {
			continue
		}
		code, cErr := claimGitHubCandidate(deps, cfg, repo, fullIss, opts, nowTime, true)
		if cErr == nil {
			return 0
		}
		if errors.Is(cErr, ErrClaimRaceLost) {
			fmt.Fprintf(deps.Stderr, "slophound claim: %v; trying next candidate\n", cErr)
			continue
		}
		if code == 2 {
			fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", cErr)
			return 2
		}
		fmt.Fprintf(deps.Stderr, "slophound claim: skipping #%d (%v)\n", cand.Number, cErr)
	}

	fmt.Fprintln(deps.Stderr, "slophound claim: no claimable status:ready issues available")
	return 1
}

func claimGitHubCandidate(
	deps Deps,
	cfg config.Config,
	repo string,
	iss Issue,
	opts claimOptions,
	nowTime time.Time,
	skipFetch bool,
) (int, error) {
	var slug, branchName string
	if opts.explicitSlug != "" {
		slug = opts.explicitSlug
		branchName = fmt.Sprintf("%s/%d-%s", opts.branchType, iss.Number, slug)
	} else {
		var err error
		slug, err = deriveSlug(iss.Title, opts.branchType, iss.Number)
		if err != nil {
			return 2, err
		}
		branchName = fmt.Sprintf("%s/%d-%s", opts.branchType, iss.Number, slug)
	}
	if !IsValidBranchName(branchName) {
		return 2, fmt.Errorf("derived invalid branch name: %s", branchName)
	}

	if !opts.resume {
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			return 1, fmt.Errorf("local branch %s already exists (pass --resume to check it out)", branchName)
		}
	}

	var wtPath string
	if opts.useWorktree {
		var err error
		wtPath, err = ResolveWorktreePath(deps.WorkDir, opts.worktreeDir, iss.Number, slug, opts.resume)
		if err != nil {
			return 2, err
		}
	}

	if !skipFetch {
		refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", opts.baseBranch, opts.baseBranch)
		if _, _, err := runGit(deps, "fetch", "origin", "--", refspec); err != nil {
			return 1, fmt.Errorf("git fetch origin %s failed", opts.baseBranch)
		}
	}

	ghLogin := ResolveGHLogin(deps)
	leaseExpires := nowTime.UTC().Add(time.Duration(cfg.LeaseTTLHours) * time.Hour).Format(time.RFC3339)
	if _, err := AcquireIssueCASClaim(deps, repo, iss.Number, ghLogin, opts.agentName, branchName, leaseExpires, nowTime); err != nil {
		return 1, err
	}

	if _, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "edit", strconv.Itoa(iss.Number),
		"--repo", repo,
		"--add-assignee", "@me",
		"--remove-label", "status:ready",
		"--add-label", "status:in-progress",
	); err != nil {
		return 1, fmt.Errorf("gh issue edit #%d: %s", iss.Number, errMsg(err, errOut))
	}

	activeTaskTarget := deps.WorkDir
	if opts.useWorktree {
		if err := CreateClaimWorktree(deps, wtPath, branchName, opts.baseBranch, true, opts.resume); err != nil {
			return 1, err
		}
		activeTaskTarget = wtPath
	} else {
		if err := checkoutGitHubClaimBranch(deps, branchName, opts.baseBranch, opts.resume); err != nil {
			return 1, err
		}
	}

	if err := writeClaimedActiveTaskAt(activeTaskTarget, repo, iss, branchName, nowTime); err != nil {
		return 1, fmt.Errorf("write active task: %w", err)
	}

	if wtPath != "" {
		fmt.Fprintf(deps.Stdout, "slophound claim: claimed #%d on branch %s in worktree %s (expires %s)\n", iss.Number, branchName, wtPath, leaseExpires)
	} else {
		fmt.Fprintf(deps.Stdout, "slophound claim: claimed #%d on branch %s (expires %s)\n", iss.Number, branchName, leaseExpires)
	}
	return 0, nil
}

func checkoutGitHubClaimBranch(deps Deps, branchName, baseBranch string, resume bool) error {
	if resume {
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			if _, errOut, err := runGit(deps, "checkout", branchName, "--"); err != nil {
				return fmt.Errorf("git checkout %s: %s", branchName, errMsg(err, errOut))
			}
			return nil
		}
		brRefspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", branchName, branchName)
		_, _, _ = runGit(deps, "fetch", "origin", "--", brRefspec)
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branchName); err == nil {
			if _, errOut, err := runGit(deps, "checkout", "-b", branchName, "--track", "origin/"+branchName); err != nil {
				return fmt.Errorf("git checkout -b %s: %s", branchName, errMsg(err, errOut))
			}
			return nil
		}
	}
	if _, errOut, err := runGit(deps, "checkout", "-b", branchName, "origin/"+baseBranch); err != nil {
		return fmt.Errorf("git checkout -b %s: %s", branchName, errMsg(err, errOut))
	}
	return nil
}
