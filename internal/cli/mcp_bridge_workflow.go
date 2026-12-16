package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LendYourAI/slophound/internal/mcp"
)

func (a *App) mcpCallPrePR(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Base         string `json:"base"`
		Head         string `json:"head"`
		Title        string `json:"title"`
		Branch       string `json:"branch"`
		BodyFile     string `json:"body_file"`
		Proof        string `json:"proof"`
		CoverProfile string `json:"coverprofile"`
		LCOV         string `json:"lcov"`
		SkipPaths    bool   `json:"skip_paths"`
		Format       string `json:"format"`
		RepoDir      string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid pre_pr arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	bodyFile, err := confineOptionalMCPFile(targetDir, p.BodyFile, "body_file", false)
	if err != nil {
		return "", false, err
	}
	proofFile, err := confineOptionalMCPFile(targetDir, p.Proof, "proof", false)
	if err != nil {
		return "", false, err
	}
	coverFile, err := confineOptionalMCPFile(targetDir, p.CoverProfile, "coverprofile", false)
	if err != nil {
		return "", false, err
	}
	lcovFile, err := confineOptionalMCPFile(targetDir, p.LCOV, "lcov", false)
	if err != nil {
		return "", false, err
	}

	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "text"
	}
	cliArgs := []string{"pre-pr", "--repo-dir", targetDir, "--format", format}
	cliArgs = appendFlagIfSet(cliArgs, "--base", p.Base)
	cliArgs = appendFlagIfSet(cliArgs, "--head", p.Head)
	cliArgs = appendFlagIfSet(cliArgs, "--title", p.Title)
	cliArgs = appendFlagIfSet(cliArgs, "--branch", p.Branch)
	cliArgs = appendFlagIfSet(cliArgs, "--body-file", bodyFile)
	cliArgs = appendFlagIfSet(cliArgs, "--proof", proofFile)
	cliArgs = appendFlagIfSet(cliArgs, "--coverprofile", coverFile)
	cliArgs = appendFlagIfSet(cliArgs, "--lcov", lcovFile)
	if p.SkipPaths {
		cliArgs = append(cliArgs, "--skip-paths")
	}
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallPRMeta(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Title    string `json:"title"`
		Branch   string `json:"branch"`
		Body     string `json:"body"`
		BodyFile string `json:"body_file"`
		Proof    string `json:"proof"`
		Base     string `json:"base"`
		Head     string `json:"head"`
		Range    string `json:"range"`
		RepoDir  string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid pr_meta arguments: %w", err)
	}
	if strings.TrimSpace(p.Title) == "" {
		return "", false, fmt.Errorf("title is required")
	}
	hasBody := strings.TrimSpace(p.Body) != ""
	hasBodyFile := strings.TrimSpace(p.BodyFile) != ""
	hasProof := strings.TrimSpace(p.Proof) != ""
	if hasBody && hasBodyFile {
		return "", false, fmt.Errorf("cannot specify both body and body_file")
	}
	if !hasBody && !hasBodyFile && !hasProof {
		return "", false, fmt.Errorf("body or body_file is required (unless proof is provided)")
	}

	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	bodyFile, err := confineOptionalMCPFile(targetDir, p.BodyFile, "body_file", true)
	if err != nil {
		return "", false, err
	}
	proofFile, err := confineOptionalMCPFile(targetDir, p.Proof, "proof", false)
	if err != nil {
		return "", false, err
	}

	cliArgs := []string{"pr-meta", "--repo-dir", targetDir, "--title", strings.TrimSpace(p.Title)}
	cliArgs = appendFlagIfSet(cliArgs, "--branch", p.Branch)
	cliArgs = appendFlagIfSet(cliArgs, "--base", p.Base)
	cliArgs = appendFlagIfSet(cliArgs, "--head", p.Head)
	cliArgs = appendFlagIfSet(cliArgs, "--range", p.Range)
	cliArgs = appendFlagIfSet(cliArgs, "--proof", proofFile)

	if hasBodyFile {
		cliArgs = append(cliArgs, "--body-file", bodyFile)
		out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
		return out, isErr, nil
	}
	if hasBody {
		cliArgs = append(cliArgs, "--body-file", "-")
		out, isErr := a.runSubCommandWithStdinForMCP(targetDir, strings.NewReader(p.Body), cliArgs)
		return out, isErr, nil
	}
	out, isErr := a.runSubCommandWithStdinForMCP(targetDir, strings.NewReader(""), cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallReviewSubmit(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		PR            int    `json:"pr"`
		Repo          string `json:"repo"`
		Body          string `json:"body"`
		BodyFile      string `json:"body_file"`
		AllowSameUser bool   `json:"allow_same_user"`
		AutoTrackNITs bool   `json:"auto_track_nits"`
		MaxRounds     *int   `json:"max_rounds"`
		DryRun        bool   `json:"dry_run"`
		RepoDir       string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid review_submit arguments: %w", err)
	}
	if p.PR <= 0 {
		return "", false, fmt.Errorf("pr must be a positive integer")
	}
	if p.MaxRounds != nil && *p.MaxRounds <= 0 {
		return "", false, fmt.Errorf("max_rounds must be a positive integer")
	}
	hasBody := strings.TrimSpace(p.Body) != ""
	hasBodyFile := strings.TrimSpace(p.BodyFile) != ""
	if hasBody && hasBodyFile {
		return "", false, fmt.Errorf("cannot specify both body and body_file")
	}
	if !hasBody && !hasBodyFile {
		return "", false, fmt.Errorf("body or body_file is required")
	}

	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	bodyFile, err := confineOptionalMCPFile(targetDir, p.BodyFile, "body_file", true)
	if err != nil {
		return "", false, err
	}

	cliArgs := []string{"review", "submit", fmt.Sprintf("%d", p.PR), "--repo-dir", targetDir}
	cliArgs = appendFlagIfSet(cliArgs, "--repo", p.Repo)
	if p.AllowSameUser {
		cliArgs = append(cliArgs, "--allow-same-user")
	}
	if p.AutoTrackNITs {
		cliArgs = append(cliArgs, "--auto-track-nits")
	}
	if p.MaxRounds != nil {
		cliArgs = append(cliArgs, "--max-rounds", fmt.Sprintf("%d", *p.MaxRounds))
	}
	if p.DryRun {
		cliArgs = append(cliArgs, "--dry-run")
	}

	if hasBodyFile {
		cliArgs = append(cliArgs, "--body-file", bodyFile)
		out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
		return out, isErr, nil
	}
	cliArgs = append(cliArgs, "--body-file", "-")
	out, isErr := a.runSubCommandWithStdinForMCP(targetDir, strings.NewReader(p.Body), cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallClaim(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Issue   int    `json:"issue"`
		Type    string `json:"type"`
		Slug    string `json:"slug"`
		Resume  bool   `json:"resume"`
		Local   bool   `json:"local"`
		Repo    string `json:"repo"`
		RepoDir string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid claim arguments: %w", err)
	}
	if p.Issue <= 0 {
		return "", false, fmt.Errorf("issue must be a positive integer")
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}

	cliArgs := []string{"claim", fmt.Sprintf("%d", p.Issue)}
	cliArgs = appendFlagIfSet(cliArgs, "--type", p.Type)
	cliArgs = appendFlagIfSet(cliArgs, "--slug", p.Slug)
	if p.Resume {
		cliArgs = append(cliArgs, "--resume")
	}
	if p.Local {
		cliArgs = append(cliArgs, "--local")
	}
	cliArgs = appendFlagIfSet(cliArgs, "--repo", p.Repo)

	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallPlanUnblock(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		DryRun  bool   `json:"dry_run"`
		Local   bool   `json:"local"`
		Repo    string `json:"repo"`
		RepoDir string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid plan_unblock arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}

	cliArgs := []string{"plan", "unblock"}
	if p.DryRun {
		cliArgs = append(cliArgs, "--dry-run")
	}
	if p.Local {
		cliArgs = append(cliArgs, "--local")
	}
	cliArgs = appendFlagIfSet(cliArgs, "--repo", p.Repo)

	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func confineOptionalMCPFile(dir, raw, field string, allowInlineBody bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if trimmed == "-" {
		if allowInlineBody {
			return "", fmt.Errorf("%s cannot be '-': pass inline body instead", field)
		}
		return "", fmt.Errorf("%s cannot be '-': stdin path is not allowed", field)
	}
	confined, err := mcp.ConfineFile(dir, trimmed)
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	return confined, nil
}

func appendFlagIfSet(args []string, flag, val string) []string {
	if trimmed := strings.TrimSpace(val); trimmed != "" {
		return append(args, flag, trimmed)
	}
	return args
}
