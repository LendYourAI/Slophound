package prmeta

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	uiEvidenceLineRe = regexp.MustCompile(`(?im)^\s*(?:[-*]\s*)?(?:screenshots?|visual[\s_-]*proof|visual|ui[\s_-]*evidence)\s*:\s*(.+)$`)
	uiImageRefRe     = regexp.MustCompile(`(?i)!\[[^\]]*\]\([^)]+\)|https?://\S+\.(?:png|jpe?g|webp|gif)\b|[A-Za-z0-9_./-]+\.(?:png|jpe?g|webp|gif)\b`)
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

	return []string{fmt.Sprintf("UI file(s) changed (%s) require non-empty visual verification proof (Screenshots:/Visual Proof: or image artifact) when require_ui_evidence=true", strings.Join(matched, ", "))}
}

func hasConcreteProofValue(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		val := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*"))
		if val == "" {
			continue
		}
		if placeholderRe.MatchString(val) {
			continue
		}
		low := strings.ToLower(val)
		if low == "none" || low == "n/a" || low == "na" || low == "skipped" || low == "todo" {
			continue
		}
		return true
	}
	return false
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
