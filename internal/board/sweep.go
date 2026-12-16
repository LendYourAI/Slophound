package board

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RunSweep parses `slophound sweep` arguments and executes a stale-lease sweep.
func RunSweep(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var nowArg, explicitRepo string
	var dryRun, localMode bool
	var cooldown time.Duration

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printSweepUsage(deps.Stdout)
			return 0
		case arg == "--dry-run":
			dryRun = true
		case arg == "--local":
			localMode = true
		case arg == "--sweep-cooldown":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound sweep: --sweep-cooldown requires a value")
				return 2
			}
			d, err := parseSweepCooldown(args[i+1])
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
				return 2
			}
			cooldown = d
			i++
		case strings.HasPrefix(arg, "--sweep-cooldown="):
			d, err := parseSweepCooldown(strings.TrimPrefix(arg, "--sweep-cooldown="))
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
				return 2
			}
			cooldown = d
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

	mode, cfg, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		nowTime, err := resolveNow(deps.Now, nowArg)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: invalid --now timestamp: %s\n", nowArg)
			return 2
		}
		return execLocalSweepWithCooldown(deps, cfg, nowTime, dryRun, cooldown)
	}
	return execSweepWithCooldown(deps, explicitRepo, nowArg, dryRun, cooldown)
}

func parseSweepCooldown(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid --sweep-cooldown duration %q (expected e.g. 5m, 30s, 0s)", raw)
	}
	return d, nil
}

func execSweep(deps Deps, explicitRepo, nowArg string, dryRun bool) int {
	return execSweepWithCooldown(deps, explicitRepo, nowArg, dryRun, 0)
}

func execSweepWithCooldown(deps Deps, explicitRepo, nowArg string, dryRun bool, cooldown time.Duration) int {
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

	skipLeaseSweep := false
	if cooldown > 0 {
		skip, cErr := ShouldSkipSweepCooldown(deps.WorkDir, repo, nowTime, cooldown)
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

		staleNums := filterStaleIssuesByComments(nowTime, cfg.LeaseTTLHours, cfg.QuotaPauseTTLHours, inProg, paused)
		expiredCount := 0
		if len(staleNums) > 0 {
			branchDates, err := fetchActiveBranchDates(deps, repo, staleNums)
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
				return 1
			}

			records := evaluateSweepRecords(nowTime, cfg.LeaseTTLHours, cfg.QuotaPauseTTLHours, inProg, paused, branchDates)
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
		}

		if expiredCount == 0 {
			fmt.Fprintln(deps.Stdout, "slophound sweep: no expired claims found")
		}
	}
	if _, err := ExecUnblock(deps, repo, dryRun); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound sweep: unblock check failed: %v\n", err)
		return 1
	}
	if !dryRun && !skipLeaseSweep {
		if err := SaveSweepCache(deps.WorkDir, repo, nowTime); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound sweep: %v\n", err)
			return 1
		}
	}
	return 0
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

func printSweepUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound sweep [--now <ISO8601>] [--dry-run] [--sweep-cooldown <duration>] [--repo <owner/repo>]

Options:
  --now <ISO8601>              Override current UTC timestamp (for deterministic sweeps)
  --dry-run                    Report expired claims without modifying GitHub issues
  --sweep-cooldown <duration>  Skip sweep if last sweep is newer than duration (e.g. 5m)
  --local                      Force local .slophound/board.json mode
  --repo <owner/repo>          Target GitHub repository (defaults to origin remote)
  -h, --help                   Show sweep usage
`)
}
