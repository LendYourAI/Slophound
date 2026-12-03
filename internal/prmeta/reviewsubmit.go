package prmeta

import (
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
)

// RunReviewCLI dispatches `slophound review <pack|gate|submit>` commands.
func RunReviewCLI(args []string, deps board.Deps) int {
	if deps.Stdout == nil {
		deps.Stdout = io.Discard
	}
	if deps.Stderr == nil {
		deps.Stderr = io.Discard
	}
	if len(args) == 0 {
		printReviewCLIUsage(deps.Stderr)
		return 2
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "-h", "--help", "help":
		printReviewCLIUsage(deps.Stdout)
		return 0
	case "pack":
		return RunReviewPack(rest, deps)
	case "gate":
		return RunReviewGate(rest, deps)
	case "submit":
		return RunReviewSubmit(rest, deps)
	default:
		fmt.Fprintf(deps.Stderr, "slophound review: unknown subcommand %q\n", sub)
		printReviewCLIUsage(deps.Stderr)
		return 2
	}
}

// RunReviewSubmit validates a structured review body, posts the review via gh,
// syncs PR and linked Closes #<N> issue labels, and enforces EvaluateReviewGate.
func RunReviewSubmit(args []string, deps board.Deps) int {
	deps = normalizeReviewDeps(deps)

	var prArg, explicitRepo, bodyFile string
	allowSameUser := false
	dryRun := false
	maxRounds := 3
	hasBodyFile := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printReviewSubmitUsage(deps.Stdout)
			return 0
		case arg == "--allow-same-user":
			allowSameUser = true
		case arg == "--dry-run":
			dryRun = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound review submit: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		case arg == "--body-file":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound review submit: --body-file requires a value")
				return 2
			}
			bodyFile = args[i+1]
			hasBodyFile = true
			i++
		case strings.HasPrefix(arg, "--body-file="):
			bodyFile = strings.TrimPrefix(arg, "--body-file=")
			hasBodyFile = true
		case arg == "--max-rounds":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound review submit: --max-rounds requires a value")
				return 2
			}
			n, err := strconv.Atoi(strings.TrimSpace(args[i+1]))
			if err != nil || n <= 0 {
				fmt.Fprintln(deps.Stderr, "slophound review submit: --max-rounds must be a positive integer")
				return 2
			}
			maxRounds = n
			i++
		case strings.HasPrefix(arg, "--max-rounds="):
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(arg, "--max-rounds=")))
			if err != nil || n <= 0 {
				fmt.Fprintln(deps.Stderr, "slophound review submit: --max-rounds must be a positive integer")
				return 2
			}
			maxRounds = n
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(deps.Stderr, "slophound review submit: unknown option: %s\n", arg)
			return 2
		default:
			if prArg != "" {
				fmt.Fprintf(deps.Stderr, "slophound review submit: unexpected argument: %s\n", arg)
				return 2
			}
			prArg = arg
		}
	}

	prNum, resolvedRepo, err := board.ParseRef(prArg, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 2
	}
	if !hasBodyFile || strings.TrimSpace(bodyFile) == "" {
		fmt.Fprintln(deps.Stderr, "slophound review submit: --body-file <path|-> is required")
		return 2
	}

	body, code := readReviewBodyInput(bodyFile, deps.Stdin, deps.Stderr)
	if code != 0 {
		return code
	}

	meta, bodyErrs := ValidateReviewBody(body)
	if len(bodyErrs) > 0 {
		for _, e := range bodyErrs {
			fmt.Fprintf(deps.Stderr, "slophound review submit: %s\n", e)
		}
		return 1
	}

	ghAvailable := true
	if _, isExec := deps.Runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			ghAvailable = false
			if !dryRun {
				fmt.Fprintln(deps.Stderr, "slophound review submit: gh CLI is required")
				return 2
			}
		}
	}

	repo, err := board.ResolveRepo(deps, resolvedRepo)
	if err != nil {
		if !dryRun {
			fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
			return 2
		}
		repo = resolvedRepo
		if repo == "" {
			repo = "(dry-run)"
		}
	}

	pr, currentUser, offlineDryRun, code := fetchPRAndUserForSubmit(deps, repo, prNum, dryRun, ghAvailable)
	if code != 0 {
		return code
	}

	if !offlineDryRun {
		if !allowSameUser && pr.Author.Login != "" && strings.EqualFold(pr.Author.Login, currentUser) {
			fmt.Fprintf(
				deps.Stderr,
				"slophound review submit: self-review blocked: PR #%d author @%s matches current gh user @%s (pass --allow-same-user to override)\n",
				prNum, pr.Author.Login, currentUser,
			)
			return 1
		}
		if !headMatches(pr.HeadRefOid, meta.checkedHead) {
			fmt.Fprintf(
				deps.Stderr,
				"slophound review submit: Checked Head %s does not match PR #%d headRefOid %s\n",
				shortSHA(meta.checkedHead), prNum, shortSHA(pr.HeadRefOid),
			)
			return 1
		}
	}

	targetLabel, oppositeLabel := verdictLabels(meta.verdict)
	reviewFlag := "--approve"
	if meta.verdict == "REQUEST_CHANGES" {
		reviewFlag = "--request-changes"
	}
	submitBody := body
	sameUser := offlineDryRun || pr.Author.Login == "" || strings.EqualFold(pr.Author.Login, currentUser)
	if allowSameUser && sameUser {
		reviewFlag = "--comment"
		submitBody = ensureOwnerOverrideNote(submitBody, currentUser)
	}

	linkedIssues := extractClosingIssues(pr.Body)
	if dryRun {
		return handleSubmitDryRun(deps, repo, prNum, reviewFlag, targetLabel, linkedIssues, pr, submitBody, currentUser, offlineDryRun, maxRounds)
	}

	if _, revErr, err := deps.Runner.Run(
		deps.WorkDir, []byte(submitBody), "gh",
		"pr", "review", strconv.Itoa(prNum),
		"--repo", repo, reviewFlag, "--body-file", "-",
	); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: gh pr review #%d: %s\n", prNum, strings.TrimSpace(string(revErr)))
		return 1
	}

	if err := syncPRLabels(deps, repo, prNum, pr.Labels, targetLabel, oppositeLabel); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 1
	}
	for _, issNum := range linkedIssues {
		if err := syncIssueLabels(deps, repo, issNum, targetLabel, oppositeLabel); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
			return 1
		}
	}

	updatedPR, err := fetchGatePR(deps, repo, prNum)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 1
	}
	rep := EvaluateReviewGate(updatedPR, maxRounds)
	rep.Repo = repo

	fmt.Fprintf(deps.Stdout, "slophound review submit: submitted %s via %s on PR #%d (label -> %s)\n", meta.verdict, reviewFlag, prNum, targetLabel)
	writeGateText(deps.Stdout, rep)
	if !rep.OK {
		return 1
	}
	return 0
}
