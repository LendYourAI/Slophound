package prmeta

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"github.com/LendYourAI/slophound/internal/secrets"
	"github.com/LendYourAI/slophound/internal/slop"
)

type reviewPR struct {
	Number            int             `json:"number"`
	Title             string          `json:"title"`
	Body              string          `json:"body"`
	Author            board.User      `json:"author"`
	BaseRefName       string          `json:"baseRefName"`
	HeadRefName       string          `json:"headRefName"`
	HeadRefOid        string          `json:"headRefOid"`
	URL               string          `json:"url"`
	Labels            []board.Label   `json:"labels"`
	Reviews           []gateReview    `json:"reviews"`
	Comments          []gateComment   `json:"comments"`
	StatusCheckRollup []prStatusCheck `json:"statusCheckRollup"`
	Files             []struct {
		Path      string `json:"path"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
	} `json:"files"`
}

type reviewPackCLIArgs struct {
	prArg         string
	explicitRepo  string
	repoDir       string
	outFile       string
	nowArg        string
	agentName     string
	claimReview   bool
	allowSameUser bool
	force         bool
	maxDiffChars  int
	maxRounds     int
	hasMaxRounds  bool
}

func parseReviewPackArgs(args []string, defaultWorkDir string) (reviewPackCLIArgs, bool, error) {
	parsed := reviewPackCLIArgs{
		repoDir:      defaultWorkDir,
		agentName:    "slophound",
		maxDiffChars: defaultMaxDiffChars,
	}
	strFlags := []struct {
		names []string
		dst   *string
	}{
		{[]string{"--agent"}, &parsed.agentName},
		{[]string{"--now"}, &parsed.nowArg},
		{[]string{"--repo", "-R"}, &parsed.explicitRepo},
		{[]string{"--out"}, &parsed.outFile},
		{[]string{"--repo-dir"}, &parsed.repoDir},
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			return parsed, true, nil
		case "--allow-same-user":
			parsed.allowSameUser = true
			continue
		case "--claim":
			parsed.claimReview = true
			continue
		case "--force":
			parsed.force = true
			continue
		}
		matchedStr := false
		for _, sf := range strFlags {
			if val, ok, err := readFlagValue(args, &i, sf.names...); ok {
				if err != nil {
					return parsed, false, err
				}
				*sf.dst = val
				matchedStr = true
				break
			}
		}
		if matchedStr {
			continue
		}
		if val, ok, err := readFlagValue(args, &i, "--max-diff-chars"); ok {
			if err != nil {
				return parsed, false, err
			}
			n, pErr := parsePositiveFlagInt(val)
			if pErr != nil {
				return parsed, false, fmt.Errorf("--max-diff-chars must be a positive integer")
			}
			parsed.maxDiffChars = n
			continue
		}
		if val, ok, err := readFlagValue(args, &i, "--max-rounds"); ok {
			if err != nil {
				return parsed, false, err
			}
			n, pErr := parsePositiveFlagInt(val)
			if pErr != nil {
				return parsed, false, fmt.Errorf("--max-rounds must be a positive integer")
			}
			parsed.maxRounds, parsed.hasMaxRounds = n, true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return parsed, false, fmt.Errorf("unknown option: %s", arg)
		}
		if parsed.prArg != "" {
			return parsed, false, fmt.Errorf("unexpected argument: %s", arg)
		}
		parsed.prArg = arg
	}
	return parsed, false, nil
}

// RunReviewPack parses `slophound review-pack` arguments and builds a prompt-injection-fenced review dossier.
func RunReviewPack(args []string, deps board.Deps) int {
	deps = normalizeReviewDeps(deps)

	cliArgs, showHelp, err := parseReviewPackArgs(args, deps.WorkDir)
	if showHelp {
		printReviewPackUsage(deps.Stdout)
		return 0
	}
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: %v\n", err)
		return 2
	}
	repoDir := strings.TrimSpace(cliArgs.repoDir)
	if repoDir == "" {
		fmt.Fprintln(deps.Stderr, "slophound review-pack: --repo-dir must not be empty")
		return 2
	}
	deps.WorkDir = repoDir

	prNum, resolvedRepo, err := board.ParseRef(cliArgs.prArg, cliArgs.explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: %v\n", err)
		return 2
	}

	nowTime := time.Now().UTC()
	if deps.Now != nil {
		nowTime = deps.Now().UTC()
	}
	if strings.TrimSpace(cliArgs.nowArg) != "" {
		parsed, pErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(cliArgs.nowArg))
		if pErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound review-pack: invalid --now timestamp: %s\n", cliArgs.nowArg)
			return 2
		}
		nowTime = parsed.UTC()
	}

	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: %v\n", err)
		return 2
	}
	allowSameUser := cliArgs.allowSameUser || cfg.ReviewAllowSameUser()
	maxRounds := cfg.ReviewMaxRounds()
	if cliArgs.hasMaxRounds {
		maxRounds = cliArgs.maxRounds
	}

	if _, isExec := deps.Runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			fmt.Fprintln(deps.Stderr, "slophound review-pack: gh CLI is required")
			return 2
		}
	}

	repo, err := board.ResolveRepo(deps, resolvedRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: %v\n", err)
		return 2
	}

	pr, currentUser, rawDiff, code := fetchReviewPackInputs(deps, repo, prNum)
	if code != 0 {
		return code
	}

	if !allowSameUser && pr.Author.Login != "" && strings.EqualFold(pr.Author.Login, currentUser) {
		fmt.Fprintf(
			deps.Stderr,
			"slophound review-pack: self-review blocked: PR #%d author @%s matches current gh user @%s (pass --allow-same-user to override)\n",
			pr.Number, pr.Author.Login, currentUser,
		)
		return 1
	}

	gateInput := gatePR{
		Number:      pr.Number,
		URL:         pr.URL,
		Body:        pr.Body,
		BaseRefName: pr.BaseRefName,
		HeadRefOid:  pr.HeadRefOid,
		Labels:      pr.Labels,
		Reviews:     pr.Reviews,
		Comments:    pr.Comments,
	}
	gateRep := EvaluateReviewGateWithOptions(gateInput, GateOptions{
		MaxRounds:            maxRounds,
		AllowRebaseCarryover: cfg.ReviewAllowRebaseCarryover(),
		RepoDir:              repoDir,
		Deps:                 deps,
	})
	gateRep.Repo = repo
	if gateRep.Status == "CIRCUIT-BREAKER" && !cliArgs.force {
		fmt.Fprintf(
			deps.Stderr,
			"STOP: CIRCUIT-BREAKER — PR #%d (%s) requires human CODEOWNERS intervention (pass --force to override)\n",
			pr.Number, strings.Join(gateRep.Errors, "; "),
		)
		return 3
	}

	if cliArgs.claimReview {
		if _, err := AcquireReviewCASClaim(deps, repo, prNum, currentUser, cliArgs.agentName, nowTime); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review-pack: %v\n", err)
			return 1
		}
	}

	linkedIssues := fetchLinkedIssueContracts(deps, repo, pr.Body)
	priorEntries, _, _ := collectReviewsAndTracking(gateInput)
	var incDiff, incNote string
	if len(priorEntries) > 0 {
		prev := priorEntries[len(priorEntries)-1]
		incDiff, incNote = computeIncrementalDiff(repoDir, prev.checkedHead, pr.HeadRefOid)
	}

	metaCheck := ValidateMetadata(pr.Title, pr.HeadRefName, pr.Body)
	if cfg.RequireUIEvidence && len(cfg.UIPaths) > 0 {
		changedPaths := collectChangedPathsForReview(pr, rawDiff)
		metaCheck = append(metaCheck, ValidateUIEvidence(pr.Body, changedPaths, cfg)...)
	}
	localCheckSummary := runLocalPRDiffCheck(repoDir, pr, cfg)
	dossier := buildReviewDossier(reviewDossierInput{
		repo:            repo,
		reviewer:        currentUser,
		pr:              pr,
		rawDiff:         rawDiff,
		metaErrs:        metaCheck,
		localCheck:      localCheckSummary,
		gateReport:      gateRep,
		priorEntries:    priorEntries,
		linkedIssues:    linkedIssues,
		incrementalDiff: incDiff,
		incrementalNote: incNote,
		maxRounds:       maxRounds,
		maxDiffChars:    cliArgs.maxDiffChars,
	})

	if cliArgs.outFile != "" {
		if err := contract.WriteFileAtomic(cliArgs.outFile, []byte(dossier), 0o644); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound review-pack: write %s: %v\n", cliArgs.outFile, err)
			return 2
		}
		fmt.Fprintf(deps.Stdout, "slophound review-pack: wrote review dossier for PR #%d to %s\n", pr.Number, cliArgs.outFile)
		return 0
	}

	_, _ = io.WriteString(deps.Stdout, dossier)
	return 0
}

func fetchReviewPackInputs(deps board.Deps, repo string, prNum int) (reviewPR, string, string, int) {
	var prBytes, prErrOut, userBytes, userErrOut, diffBytes, diffErrOut []byte
	var prRunErr, userRunErr, diffRunErr error

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		prBytes, prErrOut, prRunErr = deps.Runner.Run(deps.WorkDir, nil, "gh", "pr", "view", strconv.Itoa(prNum), "--repo", repo, "--json", "number,title,body,author,baseRefName,headRefName,headRefOid,url,labels,files,reviews,comments,statusCheckRollup")
	}()
	go func() {
		defer wg.Done()
		userBytes, userErrOut, userRunErr = deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "user", "--jq", ".login")
	}()
	go func() {
		defer wg.Done()
		diffBytes, diffErrOut, diffRunErr = deps.Runner.Run(deps.WorkDir, nil, "gh", "pr", "diff", strconv.Itoa(prNum), "--repo", repo)
	}()
	wg.Wait()

	if prRunErr != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: gh pr view #%d: %s\n", prNum, firstNonEmptyErr(prErrOut, prRunErr))
		return reviewPR{}, "", "", 1
	}
	var pr reviewPR
	if err := json.Unmarshal(prBytes, &pr); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: parse PR JSON: %v\n", err)
		return reviewPR{}, "", "", 2
	}
	if userRunErr != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: gh api user: %s\n", firstNonEmptyErr(userErrOut, userRunErr))
		return reviewPR{}, "", "", 1
	}
	currentUser := strings.TrimSpace(string(userBytes))
	if currentUser == "" {
		fmt.Fprintln(deps.Stderr, "slophound review-pack: unable to determine current GitHub user")
		return reviewPR{}, "", "", 1
	}
	if diffRunErr != nil {
		fmt.Fprintf(deps.Stderr, "slophound review-pack: gh pr diff #%d: %s\n", prNum, firstNonEmptyErr(diffErrOut, diffRunErr))
		return reviewPR{}, "", "", 1
	}
	return pr, currentUser, string(diffBytes), 0
}

func firstExistingLocalRef(repoDir string, refs []string) string {
	for _, ref := range refs {
		if ref != "" && gitCommitExists(repoDir, ref) {
			return ref
		}
	}
	return ""
}

func refCandidates(ref string, originFirst bool) []string {
	r := strings.TrimSpace(ref)
	if r == "" {
		return nil
	}
	if strings.HasPrefix(r, "origin/") {
		if originFirst {
			return []string{r, strings.TrimPrefix(r, "origin/")}
		}
		return []string{r}
	}
	if originFirst {
		return []string{"origin/" + r, r}
	}
	return []string{r, "origin/" + r}
}

func runLocalPRDiffCheck(repoDir string, pr reviewPR, cfg config.Config) string {
	baseCandidates := append(refCandidates(pr.BaseRefName, true), "origin/main", "main")
	var headCandidates []string
	if h := strings.TrimSpace(pr.HeadRefOid); h != "" {
		headCandidates = append(headCandidates, h)
	}
	headCandidates = append(headCandidates, refCandidates(pr.HeadRefName, false)...)

	baseCandidate := firstExistingLocalRef(repoDir, baseCandidates)
	headCandidate := firstExistingLocalRef(repoDir, headCandidates)
	if baseCandidate == "" || headCandidate == "" {
		return "skipped (local base/head refs not checked out)"
	}

	diffRes, err := gitdiff.Inspect(gitdiff.Options{RepoDir: repoDir, BaseRef: baseCandidate, HeadRef: headCandidate})
	if err != nil {
		return fmt.Sprintf("skipped (%v)", err)
	}

	ruleCounts := make(map[string]int)
	totalFindings := 0
	recordRule := func(ruleID string) {
		id := strings.TrimSpace(ruleID)
		if id == "" {
			id = "unknown"
		}
		ruleCounts[id]++
		totalFindings++
	}

	for _, v := range gitdiff.Evaluate(diffRes, cfg) {
		recordRule(v.RuleID)
	}
	for _, f := range secrets.Scan(diffRes) {
		recordRule(f.RuleID)
	}
	customRules := make([]slop.CustomRuleSpec, 0, len(cfg.CustomRules))
	for _, cr := range cfg.CustomRules {
		customRules = append(customRules, slop.CustomRuleSpec{ID: cr.ID, Message: cr.Message, Glob: cr.Glob, Pattern: cr.Pattern, Severity: cr.Severity})
	}
	for _, f := range slop.ScanWithOptions(diffRes, slop.Options{RepoDir: repoDir, CustomRules: customRules, GlobMatcher: gitdiff.MatchGlob}) {
		recordRule(f.RuleID)
	}

	reg := all.DefaultRegistry()
	packNames := cfg.Packs
	if packNames == nil {
		packNames = config.DetectStacks(repoDir)
	}
	checkIn := packs.CheckInput{RepoDir: repoDir, Diff: diffRes, RequireSHAPins: cfg.RequireSHAPins}
	for _, name := range packNames {
		if p, ok := reg.Lookup(name); ok {
			var pf []packs.Finding
			if ep, hasErr := p.(packs.ErrorPack); hasErr {
				var pErr error
				pf, pErr = ep.CheckWithError(checkIn)
				if pErr != nil {
					continue
				}
			} else {
				pf = p.Check(checkIn)
			}
			for _, f := range pf {
				recordRule(f.RuleID)
			}
		}
	}

	if totalFindings == 0 {
		return fmt.Sprintf("PASS (0 findings across %d changed file(s))", len(diffRes.Entries))
	}
	ruleIDs := make([]string, 0, len(ruleCounts))
	for id := range ruleCounts {
		ruleIDs = append(ruleIDs, id)
	}
	sort.Strings(ruleIDs)
	parts := make([]string, 0, len(ruleIDs))
	for _, id := range ruleIDs {
		parts = append(parts, fmt.Sprintf("%s (%d)", id, ruleCounts[id]))
	}
	return fmt.Sprintf("FAIL: %s (%d finding(s) across %d changed file(s))", strings.Join(parts, ", "), totalFindings, len(diffRes.Entries))
}

func collectChangedPathsForReview(pr reviewPR, rawDiff string) []string {
	seen := make(map[string]bool)
	var out []string
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && p != "/dev/null" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, f := range pr.Files {
		addPath(f.Path)
	}
	for _, line := range strings.Split(strings.ReplaceAll(rawDiff, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "--- a/") {
			addPath(strings.TrimPrefix(line, "--- a/"))
		} else if strings.HasPrefix(line, "+++ b/") {
			addPath(strings.TrimPrefix(line, "+++ b/"))
		} else if strings.HasPrefix(line, "rename from ") {
			addPath(strings.TrimPrefix(line, "rename from "))
		}
	}
	return out
}

func gitCommitExists(repoDir, ref string) bool {
	if !isSafeGitRef(ref) {
		return false
	}
	cmd := exec.Command("git", "-C", repoDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return cmd.Run() == nil
}

func printReviewPackUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound review-pack <pr-number> [options]

Options:
  --claim                  Acquire a 1h CAS review lease before generating the dossier
  --agent <name>           Agent label recorded in Review-Claimed-By comment (default slophound)
  --now <ISO8601>          Override current UTC timestamp
  --repo <owner/repo>      Target GitHub repository (defaults to origin remote)
  --repo-dir <dir>         Local repository directory for guardrail check (default '.')
  --out <file>             Write dossier markdown to file instead of stdout
  --allow-same-user        Allow generating a review pack when PR author == current gh user
  --max-diff-chars <N>     Maximum characters for diff sections before omitting files (default 60000)
  --max-rounds <N>         Maximum review rounds before CIRCUIT-BREAKER (default from .slophound.json or 3)
  --force                  Bypass CIRCUIT-BREAKER / status:blocked-human hard-stop
  -h, --help               Show review-pack usage
`)
}
