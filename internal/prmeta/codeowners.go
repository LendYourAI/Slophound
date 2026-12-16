package prmeta

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/cmdrun"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/fspath"
	"github.com/LendYourAI/slophound/internal/gitdiff"
)

var (
	uiEvidenceLineRe   = regexp.MustCompile(`(?im)^\s*(?:[-*]\s*)?(?:screenshots?|visual[\s_-]*proof|visual|ui[\s_-]*evidence)\s*:\s*(.+)$`)
	uiImageRefRe       = regexp.MustCompile(`(?i)!\[[^\]]*\]\([^)]+\)|https?://\S+\.(?:png|jpe?g|webp|gif)\b|[A-Za-z0-9_./-]+\.(?:png|jpe?g|webp|gif)\b`)
	uiBrowserToolRe    = regexp.MustCompile(`(?i)\b(?:playwright|chromium|headless|puppeteer|cypress|webkit)\b`)
	uiViewportRe       = regexp.MustCompile(`(?i)\b\d{3,4}\s*[x×]\s*\d{3,4}\b|\b\d{3,4}\s*(?:px|w)\b|\bviewport[s]?\b[^\n]*\b\d{3,4}\b|\b(?:mobile|desktop|tablet)\s*\(?\s*\d{3,4}\b`)
	uiEmpiricalCheckRe = regexp.MustCompile(`(?i)\b(?:console|csp|overflow|a11y|accessibility|contrast|wcag|axe|lighthouse|cls|lcp|scrollwidth)\b`)
	uiOutcomeRe        = regexp.MustCompile(`(?i)(?:\b(?:0|zero|pass(?:ed|ing)?|clean|ok|none|verified|no\s+errors?)\b|:\s*0\b)`)
)

// ValidateUIEvidence enforces screenshot/visual verification evidence in PR bodies
// when require_ui_evidence is enabled and changed files match configured ui_paths globs.
func ValidateUIEvidence(body string, changedPaths []string, cfg config.Config) []string {
	if !cfg.RequireUIEvidence || len(cfg.UIPaths) == 0 || len(changedPaths) == 0 {
		return nil
	}
	var matched []string
	for _, p := range changedPaths {
		norm := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "./")
		for _, pat := range cfg.UIPaths {
			if gitdiff.MatchGlob(pat, norm) {
				matched = append(matched, norm)
				break
			}
		}
	}
	if len(matched) == 0 {
		return nil
	}

	cleaned := htmlCommentRe.ReplaceAllString(body, "")
	for _, m := range uiEvidenceLineRe.FindAllStringSubmatch(cleaned, -1) {
		if hasConcreteProofValue(m[1]) {
			return nil
		}
	}
	if sec, ok := extractH2Section(cleaned, "Visual Proof"); ok && hasConcreteProofValue(sec) {
		return nil
	}
	if sec, ok := extractH2Section(cleaned, "Screenshots"); ok && hasConcreteProofValue(sec) {
		return nil
	}
	if uiImageRefRe.MatchString(cleaned) {
		return nil
	}
	if hasStructuredBrowserProof(cleaned) {
		return nil
	}

	return []string{fmt.Sprintf("UI file(s) changed (%s) require non-empty visual verification proof (Screenshots:/Visual Proof:, Playwright/headless browser verification, or image artifact) when require_ui_evidence=true", strings.Join(matched, ", "))}
}

func stripOptionalLabelPrefix(s string) string {
	if idx := strings.Index(s, ":"); idx >= 0 {
		prefix := s[:idx]
		after := s[idx+1:]
		if !strings.HasPrefix(after, "//") && !strings.ContainsAny(prefix, `/\`) {
			return strings.TrimSpace(after)
		}
	}
	return s
}

func isStubProofValue(val string) bool {
	if val == "" || hasUnfilledPlaceholder(val) {
		return true
	}
	low := strings.ToLower(val)
	return low == "none" || low == "n/a" || low == "na" || low == "skipped" || low == "todo"
}

func hasConcreteProofValue(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		val := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*"))
		if !isStubProofValue(stripOptionalLabelPrefix(val)) {
			return true
		}
	}
	return false
}

func hasStructuredBrowserProof(cleaned string) bool {
	var kept []string
	for _, rawLine := range strings.Split(cleaned, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rawLine), "-*"))
		if trimmed == "" || hasUnfilledPlaceholder(trimmed) {
			continue
		}
		if isStubProofValue(stripOptionalLabelPrefix(trimmed)) {
			continue
		}
		kept = append(kept, trimmed)
	}
	if len(kept) == 0 {
		return false
	}
	joined := strings.Join(kept, "\n")
	return uiBrowserToolRe.MatchString(joined) &&
		uiViewportRe.MatchString(joined) &&
		uiEmpiricalCheckRe.MatchString(joined) &&
		uiOutcomeRe.MatchString(joined)
}

// IsGitRepo reports whether repoDir resides inside a git working tree.
func IsGitRepo(repoDir string) bool {
	out, err := runGitOutput(repoDir, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// DetectGitBranch returns the current checked-out branch name, or empty string if detached/unavailable.
func DetectGitBranch(repoDir string) string {
	out, err := runGitOutput(repoDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(out)
	if branch == "" || branch == "HEAD" {
		return ""
	}
	return branch
}

// DetectDefaultBaseRef resolves origin/HEAD, origin/main, or main when present in repoDir.
func DetectDefaultBaseRef(repoDir string) string {
	if out, err := runGitOutput(repoDir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		ref := strings.TrimSpace(out)
		if ref != "" && !strings.HasPrefix(ref, "-") && gitCommitExists(repoDir, ref) {
			return ref
		}
	}
	for _, cand := range []string{"origin/main", "main"} {
		if gitCommitExists(repoDir, cand) {
			return cand
		}
	}
	return ""
}

func runGitOutput(repoDir string, args ...string) (string, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	fullArgs := append([]string{"-C", repoDir}, args...)
	cmd := exec.Command("git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

// ValidateProofFile confines, parses, and verifies a ProofOfExecution JSON file.
// It returns exit code 2 on confinement/JSON errors and 1 on non-zero command exit_code.
func ValidateProofFile(repoDir, proofPath string) (*cmdrun.ProofOfExecution, int, error) {
	confined, err := fspath.ConfineExistingFile(repoDir, proofPath)
	if err != nil {
		return nil, 2, fmt.Errorf("--proof: %w", err)
	}
	raw, err := os.ReadFile(confined)
	if err != nil {
		return nil, 2, fmt.Errorf("read --proof %s: %w", proofPath, err)
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, 2, fmt.Errorf("invalid --proof JSON in %s: expected JSON object", proofPath)
	}
	var proof cmdrun.ProofOfExecution
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&proof); err != nil {
		return nil, 2, fmt.Errorf("invalid --proof JSON in %s: %w", proofPath, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, 2, fmt.Errorf("invalid --proof JSON in %s: trailing data", proofPath)
	}
	if strings.TrimSpace(proof.Command) == "" || strings.TrimSpace(proof.Summary) == "" || strings.TrimSpace(proof.StdoutSHA256) == "" || proof.DurationMS < 0 {
		return nil, 2, fmt.Errorf("invalid --proof JSON in %s: command, summary, stdout_sha256, and non-negative duration_ms are required", proofPath)
	}
	if proof.ExitCode != 0 {
		return &proof, 1, fmt.Errorf("--proof command %q exited with non-zero status %d", proof.Command, proof.ExitCode)
	}
	return &proof, 0, nil
}

func appendSynthesizedVerification(body string, proof *cmdrun.ProofOfExecution) string {
	cmdLine := sanitizeProofField(proof.Command)
	sumLine := sanitizeProofField(proof.Summary)
	shaLine := sanitizeProofField(proof.StdoutSHA256)
	sec := fmt.Sprintf(
		"## Verification\nRAN: %s\nRESULT: exit 0 (%dms, sha256:%s)\nTESTS: %s\nSEEDS: none\nNOT RUN: none\n",
		cmdLine, proof.DurationMS, shaLine, sumLine,
	)
	if strings.TrimSpace(body) == "" {
		return sec
	}
	return strings.TrimRight(body, "\r\n") + "\n\n" + sec
}

func verifyBodyAgainstProof(verifSec string, proof *cmdrun.ProofOfExecution) string {
	found := parseVerificationFields(verifSec)
	if ranVal, ok := found["RAN"]; ok && ranVal != "" && !hasUnfilledPlaceholder(ranVal) {
		if !ranMatchesProof(ranVal, proof.Command) {
			return fmt.Sprintf("## Verification RAN: %q does not match --proof command %q", ranVal, proof.Command)
		}
	}
	if resVal, ok := found["RESULT"]; ok && resVal != "" {
		low := strings.ToLower(resVal)
		if strings.Contains(low, "fail") && !strings.Contains(low, "0 fail") {
			return fmt.Sprintf("## Verification RESULT: %q conflicts with --proof exit_code 0", resVal)
		}
	}
	return ""
}

func ranMatchesProof(ranVal, proofCmd string) bool {
	lowRan := strings.ToLower(strings.TrimSpace(ranVal))
	lowCmd := strings.ToLower(strings.TrimSpace(proofCmd))
	if lowRan == "" || lowCmd == "" {
		return false
	}
	if strings.Contains(lowRan, lowCmd) || strings.Contains(lowCmd, lowRan) {
		return true
	}
	cmdTokens := strings.Fields(lowCmd)
	allCmdInRan := len(cmdTokens) > 0
	for _, tok := range cmdTokens {
		if !strings.Contains(lowRan, tok) {
			allCmdInRan = false
			break
		}
	}
	if allCmdInRan {
		return true
	}
	ranTokens := strings.Fields(lowRan)
	allRanInCmd := len(ranTokens) > 0
	for _, tok := range ranTokens {
		if !strings.Contains(lowCmd, tok) {
			allRanInCmd = false
			break
		}
	}
	return allRanInCmd
}

func sanitizeProofField(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// FindCodeownersHits checks changed paths in opts against CODEOWNERS rules (informational).
func FindCodeownersHits(opts gitdiff.Options) []CodeownersHit {
	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	coFile := ""
	for _, cand := range []string{
		filepath.Join(repoDir, ".github", "CODEOWNERS"),
		filepath.Join(repoDir, "CODEOWNERS"),
		filepath.Join(repoDir, "docs", "CODEOWNERS"),
	} {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			coFile = cand
			break
		}
	}
	if coFile == "" {
		return nil
	}

	data, err := os.ReadFile(coFile)
	if err != nil {
		return nil
	}
	type coRule struct {
		pat    string
		glob   string
		owners string
	}
	var rules []coRule
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pat := fields[0]
		owners := strings.Join(fields[1:], " ")
		rules = append(rules, coRule{
			pat:    pat,
			glob:   normalizeCodeownersPattern(pat),
			owners: owners,
		})
	}
	if len(rules) == 0 {
		return nil
	}

	diffRes, err := gitdiff.Inspect(opts)
	if err != nil {
		return nil
	}

	var paths []string
	seen := make(map[string]bool)
	for _, e := range diffRes.Entries {
		if e.PreviousPath != "" && !seen[e.PreviousPath] {
			seen[e.PreviousPath] = true
			paths = append(paths, e.PreviousPath)
		}
		if e.Path != "" && !seen[e.Path] {
			seen[e.Path] = true
			paths = append(paths, e.Path)
		}
	}

	var hits []CodeownersHit
	for _, p := range paths {
		var matched *coRule
		for i := range rules {
			if gitdiff.MatchGlob(rules[i].glob, p) {
				matched = &rules[i]
			}
		}
		if matched != nil {
			hits = append(hits, CodeownersHit{
				Path:   p,
				Rule:   matched.pat,
				Owners: matched.owners,
			})
		}
	}
	return hits
}

func normalizeCodeownersPattern(pat string) string {
	anchored := strings.HasPrefix(pat, "/")
	if anchored {
		pat = strings.TrimPrefix(pat, "/")
	}
	dirOnly := strings.HasSuffix(pat, "/")
	if !anchored && !strings.Contains(strings.TrimSuffix(pat, "/"), "/") {
		pat = "**/" + pat
	}
	if dirOnly {
		pat += "**"
	}
	return pat
}
