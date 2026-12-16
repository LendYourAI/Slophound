package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/LendYourAI/slophound/internal/mcp"
)

func (a *App) runMCP(args []string) int {
	repoDir := strings.TrimSpace(a.WorkDir)
	if repoDir == "" {
		repoDir = "."
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMCPUsage(a.Stdout)
			return 0
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound mcp: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		default:
			fmt.Fprintf(a.Stderr, "slophound mcp: unknown option: %s\n", arg)
			return 2
		}
	}

	if err := mcp.ServeStdio(a.Stdin, a.Stdout, a.Stderr, mcp.Config{
		Version:  Version,
		WorkDir:  repoDir,
		Handlers: a.mcpHandlers(),
	}); err != nil {
		return 2
	}
	return 0
}

func (a *App) mcpHandlers() mcp.ToolHandlers {
	return mcp.ToolHandlers{
		Check:       a.mcpCallCheck,
		Context:     a.mcpCallContext,
		Status:      a.mcpCallStatus,
		Doctor:      a.mcpCallDoctor,
		ReviewPack:     a.mcpCallReviewPack,
		ReviewGate:     a.mcpCallReviewGate,
		ReviewSubmit:   a.mcpCallReviewSubmit,
		PrePR:          a.mcpCallPrePR,
		PRMeta:         a.mcpCallPRMeta,
		Claim:          a.mcpCallClaim,
		PlanCheck:      a.mcpCallPlanCheck,
		PlanPreview:    a.mcpCallPlanPreview,
		PlanUnblock:    a.mcpCallPlanUnblock,
		Explain:        a.mcpCallExplain,
		Audit:          a.mcpCallAudit,
		MemoryForPaths: a.mcpCallMemoryForPaths,
		MemoryPropose:  a.mcpCallMemoryPropose,
		MemoryStale:    a.mcpCallMemoryStale,
		ContextCompile: a.mcpCallContextCompile,
		RunCompressed:  a.mcpCallRunCompressed,
	}
}

func (a *App) runSubCommandForMCP(workDir string, args []string) (string, bool) {
	return a.runSubCommandWithStdinForMCP(workDir, strings.NewReader(""), args)
}

func (a *App) runSubCommandWithStdinForMCP(workDir string, stdin io.Reader, args []string) (string, bool) {
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	var outBuf, errBuf bytes.Buffer
	sub := &App{
		Stdin:        stdin,
		Stdout:       &outBuf,
		Stderr:       &errBuf,
		Runner:       a.Runner,
		Now:          a.Now,
		SelfRoot:     a.SelfRoot,
		WorkDir:      workDir,
		ColorEnabled: false,
	}
	code := sub.Run(args)
	var b strings.Builder
	if outBuf.Len() > 0 {
		b.WriteString(strings.TrimSpace(outBuf.String()))
	}
	if errBuf.Len() > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimSpace(errBuf.String()))
	}
	return b.String(), code != 0
}

func (a *App) mcpCallCheck(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Base      string   `json:"base"`
		Head      string   `json:"head"`
		Staged    bool     `json:"staged"`
		Dirty     bool     `json:"dirty"`
		Fast      bool     `json:"fast"`
		SkipPaths bool     `json:"skip_paths"`
		Packs     []string `json:"packs"`
		Format    string   `json:"format"`
		RepoDir   string   `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid check arguments: %w", err)
	}
	if p.Staged && p.Dirty {
		return "", false, fmt.Errorf("staged and dirty cannot be combined")
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	cliArgs := []string{"check", "--repo-dir", targetDir}
	if p.Staged {
		cliArgs = append(cliArgs, "--staged")
	}
	if p.Dirty {
		cliArgs = append(cliArgs, "--dirty")
	}
	if p.Fast {
		cliArgs = append(cliArgs, "--fast")
	}
	if strings.TrimSpace(p.Base) != "" {
		cliArgs = append(cliArgs, "--base", strings.TrimSpace(p.Base))
	}
	if strings.TrimSpace(p.Head) != "" {
		cliArgs = append(cliArgs, "--head", strings.TrimSpace(p.Head))
	}
	if p.SkipPaths {
		cliArgs = append(cliArgs, "--skip-paths")
	}
	for _, pk := range p.Packs {
		if trimmed := strings.TrimSpace(pk); trimmed != "" {
			cliArgs = append(cliArgs, "--pack", trimmed)
		}
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "text"
	}
	cliArgs = append(cliArgs, "--format", format)
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallContext(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		RepoDir string `json:"repo_dir"`
		Format  string `json:"format"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid context arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "text"
	}
	out, isErr := a.runSubCommandForMCP(targetDir, []string{"context", "--repo-dir", targetDir, "--format", format})
	return out, isErr, nil
}

func (a *App) mcpCallStatus(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Repo    string `json:"repo"`
		Format  string `json:"format"`
		RepoDir string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid status arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "json"
	}
	cliArgs := []string{"status", "--format", format}
	if strings.TrimSpace(p.Repo) != "" {
		cliArgs = append(cliArgs, "--repo", strings.TrimSpace(p.Repo))
	}
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallDoctor(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		RepoDir string `json:"repo_dir"`
		Format  string `json:"format"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid doctor arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "json"
	}
	out, isErr := a.runSubCommandForMCP(targetDir, []string{"doctor", "--repo-dir", targetDir, "--format", format})
	return out, isErr, nil
}

func (a *App) mcpCallReviewPack(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		PR            int    `json:"pr"`
		Repo          string `json:"repo"`
		AllowSameUser bool   `json:"allow_same_user"`
		Force         bool   `json:"force"`
		MaxDiffChars  *int   `json:"max_diff_chars"`
		MaxRounds     *int   `json:"max_rounds"`
		RepoDir       string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid review_pack arguments: %w", err)
	}
	if p.PR <= 0 {
		return "", false, fmt.Errorf("pr must be a positive integer")
	}
	if p.MaxDiffChars != nil && *p.MaxDiffChars <= 0 {
		return "", false, fmt.Errorf("max_diff_chars must be a positive integer")
	}
	if p.MaxRounds != nil && *p.MaxRounds <= 0 {
		return "", false, fmt.Errorf("max_rounds must be a positive integer")
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	cliArgs := []string{"review-pack", fmt.Sprintf("%d", p.PR), "--repo-dir", targetDir}
	if strings.TrimSpace(p.Repo) != "" {
		cliArgs = append(cliArgs, "--repo", strings.TrimSpace(p.Repo))
	}
	if p.AllowSameUser {
		cliArgs = append(cliArgs, "--allow-same-user")
	}
	if p.Force {
		cliArgs = append(cliArgs, "--force")
	}
	if p.MaxDiffChars != nil {
		cliArgs = append(cliArgs, "--max-diff-chars", fmt.Sprintf("%d", *p.MaxDiffChars))
	}
	if p.MaxRounds != nil {
		cliArgs = append(cliArgs, "--max-rounds", fmt.Sprintf("%d", *p.MaxRounds))
	}
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallReviewGate(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		PR        int    `json:"pr"`
		Repo      string `json:"repo"`
		MaxRounds *int   `json:"max_rounds"`
		Format    string `json:"format"`
		RepoDir   string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid review_gate arguments: %w", err)
	}
	if p.PR <= 0 {
		return "", false, fmt.Errorf("pr must be a positive integer")
	}
	if p.MaxRounds != nil && *p.MaxRounds <= 0 {
		return "", false, fmt.Errorf("max_rounds must be a positive integer")
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "json"
	}
	cliArgs := []string{"review-gate", fmt.Sprintf("%d", p.PR), "--repo-dir", targetDir, "--format", format}
	if strings.TrimSpace(p.Repo) != "" {
		cliArgs = append(cliArgs, "--repo", strings.TrimSpace(p.Repo))
	}
	if p.MaxRounds != nil {
		cliArgs = append(cliArgs, "--max-rounds", fmt.Sprintf("%d", *p.MaxRounds))
	}
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallPlanCheck(raw json.RawMessage, workDir string) (string, bool, error) {
	return a.mcpCallPlanSubcommand("check", "json", raw, workDir)
}

func (a *App) mcpCallPlanPreview(raw json.RawMessage, workDir string) (string, bool, error) {
	return a.mcpCallPlanSubcommand("preview", "markdown", raw, workDir)
}

func (a *App) mcpCallExplain(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		RuleID string `json:"rule_id"`
		Format string `json:"format"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid explain arguments: %w", err)
	}
	ruleID := strings.TrimSpace(p.RuleID)
	if ruleID == "" {
		return "", false, fmt.Errorf("rule_id is required")
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "text"
	}
	out, isErr := a.runSubCommandForMCP(workDir, []string{"explain", "--format", format, "--", ruleID})
	return out, isErr, nil
}

func (a *App) mcpCallAudit(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Packs      []string `json:"packs"`
		Baseline   string   `json:"baseline"`
		NoBaseline bool     `json:"no_baseline"`
		Format     string   `json:"format"`
		RepoDir    string   `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid audit arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	cliArgs := []string{"audit", "--repo-dir", targetDir}
	for _, pk := range p.Packs {
		if trimmed := strings.TrimSpace(pk); trimmed != "" {
			cliArgs = append(cliArgs, "--pack", trimmed)
		}
	}
	if strings.TrimSpace(p.Baseline) != "" {
		cliArgs = append(cliArgs, "--baseline", strings.TrimSpace(p.Baseline))
	}
	if p.NoBaseline {
		cliArgs = append(cliArgs, "--no-baseline")
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "json"
	}
	cliArgs = append(cliArgs, "--format", format)
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallPlanSubcommand(sub, defaultFormat string, raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		File            string `json:"file"`
		RepoDir         string `json:"repo_dir"`
		AllowCollisions bool   `json:"allow_collisions"`
		Format          string `json:"format"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid plan %s arguments: %w", sub, err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	manifestFile, err := mcp.ConfineFile(workDir, p.File)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = defaultFormat
	}
	cliArgs := []string{"plan", sub, manifestFile, "--repo-dir", targetDir, "--format", format}
	if p.AllowCollisions {
		cliArgs = append(cliArgs, "--allow-collisions")
	}
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func printMCPUsage(w interface{ Write([]byte) (int, error) }) {
	fmt.Fprint(w, `Usage: slophound mcp [options]

Starts the zero-dependency JSON-RPC 2.0 MCP server over stdin/stdout.

Tools exposed:
  slophound_check         Run guardrail check on staged/dirty/diff changes
  slophound_context       Return concise (<350-token) session-resume briefing
  slophound_status        Report active issue leases and PR review queue
  slophound_doctor        Audit local Slophound configuration and hooks
  slophound_pre_pr        Run shift-left pre-PR check, pr-meta, and diff coverage
  slophound_pr_meta       Validate PR title, branch, links, summary, and verification
  slophound_review_pack   Generate fenced PR review dossier
  slophound_review_gate   Evaluate bounded 3-round PR approval gate
  slophound_review_submit Validate and submit structured PR review via gh
  slophound_claim         Claim an issue via CAS with branch and active-task setup
  slophound_plan_check    Validate a slices.json DAG, sizing, and parallel collisions
  slophound_plan_preview  Render wave schedule table and Mermaid DAG for slices.json
  slophound_plan_unblock  Promote eligible status:blocked issues to status:ready
  slophound_explain       Return rationale and Bad-vs-Good examples for a rule ID
  slophound_audit         Run full-repo audit and return 0-100 health score
  memory_for_paths        Return path-matched memory cards within token budget
  memory_propose          Create and validate a git-pinned shared memory card
  memory_stale            List stale memory cards whose paths changed since verified_commit
  context_compile         Compile canonical prompt-cache-ordered context and repo map
  run_compressed          Run build/test command with log storage and compressed digest

Options:
  --repo-dir <dir>   Workspace root directory (default '.')
  -h, --help         Show mcp usage
`)
}
