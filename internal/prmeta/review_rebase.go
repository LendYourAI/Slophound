package prmeta

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
)

// RebaseCheckResult captures the deterministic result of CheckRebaseEquivalence.
type RebaseCheckResult struct {
	Status           string   `json:"status"`
	Reason           string   `json:"reason,omitempty"`
	BaseRef          string   `json:"base_ref,omitempty"`
	MergeBaseOld     string   `json:"merge_base_old,omitempty"`
	MergeBaseNew     string   `json:"merge_base_new,omitempty"`
	OverlappingFiles []string `json:"overlapping_files,omitempty"`
	SensitiveFiles   []string `json:"sensitive_files,omitempty"`
}

type rebaseResolvedContext struct {
	baseRef       string
	checkedHead   string
	currentHead   string
	checkedCommit string
	currentCommit string
	mbOld         string
	mbNew         string
}

// CheckRebaseEquivalence verifies whether an APPROVE review on checkedHead remains
// equivalent on currentHead after a clean rebase onto baseRef.
func CheckRebaseEquivalence(deps board.Deps, repoDir, baseRef, checkedHead, currentHead string) RebaseCheckResult {
	if deps.Runner == nil {
		deps.Runner = board.ExecRunner{}
	}
	if strings.TrimSpace(repoDir) == "" {
		repoDir = deps.WorkDir
	}
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}

	ctx, failRes := resolveRebaseInputs(deps, repoDir, strings.TrimSpace(baseRef), strings.TrimSpace(checkedHead), strings.TrimSpace(currentHead))
	if failRes != nil {
		return *failRes
	}
	newPID, failRes := verifyRebasePatchIDs(deps, repoDir, ctx)
	if failRes != nil {
		return *failRes
	}
	return verifyRebaseNonOverlapping(deps, repoDir, ctx, newPID)
}

func resolveRebaseInputs(deps board.Deps, repoDir, baseRef, checkedHead, currentHead string) (rebaseResolvedContext, *RebaseCheckResult) {
	if !isSafeGitRef(baseRef) {
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status: "REBASE-VERIFY-NEEDED",
			Reason: "base branch is empty or invalid; run 'git fetch origin' and re-run review-gate",
		}
	}
	if !isSafeGitRef(checkedHead) || !isSafeGitRef(currentHead) {
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status: "STALE-REVIEW",
			Reason: "checkedHead or headRefOid is empty or invalid; re-review required",
		}
	}

	resolvedBase, ok := resolveBaseCommit(deps, repoDir, baseRef)
	if !ok {
		shortBase := strings.TrimPrefix(baseRef, "origin/")
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status: "REBASE-VERIFY-NEEDED",
			Reason: fmt.Sprintf("base ref %q not found locally; run 'git fetch origin %s' and re-verify", baseRef, shortBase),
		}
	}

	checkedCommit, ok := resolveLocalCommit(deps, repoDir, checkedHead)
	if !ok {
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status:  "REBASE-VERIFY-NEEDED",
			BaseRef: resolvedBase,
			Reason:  fmt.Sprintf("checked head %s not found locally (shallow clone or unfetched commit); run 'git fetch origin' (or 'git fetch --unshallow')", shortSHA(checkedHead)),
		}
	}

	currentCommit, ok := resolveLocalCommit(deps, repoDir, currentHead)
	if !ok {
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status:  "REBASE-VERIFY-NEEDED",
			BaseRef: resolvedBase,
			Reason:  fmt.Sprintf("current head %s not found locally (shallow clone or unfetched commit); run 'git fetch origin' (or 'git fetch --unshallow')", shortSHA(currentHead)),
		}
	}

	mbOld, err := gitMergeBase(deps, repoDir, resolvedBase, checkedCommit)
	if err != nil {
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status:  "REBASE-VERIFY-NEEDED",
			BaseRef: resolvedBase,
			Reason:  fmt.Sprintf("cannot compute merge-base for checked head %s against %s (%v); run 'git fetch --unshallow' or 'git fetch origin'", shortSHA(checkedHead), resolvedBase, err),
		}
	}

	mbNew, err := gitMergeBase(deps, repoDir, resolvedBase, currentCommit)
	if err != nil {
		return rebaseResolvedContext{}, &RebaseCheckResult{
			Status:       "REBASE-VERIFY-NEEDED",
			BaseRef:      resolvedBase,
			MergeBaseOld: mbOld,
			Reason:       fmt.Sprintf("cannot compute merge-base for current head %s against %s (%v); run 'git fetch --unshallow' or 'git fetch origin'", shortSHA(currentHead), resolvedBase, err),
		}
	}

	return rebaseResolvedContext{
		baseRef:       resolvedBase,
		checkedHead:   checkedHead,
		currentHead:   currentHead,
		checkedCommit: checkedCommit,
		currentCommit: currentCommit,
		mbOld:         mbOld,
		mbNew:         mbNew,
	}, nil
}

func verifyRebasePatchIDs(deps board.Deps, repoDir string, ctx rebaseResolvedContext) (string, *RebaseCheckResult) {
	oldPID, oldEmpty, err := gitPatchID(deps, repoDir, ctx.mbOld, ctx.checkedCommit)
	if err != nil {
		return "", &RebaseCheckResult{
			Status:       "REBASE-VERIFY-NEEDED",
			BaseRef:      ctx.baseRef,
			MergeBaseOld: ctx.mbOld,
			MergeBaseNew: ctx.mbNew,
			Reason:       fmt.Sprintf("failed to compute stable patch-id for %s: %v", shortSHA(ctx.checkedHead), err),
		}
	}
	newPID, newEmpty, err := gitPatchID(deps, repoDir, ctx.mbNew, ctx.currentCommit)
	if err != nil {
		return "", &RebaseCheckResult{
			Status:       "REBASE-VERIFY-NEEDED",
			BaseRef:      ctx.baseRef,
			MergeBaseOld: ctx.mbOld,
			MergeBaseNew: ctx.mbNew,
			Reason:       fmt.Sprintf("failed to compute stable patch-id for %s: %v", shortSHA(ctx.currentHead), err),
		}
	}
	if oldEmpty != newEmpty || oldPID != newPID {
		return "", &RebaseCheckResult{
			Status:       "STALE-REVIEW",
			BaseRef:      ctx.baseRef,
			MergeBaseOld: ctx.mbOld,
			MergeBaseNew: ctx.mbNew,
			Reason:       fmt.Sprintf("PR diff changed between checked head %s and current head %s (patch-id mismatch); re-review required", shortSHA(ctx.checkedHead), shortSHA(ctx.currentHead)),
		}
	}
	if oldEmpty && newEmpty {
		return "", &RebaseCheckResult{
			Status:       "STALE-REVIEW",
			BaseRef:      ctx.baseRef,
			MergeBaseOld: ctx.mbOld,
			MergeBaseNew: ctx.mbNew,
			Reason:       "PR diff is empty; cannot verify rebase equivalence",
		}
	}
	return newPID, nil
}

func verifyRebaseNonOverlapping(deps board.Deps, repoDir string, ctx rebaseResolvedContext, newPID string) RebaseCheckResult {
	baseFiles, err := gitDiffNameOnlyZ(deps, repoDir, ctx.mbOld, ctx.mbNew)
	if err != nil {
		return RebaseCheckResult{
			Status:       "REBASE-VERIFY-NEEDED",
			BaseRef:      ctx.baseRef,
			MergeBaseOld: ctx.mbOld,
			MergeBaseNew: ctx.mbNew,
			Reason:       fmt.Sprintf("failed to list base branch changes (%s..%s): %v", shortSHA(ctx.mbOld), shortSHA(ctx.mbNew), err),
		}
	}
	prFiles, err := gitDiffNameOnlyZ(deps, repoDir, ctx.mbNew, ctx.currentCommit)
	if err != nil {
		return RebaseCheckResult{
			Status:       "REBASE-VERIFY-NEEDED",
			BaseRef:      ctx.baseRef,
			MergeBaseOld: ctx.mbOld,
			MergeBaseNew: ctx.mbNew,
			Reason:       fmt.Sprintf("failed to list PR changed files (%s..%s): %v", shortSHA(ctx.mbNew), shortSHA(ctx.currentCommit), err),
		}
	}

	overlapping, sensitive := classifyBaseConflicts(baseFiles, prFiles)
	if len(overlapping) > 0 || len(sensitive) > 0 {
		return RebaseCheckResult{
			Status:           "REBASE-VERIFY-NEEDED",
			BaseRef:          ctx.baseRef,
			MergeBaseOld:     ctx.mbOld,
			MergeBaseNew:     ctx.mbNew,
			OverlappingFiles: overlapping,
			SensitiveFiles:   sensitive,
			Reason:           formatRebaseConflictReason(overlapping, sensitive),
		}
	}

	return RebaseCheckResult{
		Status:       "REBASE-EQUIVALENT",
		BaseRef:      ctx.baseRef,
		MergeBaseOld: ctx.mbOld,
		MergeBaseNew: ctx.mbNew,
		Reason:       fmt.Sprintf("rebase-equivalent approval carried over from %s to %s on %s (patch-id %s)", shortSHA(ctx.checkedHead), shortSHA(ctx.currentHead), ctx.baseRef, shortSHA(newPID)),
	}
}

func isSafeGitRef(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return false
	}
	return !strings.ContainsAny(ref, " \t\r\n\x00")
}

func resolveBaseCommit(deps board.Deps, repoDir, baseRef string) (string, bool) {
	var candidates []string
	if strings.HasPrefix(baseRef, "origin/") {
		candidates = []string{baseRef}
	} else {
		candidates = []string{"origin/" + baseRef, baseRef}
	}
	for _, cand := range candidates {
		if _, ok := resolveLocalCommit(deps, repoDir, cand); ok {
			return cand, true
		}
	}
	return "", false
}

func resolveLocalCommit(deps board.Deps, repoDir, ref string) (string, bool) {
	if !isSafeGitRef(ref) {
		return "", false
	}
	out, _, err := deps.Runner.Run(repoDir, nil, "git", "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", false
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "", false
	}
	return sha, true
}

func gitMergeBase(deps board.Deps, repoDir, a, b string) (string, error) {
	out, errOut, err := deps.Runner.Run(repoDir, nil, "git", "merge-base", a, b)
	if err != nil {
		msg := strings.TrimSpace(string(errOut))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	mb := strings.TrimSpace(string(out))
	if mb == "" {
		return "", fmt.Errorf("empty merge-base")
	}
	return mb, nil
}

func gitPatchID(deps board.Deps, repoDir, baseSHA, headSHA string) (patchID string, empty bool, err error) {
	diffOut, errOut, err := deps.Runner.Run(repoDir, nil, "git", "diff", "--no-color", "--no-ext-diff", baseSHA, headSHA, "--")
	if err != nil {
		msg := strings.TrimSpace(string(errOut))
		if msg == "" {
			msg = err.Error()
		}
		return "", false, fmt.Errorf("git diff: %s", msg)
	}
	if len(bytes.TrimSpace(diffOut)) == 0 {
		return "", true, nil
	}
	pidOut, pidErr, err := deps.Runner.Run(repoDir, diffOut, "git", "patch-id", "--stable")
	if err != nil {
		msg := strings.TrimSpace(string(pidErr))
		if msg == "" {
			msg = err.Error()
		}
		return "", false, fmt.Errorf("git patch-id: %s", msg)
	}
	fields := strings.Fields(string(pidOut))
	if len(fields) == 0 {
		return "", true, nil
	}
	return strings.ToLower(fields[0]), false, nil
}

func gitDiffNameOnlyZ(deps board.Deps, repoDir, a, b string) ([]string, error) {
	out, errOut, err := deps.Runner.Run(repoDir, nil, "git", "diff", "--name-only", "-z", a, b, "--")
	if err != nil {
		msg := strings.TrimSpace(string(errOut))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	var files []string
	for _, raw := range bytes.Split(out, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		files = append(files, string(raw))
	}
	return files, nil
}

func classifyBaseConflicts(baseFiles, prFiles []string) (overlapping, sensitive []string) {
	prSet := make(map[string]bool, len(prFiles))
	for _, f := range prFiles {
		prSet[f] = true
	}
	overlapSet := make(map[string]bool)
	sensSet := make(map[string]bool)
	for _, bf := range baseFiles {
		if prSet[bf] {
			overlapSet[bf] = true
		}
		if isRebaseSensitiveFile(bf) {
			sensSet[bf] = true
		}
	}
	for f := range overlapSet {
		overlapping = append(overlapping, f)
	}
	for f := range sensSet {
		sensitive = append(sensitive, f)
	}
	sort.Strings(overlapping)
	sort.Strings(sensitive)
	return overlapping, sensitive
}

func isRebaseSensitiveFile(p string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")))
	switch base {
	case "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock",
		"cargo.toml", "cargo.lock", "go.mod", "go.sum", "pyproject.toml",
		"tokens.css", ".slophound.json":
		return true
	}
	return strings.HasPrefix(base, "vite.config.") ||
		(strings.HasPrefix(base, "tsconfig") && strings.HasSuffix(base, ".json")) ||
		strings.HasPrefix(base, "svelte.config.") ||
		strings.HasPrefix(base, "next.config.")
}

func formatRebaseConflictReason(overlapping, sensitive []string) string {
	var parts []string
	if len(overlapping) > 0 {
		parts = append(parts, "overlapping base file(s): "+strings.Join(overlapping, ", "))
	}
	if len(sensitive) > 0 {
		parts = append(parts, "base modified manifest/config/token file(s): "+strings.Join(sensitive, ", "))
	}
	return "rebase verification required (" + strings.Join(parts, "; ") + ")"
}

func resolveGateRebase(pr gatePR, checkedHead string, opts GateOptions) (carryover bool, failStatus string, reason string) {
	canCheck := opts.AllowRebaseCarryover &&
		strings.TrimSpace(checkedHead) != "" &&
		strings.TrimSpace(pr.HeadRefOid) != "" &&
		(opts.CheckRebase != nil || (strings.TrimSpace(opts.RepoDir) != "" && strings.TrimSpace(pr.BaseRefName) != ""))
	if !canCheck {
		return false, "STALE-REVIEW", fmt.Sprintf("latest review checks head %s, which does not match current headRefOid %s", shortSHA(checkedHead), shortSHA(pr.HeadRefOid))
	}

	var res RebaseCheckResult
	if opts.CheckRebase != nil {
		res = opts.CheckRebase(pr.BaseRefName, checkedHead, pr.HeadRefOid)
	} else {
		res = CheckRebaseEquivalence(opts.Deps, opts.RepoDir, pr.BaseRefName, checkedHead, pr.HeadRefOid)
	}

	switch res.Status {
	case "REBASE-EQUIVALENT":
		return true, "", res.Reason
	case "REBASE-VERIFY-NEEDED":
		return false, "REBASE-VERIFY-NEEDED", res.Reason
	default:
		msg := res.Reason
		if msg == "" {
			msg = fmt.Sprintf("latest review checks head %s, which does not match current headRefOid %s", shortSHA(checkedHead), shortSHA(pr.HeadRefOid))
		}
		return false, "STALE-REVIEW", msg
	}
}

type gateJSONParseError struct {
	err error
}

func (e *gateJSONParseError) Error() string {
	return fmt.Sprintf("parse PR JSON: %v", e.err)
}

func fetchGatePRWithBase(deps board.Deps, repo string, prNum int) (gatePR, error) {
	prBytes, prErr, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"pr", "view", strconv.Itoa(prNum),
		"--repo", repo,
		"--json", "number,url,baseRefName,headRefOid,labels,reviews,comments",
	)
	if err != nil {
		return gatePR{}, fmt.Errorf("gh pr view #%d: %s", prNum, firstNonEmptyErr(prErr, err))
	}
	var pr gatePR
	if err := json.Unmarshal(prBytes, &pr); err != nil {
		return gatePR{}, &gateJSONParseError{err: err}
	}
	return pr, nil
}

type reviewGateCLIArgs struct {
	prArg        string
	explicitRepo string
	repoDir      string
	hasRepoDir   bool
	maxRounds    int
	hasMaxRounds bool
	format       string
}

func parseReviewGateArgs(args []string) (reviewGateCLIArgs, bool, error) {
	parsed := reviewGateCLIArgs{maxRounds: 3, format: "text"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			return parsed, true, nil
		}
		if val, matched, err := readFlagValue(args, &i, "--repo", "-R"); matched {
			if err != nil {
				return parsed, false, err
			}
			parsed.explicitRepo = val
			continue
		}
		if val, matched, err := readFlagValue(args, &i, "--repo-dir"); matched {
			if err != nil {
				return parsed, false, err
			}
			parsed.repoDir = strings.TrimSpace(val)
			if parsed.repoDir == "" {
				return parsed, false, fmt.Errorf("--repo-dir must not be empty")
			}
			parsed.hasRepoDir = true
			continue
		}
		if val, matched, err := readFlagValue(args, &i, "--max-rounds"); matched {
			if err != nil {
				return parsed, false, err
			}
			n, err := parsePositiveFlagInt(val)
			if err != nil {
				return parsed, false, fmt.Errorf("--max-rounds must be a positive integer")
			}
			parsed.maxRounds = n
			parsed.hasMaxRounds = true
			continue
		}
		if val, matched, err := readFlagValue(args, &i, "--format"); matched {
			if err != nil {
				return parsed, false, err
			}
			parsed.format = val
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
	if parsed.format != "text" && parsed.format != "json" {
		return parsed, false, fmt.Errorf("invalid --format %q (expected text or json)", parsed.format)
	}
	return parsed, false, nil
}
