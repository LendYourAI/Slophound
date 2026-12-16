package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LendYourAI/slophound/internal/mcp"
)

func (a *App) mcpCallMemoryForPaths(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Paths     []string `json:"paths"`
		MaxTokens int      `json:"max_tokens"`
		Kind      string   `json:"kind"`
		Format    string   `json:"format"`
		RepoDir   string   `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid memory_for_paths arguments: %w", err)
	}
	if len(p.Paths) == 0 {
		return "", false, fmt.Errorf("paths is required")
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "markdown"
	}
	cliArgs := []string{"memory", "for-paths", "--repo-dir", targetDir, "--format", format}
	if p.MaxTokens > 0 {
		cliArgs = append(cliArgs, "--max-tokens", fmt.Sprintf("%d", p.MaxTokens))
	}
	if strings.TrimSpace(p.Kind) != "" {
		cliArgs = append(cliArgs, "--kind", strings.TrimSpace(p.Kind))
	}
	cliArgs = append(cliArgs, "--")
	cliArgs = append(cliArgs, p.Paths...)
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallMemoryPropose(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		ID       string   `json:"id"`
		Title    string   `json:"title"`
		Kind     string   `json:"kind"`
		Paths    []string `json:"paths"`
		Evidence string   `json:"evidence"`
		Body     string   `json:"body"`
		Force    bool     `json:"force"`
		RepoDir  string   `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid memory_propose arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	cliArgs := []string{
		"memory", "propose",
		"--repo-dir", targetDir,
		"--title", p.Title,
		"--kind", p.Kind,
		"--paths", strings.Join(p.Paths, ","),
		"--body-file", "-",
	}
	if strings.TrimSpace(p.ID) != "" {
		cliArgs = append(cliArgs, "--id", strings.TrimSpace(p.ID))
	}
	if strings.TrimSpace(p.Evidence) != "" {
		cliArgs = append(cliArgs, "--evidence", strings.TrimSpace(p.Evidence))
	}
	if p.Force {
		cliArgs = append(cliArgs, "--force")
	}

	var outBuf, errBuf bytes.Buffer
	sub := &App{
		Stdin:        strings.NewReader(p.Body),
		Stdout:       &outBuf,
		Stderr:       &errBuf,
		Runner:       a.Runner,
		Now:          a.Now,
		SelfRoot:     a.SelfRoot,
		WorkDir:      targetDir,
		ColorEnabled: false,
	}
	code := sub.Run(cliArgs)
	return joinMCPStreams(outBuf.String(), errBuf.String()), code != 0, nil
}

func (a *App) mcpCallMemoryStale(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Kind    string `json:"kind"`
		Format  string `json:"format"`
		RepoDir string `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid memory_stale arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "json"
	}
	cliArgs := []string{"memory", "list", "--stale", "--repo-dir", targetDir, "--format", format}
	if strings.TrimSpace(p.Kind) != "" {
		cliArgs = append(cliArgs, "--kind", strings.TrimSpace(p.Kind))
	}
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallContextCompile(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Paths     []string `json:"paths"`
		Task      string   `json:"task"`
		MaxTokens int      `json:"max_tokens"`
		Format    string   `json:"format"`
		RepoDir   string   `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid context_compile arguments: %w", err)
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	cliArgs := []string{"context", "--compile", "--repo-dir", targetDir}
	if len(p.Paths) > 0 {
		cliArgs = append(cliArgs, "--paths", strings.Join(p.Paths, ","))
	}
	if strings.TrimSpace(p.Task) != "" {
		taskFile, tErr := mcp.ConfineFile(targetDir, p.Task)
		if tErr != nil {
			return "", false, tErr
		}
		cliArgs = append(cliArgs, "--task", taskFile)
	}
	if p.MaxTokens > 0 {
		cliArgs = append(cliArgs, "--max-tokens", fmt.Sprintf("%d", p.MaxTokens))
	}
	format := strings.TrimSpace(p.Format)
	if format == "" {
		format = "markdown"
	}
	cliArgs = append(cliArgs, "--format", format)
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func (a *App) mcpCallRunCompressed(raw json.RawMessage, workDir string) (string, bool, error) {
	var p struct {
		Command   []string `json:"command"`
		MaxTokens int      `json:"max_tokens"`
		ProofOut  string   `json:"proof_out"`
		ScrubEnv  bool     `json:"scrub_env"`
		RepoDir   string   `json:"repo_dir"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, fmt.Errorf("invalid run_compressed arguments: %w", err)
	}
	if len(p.Command) == 0 || strings.TrimSpace(p.Command[0]) == "" {
		return "", false, fmt.Errorf("command must be a non-empty array")
	}
	targetDir, err := mcp.ConfineDir(workDir, p.RepoDir)
	if err != nil {
		return "", false, err
	}
	cliArgs := []string{"run", "--repo-dir", targetDir}
	if p.MaxTokens > 0 {
		cliArgs = append(cliArgs, "--max-tokens", fmt.Sprintf("%d", p.MaxTokens))
	}
	if strings.TrimSpace(p.ProofOut) != "" {
		proofPath, pErr := mcp.ConfineOutFile(targetDir, p.ProofOut)
		if pErr != nil {
			return "", false, pErr
		}
		cliArgs = append(cliArgs, "--proof-out", proofPath)
	}
	if p.ScrubEnv {
		cliArgs = append(cliArgs, "--scrub-env")
	}
	cliArgs = append(cliArgs, "--")
	cliArgs = append(cliArgs, p.Command...)
	out, isErr := a.runSubCommandForMCP(targetDir, cliArgs)
	return out, isErr, nil
}

func joinMCPStreams(outStr, errStr string) string {
	var b strings.Builder
	if strings.TrimSpace(outStr) != "" {
		b.WriteString(strings.TrimSpace(outStr))
	}
	if strings.TrimSpace(errStr) != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimSpace(errStr))
	}
	return b.String()
}
