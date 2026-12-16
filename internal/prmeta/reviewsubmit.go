package prmeta

import (
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
)

// RunReviewCLI dispatches `slophound review <pack|gate|submit|track-nits>` commands.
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
	case "track-nits":
		return RunReviewTrackNITs(rest, deps)
	default:
		fmt.Fprintf(deps.Stderr, "slophound review: unknown subcommand %q\n", sub)
		printReviewCLIUsage(deps.Stderr)
		return 2
	}
}

type reviewSubmitCLIArgs struct {
	prArg         string
	explicitRepo  string
	bodyFile      string
	hasBodyFile   bool
	repoDir       string
	allowSameUser bool
	dryRun        bool
	autoTrackNITs bool
	maxRounds     int
	hasMaxRounds  bool
}

func parseReviewSubmitArgs(args []string, defaultWorkDir string) (reviewSubmitCLIArgs, bool, error) {
	parsed := reviewSubmitCLIArgs{
		repoDir:   defaultWorkDir,
		maxRounds: 3,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			return parsed, true, nil
		case arg == "--allow-same-user":
			parsed.allowSameUser = true
		case arg == "--dry-run":
			parsed.dryRun = true
		case arg == "--auto-track-nits":
			parsed.autoTrackNITs = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				return parsed, false, fmt.Errorf("%s requires a value", arg)
			}
			parsed.explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			parsed.explicitRepo = strings.TrimPrefix(arg, "--repo=")
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				return parsed, false, fmt.Errorf("--repo-dir requires a value")
			}
			parsed.repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			parsed.repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--body-file":
			if i+1 >= len(args) {
				return parsed, false, fmt.Errorf("--body-file requires a value")
			}
			parsed.bodyFile = args[i+1]
			parsed.hasBodyFile = true
			i++
		case strings.HasPrefix(arg, "--body-file="):
			parsed.bodyFile = strings.TrimPrefix(arg, "--body-file=")
			parsed.hasBodyFile = true
		case arg == "--max-rounds":
			if i+1 >= len(args) {
				return parsed, false, fmt.Errorf("--max-rounds requires a value")
			}
			n, err := parsePositiveFlagInt(args[i+1])
			if err != nil {
				return parsed, false, fmt.Errorf("--max-rounds must be a positive integer")
			}
			parsed.maxRounds = n
			parsed.hasMaxRounds = true
			i++
		case strings.HasPrefix(arg, "--max-rounds="):
			n, err := parsePositiveFlagInt(strings.TrimPrefix(arg, "--max-rounds="))
			if err != nil {
				return parsed, false, fmt.Errorf("--max-rounds must be a positive integer")
			}
			parsed.maxRounds = n
			parsed.hasMaxRounds = true
		case strings.HasPrefix(arg, "-"):
			return parsed, false, fmt.Errorf("unknown option: %s", arg)
		default:
			if parsed.prArg != "" {
				return parsed, false, fmt.Errorf("unexpected argument: %s", arg)
			}
			parsed.prArg = arg
		}
	}
	return parsed, false, nil
}

// RunReviewSubmit validates a structured review body, posts the review via gh,
// syncs PR and linked issue labels, and enforces EvaluateReviewGateWithOptions.
func RunReviewSubmit(args []string, deps board.Deps) int {
	deps = normalizeReviewDeps(deps)

	cliArgs, showHelp, err := parseReviewSubmitArgs(args, deps.WorkDir)
	if showHelp {
		printReviewSubmitUsage(deps.Stdout)
		return 0
	}
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 2
	}
	repoDir := strings.TrimSpace(cliArgs.repoDir)
	if repoDir == "" {
		fmt.Fprintln(deps.Stderr, "slophound review submit: --repo-dir must not be empty")
		return 2
	}
	deps.WorkDir = repoDir

	prNum, resolvedRepo, err := board.ParseRef(cliArgs.prArg, cliArgs.explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 2
	}
	if !cliArgs.hasBodyFile || strings.TrimSpace(cliArgs.bodyFile) == "" {
		fmt.Fprintln(deps.Stderr, "slophound review submit: --body-file <path|-> is required")
		return 2
	}

	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 2
	}
	allowSameUser := cliArgs.allowSameUser || cfg.ReviewAllowSameUser()
	maxRounds := cfg.ReviewMaxRounds()
	if cliArgs.hasMaxRounds {
		maxRounds = cliArgs.maxRounds
	}

	body, code := readReviewBodyInput(cliArgs.bodyFile, deps.Stdin, deps.Stderr)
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
			if !cliArgs.dryRun {
				fmt.Fprintln(deps.Stderr, "slophound review submit: gh CLI is required")
				return 2
			}
		}
	}

	repo, err := board.ResolveRepo(deps, resolvedRepo)
	if err != nil {
		if !cliArgs.dryRun {
			fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
			return 2
		}
		repo = resolvedRepo
		if repo == "" {
			repo = "(dry-run)"
		}
	}

	pr, currentUser, offlineDryRun, code := fetchPRAndUserForSubmit(deps, repo, prNum, cliArgs.dryRun, ghAvailable)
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

	targetLabel, _ := verdictLabels(meta.verdict)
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

	nowTime := time.Now().UTC()
	if deps.Now != nil {
		nowTime = deps.Now().UTC()
	}
	gateOpts := GateOptions{
		MaxRounds:            maxRounds,
		AllowRebaseCarryover: cfg.ReviewAllowRebaseCarryover(),
		RepoDir:              repoDir,
		Deps:                 deps,
	}

	if cliArgs.dryRun {
		return handleSubmitDryRun(deps, repo, prNum, reviewFlag, targetLabel, meta.verdict, pr, submitBody, currentUser, offlineDryRun, cliArgs.autoTrackNITs, gateOpts, nowTime)
	}

	if _, revErr, err := deps.Runner.Run(
		deps.WorkDir, []byte(submitBody), "gh",
		"pr", "review", strconv.Itoa(prNum),
		"--repo", repo, reviewFlag, "--body-file", "-",
	); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: gh pr review #%d: %s\n", prNum, strings.TrimSpace(string(revErr)))
		return 1
	}

	if hasActiveReviewLease(pr.Comments, pr.Reviews, nowTime) {
		releaseMsg := fmt.Sprintf("Review released — submitted %s for %s\n", meta.verdict, shortSHA(meta.checkedHead))
		if _, relErr, err := deps.Runner.Run(
			deps.WorkDir, []byte(releaseMsg), "gh",
			"pr", "comment", strconv.Itoa(prNum), "--repo", repo, "--body-file", "-",
		); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review submit: release CAS lease on #%d: %s\n", prNum, strings.TrimSpace(string(relErr)))
			return 1
		}
	}

	updatedPR, err := fetchGatePRWithBase(deps, repo, prNum)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 1
	}
	rep := EvaluateReviewGateWithOptions(updatedPR, gateOpts)
	rep.Repo = repo

	if cliArgs.autoTrackNITs && rep.Status == "UNTRACKED-NITS" {
		trackRes, tErr := TrackUntrackedNITs(TrackNITsOptions{PRNumber: prNum, Repo: repo}, deps)
		if tErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound review submit: auto-track-nits: %v\n", tErr)
			return 1
		}
		if !trackRes.NoOp {
			fmt.Fprintf(deps.Stdout, "slophound review submit: auto-tracked %d NIT(s) in #%d\n", len(trackRes.UntrackedNITs), trackRes.IssueNumber)
			updatedPR, err = fetchGatePRWithBase(deps, repo, prNum)
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
				return 1
			}
			rep = EvaluateReviewGateWithOptions(updatedPR, gateOpts)
			rep.Repo = repo
		}
	}

	finalLabel := targetLabel
	targetIssues := extractClosingIssues(pr.Body)
	if rep.Status == "CIRCUIT-BREAKER" {
		finalLabel = "status:blocked-human"
		targetIssues = extractLinkedIssueNumbers(pr.Body)
	}

	if err := syncPRLabels(deps, repo, prNum, updatedPR.Labels, finalLabel); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
		return 1
	}
	for _, issNum := range targetIssues {
		if err := syncIssueLabels(deps, repo, issNum, finalLabel); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review submit: %v\n", err)
			return 1
		}
	}

	if rep.Status == "CIRCUIT-BREAKER" {
		fmt.Fprintf(deps.Stdout, "slophound review submit: CIRCUIT-BREAKER — applied status:blocked-human on PR #%d; human CODEOWNERS intervention required\n", prNum)
		writeGateText(deps.Stdout, rep)
		return 3
	}

	fmt.Fprintf(deps.Stdout, "slophound review submit: submitted %s via %s on PR #%d (label -> %s)\n", meta.verdict, reviewFlag, prNum, finalLabel)
	writeGateText(deps.Stdout, rep)
	if rep.OK || (meta.verdict == "REQUEST_CHANGES" && rep.Status == "REQUEST-CHANGES") {
		return 0
	}
	return 1
}
