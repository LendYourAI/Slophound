package board

import (
	"fmt"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

func runLocalPing(deps Deps, cfg config.Config, issueNum int, note, nowArg string) int {
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: %v\n", err)
		return 2
	}
	if !found {
		fmt.Fprintf(deps.Stderr, "slophound ping: no local board found at %s\n", LocalBoardRelPath)
		return 1
	}

	_, it := lb.FindItem(issueNum)
	if it == nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: local issue #%d not found\n", issueNum)
		return 1
	}
	if it.Status != LocalStatusInProgress {
		fmt.Fprintf(deps.Stderr, "slophound ping: cannot ping #%d (status is %s, expected in-progress)\n", issueNum, it.Status)
		return 1
	}

	ts := nowTime.UTC().Format(time.RFC3339)
	leaseExpires := nowTime.UTC().Add(time.Duration(cfg.LeaseTTLHours) * time.Hour).Format(time.RFC3339)
	it.LastHeartbeat = ts
	it.LeaseExpiresAt = leaseExpires
	it.UpdatedAt = ts
	it.Comments = append(it.Comments, Comment{
		CreatedAt: ts,
		Body:      "/ping — active: " + note,
	})
	lb.UpdatedAt = ts

	if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound ping: renewed lease on #%d\n", issueNum)
	return 0
}

func runLocalPause(
	deps Deps,
	cfg config.Config,
	issueNum int,
	completed, nextStep, verification, branchName string,
	prNum int,
	nowArg string,
) int {
	nowTime, err := resolveNow(deps.Now, nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: invalid --now timestamp: %s\n", nowArg)
		return 2
	}

	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: %v\n", err)
		return 2
	}
	if !found {
		fmt.Fprintf(deps.Stderr, "slophound pause: no local board found at %s\n", LocalBoardRelPath)
		return 1
	}

	_, it := lb.FindItem(issueNum)
	if it == nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: local issue #%d not found\n", issueNum)
		return 1
	}
	if it.Status != LocalStatusInProgress && it.Status != LocalStatusPausedQuota {
		fmt.Fprintf(deps.Stderr, "slophound pause: cannot pause #%d (status is %s)\n", issueNum, it.Status)
		return 1
	}

	if branchName == "" {
		branchName = it.Branch
	}
	if branchName == "" {
		if brOut, _, brErr := runGit(deps, "rev-parse", "--abbrev-ref", "HEAD"); brErr == nil {
			br := strings.TrimSpace(string(brOut))
			if br != "HEAD" {
				branchName = br
			}
		}
	}

	ts := nowTime.UTC().Format(time.RFC3339)
	holdUntil := nowTime.UTC().Add(time.Duration(cfg.QuotaPauseTTLHours) * time.Hour).Format(time.RFC3339)
	branchPRRef := formatPauseRef(branchName, prNum)

	it.Status = LocalStatusPausedQuota
	it.Labels = SetStatusLabel(it.Labels, LocalStatusPausedQuota)
	it.PausedUntil = holdUntil
	it.LeaseExpiresAt = holdUntil
	it.LastHeartbeat = ts
	it.UpdatedAt = ts
	it.WIPCheckpoint = &WIPCheckpoint{
		Completed:    completed,
		NextStep:     nextStep,
		Verification: verification,
		Branch:       branchName,
		PR:           prNum,
		PausedAt:     ts,
	}
	it.Comments = append(it.Comments, Comment{
		CreatedAt: ts,
		Body: fmt.Sprintf(
			"Status: status:paused-quota (hold extended +%dh to %s)\nBranch / Draft PR: %s\nCompleted: %s\nNext Step: %s\nVerification State: %s",
			cfg.QuotaPauseTTLHours, holdUntil, branchPRRef, completed, nextStep, verification,
		),
	})
	lb.UpdatedAt = ts

	if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound pause: paused #%d under status:paused-quota until %s\n", issueNum, holdUntil)
	return 0
}

func execLocalSweep(deps Deps, cfg config.Config, nowTime time.Time, dryRun bool) int {
	return execLocalSweepWithCooldown(deps, cfg, nowTime, dryRun, 0)
}

func execLocalSweepWithCooldown(deps Deps, cfg config.Config, nowTime time.Time, dryRun bool, cooldown time.Duration) int {
	skipLeaseSweep := false
	if cooldown > 0 {
		skip, cErr := ShouldSkipSweepCooldown(deps.WorkDir, "local", nowTime, cooldown)
		if cErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", cErr)
			return 2
		}
		if skip {
			fmt.Fprintf(deps.Stdout, "slophound sweep: skipped (within %s cooldown)\n", cooldown)
			skipLeaseSweep = true
		}
	}

	if !skipLeaseSweep {
		lb, found, err := LoadLocalBoard(deps.WorkDir)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
			return 1
		}
		if !found {
			fmt.Fprintln(deps.Stdout, "slophound sweep: no expired claims found")
			if !dryRun {
				if err := SaveSweepCache(deps.WorkDir, "local", nowTime); err != nil {
					fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
					return 1
				}
			}
			return 0
		}

		expiredCount := 0
		ts := nowTime.UTC().Format(time.RFC3339)
		for i := range lb.Items {
			it := &lb.Items[i]
			if it.Status != LocalStatusInProgress && it.Status != LocalStatusPausedQuota {
				continue
			}
			exp, ttlHours := localItemExpiry(*it, cfg)
			if exp != nil && !nowTime.After(*exp) {
				continue
			}

			expiredCount++
			branchStr := it.Branch
			if branchStr == "" {
				branchStr = "none"
			}
			if dryRun {
				fmt.Fprintf(deps.Stdout, "[dry-run] would expire #%d (status:%s, branches=%s)\n", it.Number, it.Status, branchStr)
				continue
			}

			prevStatus := it.Status
			it.Status = LocalStatusReady
			it.Labels = SetStatusLabel(it.Labels, LocalStatusReady)
			it.Assignee = ""
			it.ClaimedAt = ""
			it.LeaseExpiresAt = ""
			it.PausedUntil = ""
			it.UpdatedAt = ts
			it.Comments = append(it.Comments, Comment{
				CreatedAt: ts,
				Body:      fmt.Sprintf("Lease expired after inactivity (> %dh from %s). Returning to status:ready.", ttlHours, prevStatus),
			})
			fmt.Fprintf(deps.Stdout, "slophound sweep: expired #%d -> status:ready\n", it.Number)
		}

		if !dryRun && expiredCount > 0 {
			lb.UpdatedAt = ts
			if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
				fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
				return 1
			}
		}
		if expiredCount == 0 {
			fmt.Fprintln(deps.Stdout, "slophound sweep: no expired claims found")
		}
	}

	if _, err := execLocalUnblock(deps, dryRun); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: unblock check failed: %v\n", err)
		return 1
	}
	if !dryRun && !skipLeaseSweep {
		if err := SaveSweepCache(deps.WorkDir, "local", nowTime); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
			return 1
		}
	}
	return 0
}

func execLocalUnblock(deps Deps, dryRun bool) ([]int, error) {
	deps = deps.withDefaults()
	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil || !found {
		return nil, err
	}

	statusByNum := make(map[int]string, len(lb.Items))
	for _, it := range lb.Items {
		statusByNum[it.Number] = it.Status
	}

	ts := deps.Now().UTC().Format(time.RFC3339)
	var unblocked []int
	for i := range lb.Items {
		it := &lb.Items[i]
		if it.Status != LocalStatusBlocked {
			continue
		}
		depNums, hasNonIssue := ItemDeps(*it)
		if len(depNums) == 0 || hasNonIssue {
			continue
		}
		allDone := true
		for _, depNum := range depNums {
			if statusByNum[depNum] != LocalStatusDone {
				allDone = false
				break
			}
		}
		if !allDone {
			continue
		}

		depTags := formatIssueTags(depNums)
		if dryRun {
			fmt.Fprintf(deps.Stdout, "[dry-run] would unblock #%d (prerequisite task(s) %s closed)\n", it.Number, depTags)
			unblocked = append(unblocked, it.Number)
			continue
		}

		it.Status = LocalStatusReady
		it.Labels = SetStatusLabel(it.Labels, LocalStatusReady)
		it.UpdatedAt = ts
		it.Comments = append(it.Comments, Comment{
			CreatedAt: ts,
			Body:      fmt.Sprintf("Unblocked automatically: prerequisite task(s) %s closed.", depTags),
		})
		unblocked = append(unblocked, it.Number)
		fmt.Fprintf(deps.Stdout, "slophound unblock: #%d -> status:ready (%s closed)\n", it.Number, depTags)
	}

	if !dryRun && len(unblocked) > 0 {
		lb.UpdatedAt = ts
		if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
			return unblocked, err
		}
	}
	return unblocked, nil
}

func localItemExpiry(it LocalBoardItem, cfg config.Config) (*time.Time, int) {
	if it.Status == LocalStatusPausedQuota {
		ttl := cfg.QuotaPauseTTLHours
		if dt, ok := parseISO8601(it.PausedUntil); ok {
			return &dt, ttl
		}
		if dt, ok := parseISO8601(it.LeaseExpiresAt); ok {
			return &dt, ttl
		}
		if dt, ok := parseISO8601(it.LastHeartbeat); ok {
			exp := dt.Add(time.Duration(ttl) * time.Hour)
			return &exp, ttl
		}
		return nil, ttl
	}

	ttl := cfg.LeaseTTLHours
	if dt, ok := parseISO8601(it.LeaseExpiresAt); ok {
		return &dt, ttl
	}
	if dt, ok := parseISO8601(it.LastHeartbeat); ok {
		exp := dt.Add(time.Duration(ttl) * time.Hour)
		return &exp, ttl
	}
	if dt, ok := parseISO8601(it.ClaimedAt); ok {
		exp := dt.Add(time.Duration(ttl) * time.Hour)
		return &exp, ttl
	}
	return nil, ttl
}

func formatLocalTTL(now time.Time, expiry *time.Time) (bool, string) {
	if expiry == nil {
		return true, "EXPIRED (no heartbeat)"
	}
	remaining := expiry.Sub(now)
	if remaining < 0 {
		overdue := (-remaining).Round(time.Minute)
		return true, fmt.Sprintf("EXPIRED (%s overdue)", formatDurationCompact(overdue))
	}
	return false, formatDurationCompact(remaining.Round(time.Minute)) + " left"
}

func formatPauseRef(branchName string, prNum int) string {
	switch {
	case branchName != "" && prNum > 0:
		return fmt.Sprintf("%s (#%d)", branchName, prNum)
	case branchName != "":
		return branchName
	case prNum > 0:
		return fmt.Sprintf("#%d", prNum)
	default:
		return "(none)"
	}
}
