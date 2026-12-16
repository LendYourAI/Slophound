package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/LendYourAI/slophound/internal/fspath"
	"github.com/LendYourAI/slophound/internal/prmeta"
)

// PrePRStageResult captures the outcome of a single stage in `slophound pre-pr`.
type PrePRStageResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
}

// PrePRReport is the structured output emitted by `slophound pre-pr --format json`.
type PrePRReport struct {
	OK          bool               `json:"ok"`
	Stages      []PrePRStageResult `json:"stages"`
	Check       *Report            `json:"check,omitempty"`
	DiffCov     *DiffCovReport     `json:"diff_coverage,omitempty"`
	MetaNotices []string           `json:"meta_notices,omitempty"`
	Errors      []string           `json:"errors,omitempty"`
}

type prePROptions struct {
	repoDir      string
	baseRef      string
	headRef      string
	title        string
	branch       string
	bodyFile     string
	bodyText     string
	hasBodyText  bool
	proofPath    string
	coverProfile string
	lcovPath     string
	skipPaths    bool
	format       string
}

func (a *App) runPrePR(args []string) int {
	opts, code := a.parsePrePROptions(args)
	if code >= 0 {
		return code
	}

	repoDir := resolveCLIRepoDir(a.WorkDir, opts.repoDir)
	if err := confinePrePRInputs(repoDir, opts); err != nil {
		fmt.Fprintf(a.Stderr, "slophound pre-pr: %v\n", err)
		return 2
	}

	if opts.baseRef == "" && opts.headRef == "" && prmeta.IsGitRepo(repoDir) && hasHeadCommit(repoDir) {
		if det := prmeta.DetectDefaultBaseRef(repoDir); det != "" {
			opts.baseRef = det
			opts.headRef = "HEAD"
		}
	}

	report := PrePRReport{OK: true}

	checkStage, checkRep, checkErrMsg, checkCode := a.runPrePRCheckStage(repoDir, opts)
	if checkCode == 2 {
		fmt.Fprintf(a.Stderr, "slophound pre-pr: %s\n", checkErrMsg)
		return 2
	}
	report.Stages = append(report.Stages, checkStage)
	report.Check = checkRep
	if checkCode != 0 {
		report.OK = false
	}

	metaStage, metaNotices, metaErrs, metaCode := a.runPrePRMetaStage(repoDir, opts)
	if metaCode == 2 {
		for _, e := range metaErrs {
			fmt.Fprintln(a.Stderr, e)
		}
		return 2
	}
	report.Stages = append(report.Stages, metaStage)
	report.MetaNotices = metaNotices
	if metaCode != 0 {
		report.OK = false
		report.Errors = append(report.Errors, metaErrs...)
	}

	covStage, covRep, covErrMsg, covCode := runPrePRDiffCovStage(repoDir, opts)
	if covCode == 2 {
		fmt.Fprintf(a.Stderr, "slophound pre-pr: %s\n", covErrMsg)
		return 2
	}
	report.Stages = append(report.Stages, covStage)
	report.DiffCov = covRep
	if covCode != 0 {
		report.OK = false
		report.Errors = append(report.Errors, fmt.Sprintf("diff coverage failed: 0%% coverage on added executable lines in %s", strings.Join(covRep.FlaggedFiles, ", ")))
	}

	if err := a.renderPrePRReport(report, opts.format); err != nil {
		fmt.Fprintf(a.Stderr, "slophound pre-pr: %v\n", err)
		return 2
	}
	if !report.OK {
		return 1
	}
	return 0
}

func (a *App) parsePrePROptions(args []string) (prePROptions, int) {
	opts := prePROptions{repoDir: ".", format: "text"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		val, next, hasEq, ok := parseFlagArg(args, i)
		switch {
		case arg == "-h" || arg == "--help":
			printPrePRUsage(a.Stdout)
			return opts, 0
		case arg == "--skip-paths":
			opts.skipPaths = true
		case matchValueFlag(arg, "--repo-dir"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--repo-dir requires a value")
			}
			opts.repoDir = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--base"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--base requires a value")
			}
			opts.baseRef = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--head"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--head requires a value")
			}
			opts.headRef = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--title"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--title requires a value")
			}
			opts.title = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--branch"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--branch requires a value")
			}
			opts.branch = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--body-file"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--body-file requires a value")
			}
			opts.bodyFile = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--body"):
			if !ok {
				return opts, a.failPrePRUsage("--body requires a value")
			}
			opts.bodyText = val
			opts.hasBodyText = true
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--proof"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--proof requires a value")
			}
			opts.proofPath = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--coverprofile"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--coverprofile requires a value")
			}
			opts.coverProfile = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--lcov"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--lcov requires a value")
			}
			opts.lcovPath = val
			if !hasEq {
				i = next
			}
		case matchValueFlag(arg, "--format"):
			if !ok || strings.TrimSpace(val) == "" {
				return opts, a.failPrePRUsage("--format requires a value")
			}
			opts.format = val
			if !hasEq {
				i = next
			}
		default:
			return opts, a.failPrePRUsage(fmt.Sprintf("unknown option: %s", arg))
		}
	}
	if opts.format != "text" && opts.format != "json" {
		return opts, a.failPrePRUsage(fmt.Sprintf("invalid --format %q (expected text or json)", opts.format))
	}
	return opts, -1
}

func (a *App) failPrePRUsage(msg string) int {
	fmt.Fprintf(a.Stderr, "slophound pre-pr: %s\n", msg)
	return 2
}

func matchValueFlag(arg, flag string) bool {
	return arg == flag || strings.HasPrefix(arg, flag+"=")
}

func parseFlagArg(args []string, i int) (val string, next int, hasEq bool, ok bool) {
	arg := args[i]
	if eq := strings.IndexByte(arg, '='); eq >= 0 {
		return arg[eq+1:], i, true, true
	}
	if i+1 >= len(args) {
		return "", i, false, false
	}
	return args[i+1], i + 1, false, true
}

func confinePrePRInputs(repoDir string, opts prePROptions) error {
	if opts.proofPath != "" {
		if _, err := fspath.ConfineExistingFile(repoDir, opts.proofPath); err != nil {
			return fmt.Errorf("--proof: %w", err)
		}
	}
	if opts.coverProfile != "" {
		if _, err := fspath.ConfineExistingFile(repoDir, opts.coverProfile); err != nil {
			return fmt.Errorf("--coverprofile: %w", err)
		}
	}
	if opts.lcovPath != "" {
		if _, err := fspath.ConfineExistingFile(repoDir, opts.lcovPath); err != nil {
			return fmt.Errorf("--lcov: %w", err)
		}
	}
	return nil
}

func hasHeadCommit(repoDir string) bool {
	cmd := exec.Command("git", "-C", repoDir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	return cmd.Run() == nil
}

func (a *App) runPrePRCheckStage(repoDir string, opts prePROptions) (PrePRStageResult, *Report, string, int) {
	checkArgs := []string{"--repo-dir", repoDir, "--format", "json"}
	if opts.baseRef != "" {
		checkArgs = append(checkArgs, "--base", opts.baseRef)
	}
	if opts.headRef != "" {
		checkArgs = append(checkArgs, "--head", opts.headRef)
	}
	if opts.skipPaths {
		checkArgs = append(checkArgs, "--skip-paths")
	}

	var out, errBuf bytes.Buffer
	sub := *a
	sub.Stdout = &out
	sub.Stderr = &errBuf
	sub.ColorEnabled = false

	rc := sub.runCheck(checkArgs)
	if rc == 2 {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = "check stage failed"
		}
		return PrePRStageResult{Name: "check", Status: "error", Summary: msg}, nil, msg, 2
	}

	var rep Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		msg := fmt.Sprintf("parse check output: %v", err)
		return PrePRStageResult{Name: "check", Status: "error", Summary: msg}, nil, msg, 2
	}

	status := "pass"
	if rc != 0 {
		status = "fail"
	}
	summary := fmt.Sprintf("%d findings, %d files", rep.Summary.FindingCount, rep.Summary.FilesChanged)
	return PrePRStageResult{Name: "check", Status: status, Summary: summary}, &rep, "", rc
}

func (a *App) runPrePRMetaStage(repoDir string, opts prePROptions) (PrePRStageResult, []string, []string, int) {
	if opts.title == "" && opts.bodyFile == "" && !opts.hasBodyText && opts.proofPath == "" {
		return PrePRStageResult{Name: "pr-meta", Status: "skipped", Summary: "no --title/--body-file/--proof provided"}, nil, nil, 0
	}
	if opts.title == "" && opts.bodyFile == "" && !opts.hasBodyText && opts.proofPath != "" {
		proof, code, err := prmeta.ValidateProofFile(repoDir, opts.proofPath)
		if err != nil {
			status := "fail"
			if code == 2 {
				status = "error"
			}
			return PrePRStageResult{Name: "pr-meta", Status: status, Summary: err.Error()}, nil, []string{"slophound pr-meta: " + err.Error()}, code
		}
		return PrePRStageResult{Name: "pr-meta", Status: "pass", Summary: fmt.Sprintf("proof exit 0 (%s)", proof.Command)}, nil, nil, 0
	}

	metaArgs := []string{"--repo-dir", repoDir}
	if opts.title != "" {
		metaArgs = append(metaArgs, "--title", opts.title)
	}
	if opts.branch != "" {
		metaArgs = append(metaArgs, "--branch", opts.branch)
	}
	if opts.baseRef != "" {
		metaArgs = append(metaArgs, "--base", opts.baseRef)
	}
	if opts.headRef != "" {
		metaArgs = append(metaArgs, "--head", opts.headRef)
	}
	if opts.bodyFile != "" {
		metaArgs = append(metaArgs, "--body-file", opts.bodyFile)
	}
	if opts.hasBodyText {
		metaArgs = append(metaArgs, "--body", opts.bodyText)
	}
	if opts.proofPath != "" {
		metaArgs = append(metaArgs, "--proof", opts.proofPath)
	}

	var out, errBuf bytes.Buffer
	rc := prmeta.RunPRMeta(metaArgs, a.Stdin, &out, &errBuf)
	notices := splitNonEmptyLines(out.String(), "slophound pr-meta: validation passed")
	errLines := splitNonEmptyLines(errBuf.String(), "")

	status := "pass"
	summary := "validation passed"
	if rc == 1 {
		status = "fail"
		summary = strings.Join(errLines, "; ")
	} else if rc == 2 {
		status = "error"
		summary = strings.Join(errLines, "; ")
	}
	return PrePRStageResult{Name: "pr-meta", Status: status, Summary: summary}, notices, errLines, rc
}

func runPrePRDiffCovStage(repoDir string, opts prePROptions) (PrePRStageResult, *DiffCovReport, string, int) {
	if opts.coverProfile == "" && opts.lcovPath == "" {
		return PrePRStageResult{Name: "diff-cov", Status: "skipped", Summary: "no --coverprofile/--lcov provided"}, nil, "", 0
	}
	rep, rc, err := analyzeDiffCoverage(repoDir, opts.baseRef, opts.headRef, opts.coverProfile, opts.lcovPath)
	if err != nil {
		return PrePRStageResult{Name: "diff-cov", Status: "error", Summary: err.Error()}, nil, err.Error(), rc
	}
	status := "pass"
	if rc != 0 {
		status = "fail"
	}
	summary := fmt.Sprintf("%d/%d executable diff lines covered across %d file(s)",
		rep.CoveredLines, rep.CoveredLines+rep.UncoveredLines, len(rep.Files))
	return PrePRStageResult{Name: "diff-cov", Status: status, Summary: summary}, &rep, "", rc
}

func (a *App) renderPrePRReport(report PrePRReport, format string) error {
	if format == "json" {
		enc := json.NewEncoder(a.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}

	if report.Check != nil {
		for _, f := range report.Check.Findings {
			loc := formatLocation(f.Path, f.Line)
			if loc != "" {
				fmt.Fprintf(a.Stdout, "[%s] %s — %s\n", f.RuleID, loc, f.Message)
			} else {
				fmt.Fprintf(a.Stdout, "[%s] %s\n", f.RuleID, f.Message)
			}
		}
	}
	for _, n := range report.MetaNotices {
		fmt.Fprintln(a.Stdout, n)
	}
	if report.DiffCov != nil {
		for _, f := range report.DiffCov.Files {
			if f.Flagged {
				fmt.Fprintf(a.Stdout, "[DIFF-COV] %s — 0/%d added executable lines covered (0%%)\n", f.Path, f.UncoveredLines)
			}
		}
	}
	for _, e := range report.Errors {
		fmt.Fprintln(a.Stderr, e)
	}

	label := "PASS"
	if !report.OK {
		label = "FAIL"
	}
	parts := []string{fmt.Sprintf("pre-pr: %s", label)}
	for _, st := range report.Stages {
		if st.Summary != "" && st.Status != "skipped" {
			parts = append(parts, fmt.Sprintf("%s=%s (%s)", st.Name, st.Status, st.Summary))
		} else {
			parts = append(parts, fmt.Sprintf("%s=%s", st.Name, st.Status))
		}
	}
	fmt.Fprintln(a.Stdout, strings.Join(parts, " | "))
	return nil
}

func splitNonEmptyLines(raw, ignoreExact string) []string {
	var out []string
	for _, ln := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(strings.TrimRight(ln, "\r"))
		if t == "" || (ignoreExact != "" && t == ignoreExact) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func printPrePRUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound pre-pr [options]

Run shift-left pre-PR verification: check guardrails, pr-meta, and diff-line coverage.

Options:
  --repo-dir <dir>        Repository directory (default '.')
  --base <ref>            Base git ref (auto-detected when omitted)
  --head <ref>            Head git ref (default HEAD when base detected)
  --title <title>         Pull request title for pr-meta
  --branch <branch>       Source branch name (auto-detected from git when omitted)
  --body-file <file>      PR body markdown file, or '-' for stdin
  --body <text>           Inline PR body markdown text
  --proof <proof.json>    ProofOfExecution JSON file (confined inside repo)
  --coverprofile <file>   Go coverprofile file for diff coverage check
  --lcov <file>           LCOV coverage file for diff coverage check
  --skip-paths            Forward --skip-paths to slophound check
  --format <text|json>    Output format (default 'text')
  -h, --help              Show pre-pr usage
`)
}
