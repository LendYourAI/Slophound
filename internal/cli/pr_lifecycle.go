package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/cmdrun"
	"github.com/LendYourAI/slophound/internal/prmeta"
)

func (a *App) failPR(sub string, code int, format string, args ...any) int {
	fmt.Fprintf(a.Stderr, "slophound pr %s: %s\n", sub, fmt.Sprintf(format, args...))
	return code
}

func (a *App) initPRTarget(sub, prArg, explicitRepo, rawRepoDir string) (board.Deps, string, string, int, int) {
	prNum, resolvedRepo, err := board.ParseRef(prArg, explicitRepo)
	if err != nil {
		return board.Deps{}, "", "", 0, a.failPRUsage(sub, err.Error())
	}
	repoDir := resolveCLIRepoDir(a.WorkDir, rawRepoDir)
	deps := a.boardDeps()
	deps.WorkDir = repoDir
	repo, err := resolvePRRepoAndGH(deps, resolvedRepo, false)
	if err != nil {
		return board.Deps{}, "", "", 0, a.failPR(sub, 2, "%v", err)
	}
	return deps, repoDir, repo, prNum, 0
}

func (a *App) loadOptionalPRProof(sub, repoDir, proofPath string) (*cmdrun.ProofOfExecution, int) {
	if proofPath == "" {
		return nil, 0
	}
	proof, code, err := prmeta.ValidateProofFile(repoDir, proofPath)
	if err != nil {
		return nil, a.failPR(sub, code, "%v", err)
	}
	return proof, 0
}

func (a *App) runPROpen(args []string) int {
	opts, code := a.parsePRSubArgs("open", args)
	if code >= 0 {
		return code
	}
	if opts.baseRef != "" && !isSafeGitRefCLI(opts.baseRef) {
		return a.failPRUsage("open", fmt.Sprintf("invalid --base ref %q", opts.baseRef))
	}
	if opts.headRef != "" && !isSafeGitRefCLI(opts.headRef) {
		return a.failPRUsage("open", fmt.Sprintf("invalid --head ref %q", opts.headRef))
	}
	repoDir := resolveCLIRepoDir(a.WorkDir, opts.repoDir)
	deps := a.boardDeps()
	deps.WorkDir = repoDir

	headBranch := strings.TrimPrefix(strings.TrimSpace(opts.headRef), "origin/")
	if headBranch == "" {
		if headBranch = detectBranchViaRunner(repoDir, deps.Runner); headBranch == "" {
			return a.failPRUsage("open", "detached HEAD: check out a branch or pass --head <branch>")
		}
	}
	body, bCode, err := readPRBodyInput(opts.bodyFile, opts.bodyText, opts.hasBody, a.Stdin)
	if err != nil {
		return a.failPR("open", bCode, "%v", err)
	}
	if proof, pCode := a.loadOptionalPRProof("open", repoDir, opts.proofPath); pCode != 0 {
		return pCode
	} else if proof != nil {
		_, body = applyVerificationUpdate(body, proof, prCLIOpts{})
	}
	if err := scanPRPayloadForSecrets(opts.title, body); err != nil {
		return a.failPR("open", 1, "%v", err)
	}

	localBase := resolveLocalDiffBase(repoDir, deps.Runner, opts.baseRef, "")
	ghBase := strings.TrimPrefix(opts.baseRef, "origin/")
	if ghBase == "" {
		ghBase = strings.TrimPrefix(localBase, "origin/")
	}
	if ghBase == "" {
		ghBase = "main"
	}
	localHead := "HEAD"
	if opts.headRef != "" && gitCommitExistsViaRunner(repoDir, deps.Runner, opts.headRef) {
		localHead = opts.headRef
	}
	notices, preCode := a.runPRPrePRGate(repoDir, opts.title, headBranch, localBase, localHead, body, opts.proofPath, opts.skipPaths)
	if preCode != 0 {
		return preCode
	}
	repo, err := resolvePRRepoAndGH(deps, opts.repo, opts.dryRun)
	if err != nil {
		return a.failPR("open", 2, "%v", err)
	}

	var syncedIssues []int
	targetLabel := ""
	if !opts.draft {
		targetLabel, syncedIssues = "status:needs-review", extractClosingIssuesCLI(body)
	}
	res := PROpenResult{
		OK: true, Action: "dry-run", Repo: repo, Title: opts.title,
		Branch: headBranch, Base: ghBase, Draft: opts.draft, DryRun: opts.dryRun,
		TargetLabel: targetLabel, SyncedIssues: syncedIssues, MetaNotices: notices,
	}
	if !opts.dryRun {
		if err := a.execPROpenGitHub(deps, repo, opts, headBranch, ghBase, body, syncedIssues, &res); err != nil {
			return a.failPR("open", 1, "%v", err)
		}
	}
	return a.emitPRResult(opts.format, res, func() { renderPROpenText(a.Stdout, res) })
}

func (a *App) execPROpenGitHub(deps board.Deps, repo string, opts prCLIOpts, headBranch, ghBase, body string, syncedIssues []int, res *PROpenResult) error {
	existing, found, err := findOpenPRForBranch(deps, repo, headBranch)
	if err != nil {
		return err
	}
	if found {
		if err := runGHPREditBody(deps, repo, existing.Number, opts.title, body); err != nil {
			return err
		}
		res.Action, res.PRNumber, res.PRURL = "updated", existing.Number, existing.URL
		if !opts.draft {
			if err := syncLifecycleLabelNeedsReview(deps, "pr", repo, existing.Number, existing.Labels, false); err != nil {
				return err
			}
		}
	} else {
		createArgs := []string{"pr", "create", "--repo", repo, "--base", ghBase, "--head", headBranch, "--title", opts.title, "--body-file", "-"}
		if opts.draft {
			createArgs = append(createArgs, "--draft")
		}
		out, errOut, cErr := deps.Runner.Run(deps.WorkDir, []byte(body), "gh", append(createArgs, "--")...)
		if cErr != nil {
			return fmt.Errorf("gh pr create: %s", firstNonEmptyErrCLI(errOut, cErr))
		}
		prURL, prNum, pErr := parsePRURLNumber(string(out))
		if pErr != nil {
			return pErr
		}
		res.Action, res.PRNumber, res.PRURL = "created", prNum, prURL
		if !opts.draft {
			if err := syncLifecycleLabelNeedsReview(deps, "pr", repo, prNum, nil, false); err != nil {
				return err
			}
		}
	}
	if !opts.draft {
		return syncClosingIssuesNeedsReview(deps, repo, syncedIssues)
	}
	return nil
}

func (a *App) runPRSyncBody(args []string) int {
	opts, code := a.parsePRSubArgs("sync-body", args)
	if code >= 0 {
		return code
	}
	deps, repoDir, repo, prNum, iCode := a.initPRTarget("sync-body", opts.prArg, opts.repo, opts.repoDir)
	if iCode != 0 {
		return iCode
	}
	proof, pCode := a.loadOptionalPRProof("sync-body", repoDir, opts.proofPath)
	if pCode != 0 {
		return pCode
	}
	pr, err := fetchPRView(deps, repo, prNum, "number,url,title,body,headRefName,baseRefName")
	if err != nil {
		return a.failPR("sync-body", 1, "%v", err)
	}
	verifSec, updatedBody := applyVerificationUpdate(pr.Body, proof, opts)
	if err := scanPRPayloadForSecrets(pr.Title, updatedBody); err != nil {
		return a.failPR("sync-body", 1, "%v", err)
	}
	branch := strings.TrimSpace(pr.HeadRefName)
	if branch == "" {
		branch = detectBranchViaRunner(repoDir, deps.Runner)
	}
	if errs := prmeta.ValidateMetadata(pr.Title, branch, updatedBody); len(errs) > 0 {
		for _, e := range errs {
			a.failPR("sync-body", 1, "%s", e)
		}
		return 1
	}
	if !opts.dryRun {
		if err := runGHPREditBody(deps, repo, prNum, "", updatedBody); err != nil {
			return a.failPR("sync-body", 1, "%v", err)
		}
	}
	res := PRSyncBodyResult{OK: true, Repo: repo, PRNumber: prNum, PRURL: pr.URL, DryRun: opts.dryRun, Verification: verifSec, Body: updatedBody}
	return a.emitPRResult(opts.format, res, func() { renderPRSyncBodyText(a.Stdout, res) })
}

func (a *App) runPRReady(args []string) int {
	opts, code := a.parsePRSubArgs("ready", args)
	if code >= 0 {
		return code
	}
	deps, repoDir, repo, prNum, iCode := a.initPRTarget("ready", opts.prArg, opts.repo, opts.repoDir)
	if iCode != 0 {
		return iCode
	}
	proof, pCode := a.loadOptionalPRProof("ready", repoDir, opts.proofPath)
	if pCode != 0 {
		return pCode
	}
	pr, err := fetchPRView(deps, repo, prNum, "number,url,title,body,isDraft,headRefName,baseRefName,labels")
	if err != nil {
		return a.failPR("ready", 1, "%v", err)
	}
	updatedBody, bodySynced := pr.Body, false
	if proof != nil {
		_, updatedBody = applyVerificationUpdate(pr.Body, proof, prCLIOpts{})
		bodySynced = updatedBody != pr.Body
	}
	if err := scanPRPayloadForSecrets(pr.Title, updatedBody); err != nil {
		return a.failPR("ready", 1, "%v", err)
	}
	branch := strings.TrimSpace(pr.HeadRefName)
	if branch == "" {
		branch = detectBranchViaRunner(repoDir, deps.Runner)
	}
	localBase := resolveLocalDiffBase(repoDir, deps.Runner, opts.baseRef, pr.BaseRefName)
	localHead := "HEAD"
	if opts.headRef != "" {
		localHead = opts.headRef
	}
	notices, preCode := a.runPRPrePRGate(repoDir, pr.Title, branch, localBase, localHead, updatedBody, opts.proofPath, opts.skipPaths)
	if preCode != 0 {
		return preCode
	}

	syncedIssues := extractClosingIssuesCLI(updatedBody)
	if !opts.dryRun {
		if bodySynced {
			if err := runGHPREditBody(deps, repo, prNum, "", updatedBody); err != nil {
				return a.failPR("ready", 1, "%v", err)
			}
		}
		if pr.IsDraft {
			if _, errOut, rErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "pr", "ready", "--repo", repo, "--", strconv.Itoa(prNum)); rErr != nil {
				return a.failPR("ready", 1, "gh pr ready #%d: %s", prNum, firstNonEmptyErrCLI(errOut, rErr))
			}
		}
		if err := syncLifecycleLabelNeedsReview(deps, "pr", repo, prNum, pr.Labels, false); err != nil {
			return a.failPR("ready", 1, "%v", err)
		}
		if err := syncClosingIssuesNeedsReview(deps, repo, syncedIssues); err != nil {
			return a.failPR("ready", 1, "%v", err)
		}
	}
	res := PRReadyResult{
		OK: true, Repo: repo, PRNumber: prNum, PRURL: pr.URL, WasDraft: pr.IsDraft,
		BodySynced: bodySynced, DryRun: opts.dryRun, SyncedIssues: syncedIssues, MetaNotices: notices,
	}
	return a.emitPRResult(opts.format, res, func() { renderPRReadyText(a.Stdout, res) })
}

func (a *App) runPRMerge(args []string) int {
	opts, code := a.parsePRSubArgs("merge", args)
	if code >= 0 {
		return code
	}
	deps, repoDir, repo, prNum, iCode := a.initPRTarget("merge", opts.prArg, opts.repo, opts.repoDir)
	if iCode != 0 {
		return iCode
	}
	pr, err := fetchPRView(deps, repo, prNum, "number,url,title,body,isDraft,headRefName,headRefOid,baseRefName,labels,reviews,comments,statusCheckRollup")
	if err != nil {
		return a.failPR("merge", 1, "%v", err)
	}

	res := PRMergeResult{
		Repo: repo, PRNumber: prNum, PRURL: pr.URL, HeadRefName: pr.HeadRefName, BaseRefName: pr.BaseRefName,
		DryRun: opts.dryRun, DeleteBranch: opts.deleteBranch, CIChecksTotal: len(pr.StatusCheckRollup),
	}
	failMerge := func(exitCode int, msgs ...string) int {
		res.Errors = append(res.Errors, msgs...)
		for _, m := range msgs {
			a.failPR("merge", exitCode, "%s", m)
		}
		if opts.format == "json" {
			_ = writeIndentedJSON(a.Stdout, res)
		}
		return exitCode
	}

	if hasLabelCLI(pr.Labels, "status:blocked-human") {
		res.BlockedHuman = true
		return failMerge(3, fmt.Sprintf("PR #%d is labelled status:blocked-human; human intervention required", prNum))
	}
	if pr.IsDraft {
		return failMerge(1, fmt.Sprintf("PR #%d is a Draft; run `slophound pr ready %d` first", prNum, prNum))
	}
	res.CIFailing, res.CIPending = evaluateStatusCheckRollup(pr.StatusCheckRollup)
	if len(res.CIFailing) > 0 || len(res.CIPending) > 0 {
		var msgs []string
		if len(res.CIFailing) > 0 {
			msgs = append(msgs, "CI check(s) failed: "+strings.Join(res.CIFailing, ", "))
		}
		if len(res.CIPending) > 0 {
			msgs = append(msgs, "CI check(s) pending/incomplete: "+strings.Join(res.CIPending, ", "))
		}
		return failMerge(1, msgs...)
	}

	gateRep, gateCode, gateErr := runPRReviewGate(deps, repoDir, repo, prNum)
	res.ReviewGate = &gateRep
	if gateErr != nil || gateCode == 2 {
		return failMerge(2, fmt.Sprintf("review-gate error: %v", gateErr))
	}
	dryAutoTracked := false
	if !gateRep.OK && gateRep.Status == "UNTRACKED-NITS" && opts.autoTrackNITs {
		tRes, tErr := prmeta.TrackUntrackedNITs(prmeta.TrackNITsOptions{PRNumber: prNum, Repo: repo, DryRun: opts.dryRun}, deps)
		if tErr != nil {
			return failMerge(1, fmt.Sprintf("auto-track-nits failed: %v", tErr))
		}
		res.AutoTrackedNITs, res.TrackedNITIssue = tRes.UntrackedNITs, tRes.IssueNumber
		if !tRes.NoOp {
			if opts.dryRun {
				dryAutoTracked = true
			} else if gateRep, gateCode, gateErr = runPRReviewGate(deps, repoDir, repo, prNum); gateErr != nil || gateCode == 2 {
				return failMerge(2, fmt.Sprintf("review-gate re-check error: %v", gateErr))
			} else {
				res.ReviewGate = &gateRep
			}
		}
	}
	if !gateRep.OK && !dryAutoTracked {
		if len(gateRep.Errors) > 0 {
			return failMerge(1, gateRep.Errors...)
		}
		return failMerge(1, fmt.Sprintf("review-gate failed with status %s", gateRep.Status))
	}
	if opts.dryRun {
		res.OK = true
		return a.emitPRResult(opts.format, res, func() { renderPRMergeText(a.Stdout, res) })
	}

	mergeArgs := []string{"pr", "merge", "--repo", repo, "--squash"}
	if opts.deleteBranch {
		mergeArgs = append(mergeArgs, "--delete-branch")
	}
	if _, errOut, mErr := deps.Runner.Run(deps.WorkDir, nil, "gh", append(mergeArgs, "--", strconv.Itoa(prNum))...); mErr != nil {
		return failMerge(1, fmt.Sprintf("gh pr merge #%d: %s", prNum, firstNonEmptyErrCLI(errOut, mErr)))
	}
	res.Merged = true

	var unblockOut bytes.Buffer
	unblockDeps := deps
	unblockDeps.Stdout = &unblockOut
	unblocked, uErr := board.ExecUnblock(unblockDeps, repo, false)
	if opts.format != "json" && unblockOut.Len() > 0 {
		fmt.Fprint(a.Stdout, unblockOut.String())
	}
	if uErr != nil {
		return failMerge(1, fmt.Sprintf("plan unblock failed after merge: %v", uErr))
	}
	res.UnblockedIssues = unblocked
	if opts.deleteBranch {
		res.LocalBranchDeleted, res.LocalBranchNote = cleanupLocalBranch(repoDir, deps.Runner, pr.HeadRefName)
	}
	res.OK = true
	return a.emitPRResult(opts.format, res, func() { renderPRMergeText(a.Stdout, res) })
}

func (a *App) runPRPrePRGate(repoDir, title, branch, baseRef, headRef, body, proofPath string, skipPaths bool) ([]string, int) {
	preArgs := []string{"--repo-dir", repoDir, "--title", title, "--branch", branch, "--body", body, "--format", "json"}
	for _, pair := range [][2]string{{"--base", baseRef}, {"--head", headRef}, {"--proof", proofPath}} {
		if pair[1] != "" {
			preArgs = append(preArgs, pair[0], pair[1])
		}
	}
	if skipPaths {
		preArgs = append(preArgs, "--skip-paths")
	}
	var out, errBuf bytes.Buffer
	sub := *a
	sub.Stdout, sub.Stderr, sub.ColorEnabled = &out, &errBuf, false
	rc := sub.runPrePR(preArgs)
	if rc == 2 {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			fmt.Fprintln(a.Stderr, msg)
		}
		return nil, 2
	}
	var rep PrePRReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		return nil, a.failPR("pre-pr", 2, "parse pre-pr output: %v", err)
	}
	if rc != 0 || !rep.OK {
		if rep.Check != nil {
			for _, f := range rep.Check.Findings {
				fmt.Fprintf(a.Stderr, "[%s] %s%s\n", f.RuleID, strings.TrimSpace(formatLocation(f.Path, f.Line)+" — "), f.Message)
			}
		}
		for _, e := range rep.Errors {
			fmt.Fprintln(a.Stderr, e)
		}
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			fmt.Fprintln(a.Stderr, msg)
		}
		return rep.MetaNotices, 1
	}
	return rep.MetaNotices, 0
}

func runPRReviewGate(deps board.Deps, repoDir, repo string, prNum int) (prmeta.GateReport, int, error) {
	var out, errBuf bytes.Buffer
	gDeps := deps
	gDeps.Stdout, gDeps.Stderr = &out, &errBuf
	rc := prmeta.RunReviewGate([]string{strconv.Itoa(prNum), "--repo", repo, "--repo-dir", repoDir, "--format", "json"}, gDeps)
	if rc == 2 {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			return prmeta.GateReport{}, 2, fmt.Errorf("%s", msg)
		}
		return prmeta.GateReport{}, 2, fmt.Errorf("review-gate usage/runtime error")
	}
	var rep prmeta.GateReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		return prmeta.GateReport{}, 2, fmt.Errorf("parse review-gate JSON: %w", err)
	}
	return rep, rc, nil
}

func applyVerificationUpdate(body string, proof *cmdrun.ProofOfExecution, opts prCLIOpts) (string, string) {
	ex := parseExistingVerification(body)
	ran, res, tests, seeds, notRun := ex["RAN"], ex["RESULT"], ex["TESTS"], ex["SEEDS"], ex["NOT RUN"]
	if proof != nil {
		ran = sanitizeOneLine(proof.Command)
		res = fmt.Sprintf("exit 0 (%dms, sha256:%s)", proof.DurationMS, sanitizeOneLine(proof.StdoutSHA256))
		tests = sanitizeOneLine(proof.Summary)
		seeds, notRun = "none", "none"
	}
	if opts.hasRan {
		ran = sanitizeOneLine(opts.ran)
	}
	if opts.hasResult {
		res = sanitizeOneLine(opts.result)
	}
	if opts.hasTests {
		tests = sanitizeOneLine(opts.tests)
	}
	if opts.hasSeeds {
		seeds = sanitizeOneLine(opts.seeds)
	} else if seeds == "" || strings.HasPrefix(seeds, "<") {
		seeds = "none"
	}
	if opts.hasNotRun {
		notRun = sanitizeOneLine(opts.notRun)
	} else if notRun == "" || strings.HasPrefix(notRun, "<") {
		notRun = "none"
	}
	sec := fmt.Sprintf("## Verification\nRAN: %s\nRESULT: %s\nTESTS: %s\nSEEDS: %s\nNOT RUN: %s\n", ran, res, tests, seeds, notRun)
	return sec, upsertVerificationSection(body, sec)
}
