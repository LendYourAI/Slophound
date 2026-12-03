package board

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

func runLocalStatus(deps Deps, cfg config.Config, explicitRepo, nowArg, format string) int {
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound status: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound status: %v\n", err)
		return 2
	}

	repoName := strings.TrimSpace(explicitRepo)
	if repoName == "" && found {
		repoName = strings.TrimSpace(lb.Repo)
	}
	if repoName == "" {
		repoName = "local"
	}

	statusIssues := make([]StatusIssue, 0)
	if found {
		items := append([]LocalBoardItem(nil), lb.Items...)
		sort.Slice(items, func(i, j int) bool {
			oi := localStatusOrder(items[i].Status)
			oj := localStatusOrder(items[j].Status)
			if oi != oj {
				return oi < oj
			}
			return items[i].Number < items[j].Number
		})

		for _, it := range items {
			if it.Status == LocalStatusDone {
				continue
			}
			assignees := []string{}
			if it.Assignee != "" {
				assignees = []string{it.Assignee}
			}
			si := StatusIssue{
				Number:    it.Number,
				Status:    "status:" + it.Status,
				Assignees: assignees,
				Branch:    it.Branch,
				Title:     it.Title,
			}
			if it.Status == LocalStatusInProgress || it.Status == LocalStatusPausedQuota {
				exp, _ := localItemExpiry(it, cfg)
				si.Expired, si.TTLRemaining = formatLocalTTL(nowTime, exp)
			}
			statusIssues = append(statusIssues, si)
		}
	}

	report := StatusReport{
		Repo:         repoName,
		Now:          nowTime.UTC().Format(time.RFC3339),
		Issues:       statusIssues,
		PullRequests: []StatusPR{},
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

func runLocalClaim(
	deps Deps,
	cfg config.Config,
	issueNum int,
	branchType, explicitSlug, agentName, baseBranch, nowArg string,
	noSweep, resume bool,
) int {
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	inGitRepo := false
	if _, _, gitErr := runGit(deps, "rev-parse", "--is-inside-work-tree"); gitErr == nil {
		inGitRepo = true
		if _, _, err := runGit(deps, "check-ref-format", "--branch", baseBranch); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: invalid --base branch: %s\n", baseBranch)
			return 2
		}
	}

	if !noSweep {
		if rc := execLocalSweep(deps, cfg, nowTime, false); rc != 0 {
			return rc
		}
	} else {
		if _, err := execLocalUnblock(deps, false); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: unblock check failed: %v\n", err)
			return 1
		}
	}

	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 2
	}
	if !found {
		fmt.Fprintf(deps.Stderr, "slophound claim: no local board found at %s\n", LocalBoardRelPath)
		return 1
	}

	_, it := lb.FindItem(issueNum)
	if it == nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: local issue #%d not found\n", issueNum)
		return 1
	}
	if it.Assignee != "" {
		fmt.Fprintf(deps.Stderr, "slophound claim: cannot claim #%d (already assigned to %s)\n", issueNum, it.Assignee)
		return 1
	}
	if it.Status != LocalStatusReady {
		reason := "status is " + it.Status + " (expected ready)"
		if it.Status == LocalStatusBlocked {
			if openDeps := findOpenLocalDeps(&lb, *it); len(openDeps) > 0 {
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
		slug, err := deriveSlug(it.Title, branchType, issueNum)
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

	if inGitRepo {
		if err := checkoutLocalClaimBranch(deps, branchName, baseBranch, resume); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
			return 1
		}
	}

	ts := nowTime.UTC().Format(time.RFC3339)
	leaseExpires := nowTime.UTC().Add(time.Duration(cfg.LeaseTTLHours) * time.Hour).Format(time.RFC3339)
	it.Status = LocalStatusInProgress
	it.Labels = SetStatusLabel(it.Labels, LocalStatusInProgress)
	it.Assignee = agentName
	it.ClaimedAt = ts
	it.LastHeartbeat = ts
	it.LeaseExpiresAt = leaseExpires
	it.PausedUntil = ""
	it.Branch = branchName
	it.UpdatedAt = ts
	it.Comments = append(it.Comments, Comment{
		CreatedAt: ts,
		Body:      fmt.Sprintf("Claimed-By: @%s (%s)\nBranch: %s\nLease-Expires: %s", agentName, agentName, branchName, leaseExpires),
	})
	lb.UpdatedAt = ts

	if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 1
	}

	repoLabel := strings.TrimSpace(lb.Repo)
	if repoLabel == "" {
		repoLabel = "local"
	}
	allowed, protected, criteria := ParseIssueContract(it.Body)
	if it.Contract != nil {
		if len(allowed) == 0 && len(it.Contract.AllowedPaths) > 0 {
			allowed = append([]string(nil), it.Contract.AllowedPaths...)
		}
		if len(protected) == 0 && len(it.Contract.ProtectedPaths) > 0 {
			protected = append([]string(nil), it.Contract.ProtectedPaths...)
		}
		if len(criteria) == 0 && len(it.Contract.AcceptanceCriteria) > 0 {
			criteria = append([]string(nil), it.Contract.AcceptanceCriteria...)
		}
	}
	if err := WriteActiveTask(deps.WorkDir, ActiveTask{
		Version:            ActiveTaskVersion,
		Issue:              it.Number,
		Title:              it.Title,
		Repo:               repoLabel,
		Branch:             branchName,
		AllowedPaths:       allowed,
		ProtectedPaths:     protected,
		AcceptanceCriteria: criteria,
		ClaimedAt:          ts,
		UpdatedAt:          ts,
	}); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: write active task: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound claim: claimed #%d on branch %s (expires %s)\n", issueNum, branchName, leaseExpires)
	return 0
}

func checkoutLocalClaimBranch(deps Deps, branchName, baseBranch string, resume bool) error {
	if resume {
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			if _, errOut, err := runGit(deps, "checkout", branchName, "--"); err != nil {
				return fmt.Errorf("git checkout %s: %s", branchName, errMsg(err, errOut))
			}
			return nil
		}
	} else {
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			return fmt.Errorf("local branch %s already exists (pass --resume to check it out)", branchName)
		}
	}

	if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+baseBranch); err == nil {
		if _, errOut, err := runGit(deps, "checkout", "-b", branchName, baseBranch); err != nil {
			return fmt.Errorf("git checkout -b %s: %s", branchName, errMsg(err, errOut))
		}
		return nil
	}
	if _, errOut, err := runGit(deps, "checkout", "-b", branchName); err != nil {
		return fmt.Errorf("git checkout -b %s: %s", branchName, errMsg(err, errOut))
	}
	return nil
}

func findOpenLocalDeps(lb *LocalBoard, it LocalBoardItem) []int {
	statusByNum := make(map[int]string, len(lb.Items))
	for _, item := range lb.Items {
		statusByNum[item.Number] = item.Status
	}
	depNums, _ := ItemDeps(it)
	var open []int
	for _, n := range depNums {
		if statusByNum[n] != LocalStatusDone {
			open = append(open, n)
		}
	}
	return open
}

func localStatusOrder(status string) int {
	switch status {
	case LocalStatusInProgress:
		return 0
	case LocalStatusPausedQuota:
		return 1
	case LocalStatusNeedsReview:
		return 2
	case LocalStatusBlocked:
		return 3
	case LocalStatusReady:
		return 4
	default:
		return 5
	}
}
