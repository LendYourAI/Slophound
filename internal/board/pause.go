package board

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"io"
	"strconv"
	"strings"
	"time"
)

// RunPing parses `slophound ping` arguments and posts a /ping heartbeat comment.
func RunPing(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var issueArg, explicitRepo, nowArg string
	var noteParts []string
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
				printPingUsage(deps.Stdout)
				return 0
			case arg == "--local":
				localMode = true
				continue
			case arg == "--now":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound ping: --now requires a value")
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

	issueNum, resolvedRepo, err := ParseRef(issueArg, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: %v\n", err)
		return 2
	}
	note := strings.Join(noteParts, " ")
	if note == "" {
		note = fmt.Sprintf("working on issue #%d", issueNum)
	}

	mode, cfg, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound ping: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		return runLocalPing(deps, cfg, issueNum, note, nowArg)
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
				printPauseUsage(deps.Stdout)
				return 0
			case arg == "--local":
				localMode = true
				continue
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

	issueNum, resolvedRepo, err := ParseRef(issueArg, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: %v\n", err)
		return 2
	}
	if completed == "" || nextStep == "" || verification == "" {
		fmt.Fprintln(deps.Stderr, "slophound pause: --completed, --next, and --verification are required")
		return 2
	}
	var prNum int
	if prArg != "" {
		var prRepo string
		prNum, prRepo, err = ParseRef(prArg, resolvedRepo)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound pause: --pr: %v\n", err)
			return 2
		}
		if resolvedRepo == "" && prRepo != "" {
			resolvedRepo = prRepo
		}
	}

	mode, cfg, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound pause: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		return runLocalPause(deps, cfg, issueNum, completed, nextStep, verification, branchName, prNum, nowArg)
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

func printPingUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound ping <N> [--repo <owner/repo>] [--] [note...]

Options:
  --local              Force local .slophound/board.json mode
  --now <ISO8601>      Override current UTC timestamp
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
  --local                Force local .slophound/board.json mode
  --repo <owner/repo>    Target GitHub repository (defaults to origin remote)
  -h, --help             Show pause usage
`)
}
