package webui

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/audit"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"github.com/LendYourAI/slophound/internal/rules"
	"github.com/LendYourAI/slophound/internal/secrets"
	"github.com/LendYourAI/slophound/internal/slop"
)

// EnrichedFinding pairs a guardrail finding with catalog rationale and Bad-vs-Good examples.
type EnrichedFinding struct {
	RuleID      string `json:"rule_id"`
	Severity    string `json:"severity"`
	Path        string `json:"path,omitempty"`
	Line        int    `json:"line,omitempty"`
	Message     string `json:"message"`
	Title       string `json:"title,omitempty"`
	Category    string `json:"category,omitempty"`
	Pack        string `json:"pack,omitempty"`
	Rationale   string `json:"rationale,omitempty"`
	BadExample  string `json:"bad_example,omitempty"`
	GoodExample string `json:"good_example,omitempty"`
}

// DirtySummary reports working-tree (`--dirty`) guardrail findings for /api/health.
type DirtySummary struct {
	OK           bool              `json:"ok"`
	FilesChanged int               `json:"files_changed"`
	LinesAdded   int               `json:"lines_added"`
	LinesDeleted int               `json:"lines_deleted"`
	FindingCount int               `json:"finding_count"`
	Stacks       []string          `json:"stacks,omitempty"`
	Findings     []EnrichedFinding `json:"findings"`
	Error        string            `json:"error,omitempty"`
}

// HealthResponse is returned by GET /api/health.
type HealthResponse struct {
	RepoDir       string            `json:"repo_dir"`
	GeneratedAt   string            `json:"generated_at"`
	OK            bool              `json:"ok"`
	Score         int               `json:"score"`
	RawScore      int               `json:"raw_score"`
	BaselineFile  string            `json:"baseline_file,omitempty"`
	Audit         audit.Summary     `json:"audit"`
	AuditFindings []EnrichedFinding `json:"audit_findings"`
	Dirty         DirtySummary      `json:"dirty"`
}

// RulesResponse is returned by GET /api/rules.
type RulesResponse struct {
	RepoDir        string        `json:"repo_dir"`
	Count          int           `json:"count"`
	Rules          []rules.Rule  `json:"rules"`
	DetectedStacks []string      `json:"detected_stacks"`
	Config         config.Config `json:"config"`
}

var secretRuleIDs = map[string]bool{
	"github-pat":        true,
	"github-token":      true,
	"aws-access-key":    true,
	"pem-private-key":   true,
	"lya-service-token": true,
	"slack-token":       true,
	"provider-api-key":  true,
	"secret-assignment": true,
	"secret-pattern":    true,
}

func (s *appServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	rep, err := audit.Run(audit.Options{RepoDir: s.repoDir})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("audit failed: %v", err))
		return
	}

	auditFindings := make([]EnrichedFinding, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		auditFindings = append(auditFindings, enrichFinding(f))
	}

	dirty := inspectDirtyForUI(s.repoDir)

	absRepo, absErr := filepath.Abs(s.repoDir)
	repoLabel := s.repoDir
	if absErr == nil {
		repoLabel = absRepo
	}

	resp := HealthResponse{
		RepoDir:       repoLabel,
		GeneratedAt:   s.now().UTC().Format(time.RFC3339),
		OK:            rep.OK,
		Score:         rep.Score,
		RawScore:      rep.Summary.RawScore,
		BaselineFile:  rep.BaselineFile,
		Audit:         rep.Summary,
		AuditFindings: auditFindings,
		Dirty:         dirty,
	}
	writeJSON(w, r, http.StatusOK, resp)
}

func (s *appServer) handleRules(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	pack := strings.TrimSpace(r.URL.Query().Get("pack"))
	cat := strings.TrimSpace(r.URL.Query().Get("category"))

	filtered := rules.Filter(pack, cat)
	if q != "" {
		matched := make([]rules.Rule, 0, len(filtered))
		for _, rule := range filtered {
			if strings.Contains(strings.ToLower(rule.ID), q) ||
				strings.Contains(strings.ToLower(rule.Title), q) ||
				strings.Contains(strings.ToLower(rule.Rationale), q) {
				matched = append(matched, rule)
			}
		}
		filtered = matched
	}

	cfg, err := config.Load(s.repoDir)
	if err != nil {
		cfg = config.Default()
	}

	resp := RulesResponse{
		RepoDir:        s.repoDir,
		Count:          len(filtered),
		Rules:          filtered,
		DetectedStacks: config.DetectStacks(s.repoDir),
		Config:         cfg,
	}
	writeJSON(w, r, http.StatusOK, resp)
}

func enrichFinding(f audit.Finding) EnrichedFinding {
	msg := sanitizeFindingMessage(f.RuleID, f.Message)
	ef := EnrichedFinding{
		RuleID:   f.RuleID,
		Severity: f.Severity,
		Path:     f.Path,
		Line:     f.Line,
		Message:  msg,
	}
	if meta, ok := rules.Lookup(f.RuleID); ok {
		ef.Title = meta.Title
		ef.Category = meta.Category
		ef.Pack = meta.Pack
		ef.Rationale = meta.Rationale
		ef.BadExample = meta.BadExample
		ef.GoodExample = meta.GoodExample
		if strings.TrimSpace(ef.Severity) == "" {
			ef.Severity = meta.Severity
		}
	}
	return ef
}

func sanitizeFindingMessage(ruleID, raw string) string {
	if secretRuleIDs[strings.ToLower(strings.TrimSpace(ruleID))] {
		return fmt.Sprintf("potential secret detected (%s)", ruleID)
	}
	if _, matched := secrets.MatchLine(raw); matched {
		return fmt.Sprintf("potential secret detected (%s)", ruleID)
	}
	return raw
}

func inspectDirtyForUI(repoDir string) DirtySummary {
	cfg, err := config.Load(repoDir)
	if err != nil {
		return DirtySummary{OK: false, Findings: []EnrichedFinding{}, Error: err.Error()}
	}
	diffRes, err := gitdiff.Inspect(gitdiff.Options{RepoDir: repoDir, Dirty: true})
	if err != nil {
		return DirtySummary{OK: false, Findings: []EnrichedFinding{}, Error: err.Error()}
	}

	raw := make([]audit.Finding, 0)
	for _, v := range gitdiff.Evaluate(diffRes, cfg) {
		raw = append(raw, audit.Finding{
			RuleID:   v.RuleID,
			Severity: "error",
			Path:     v.Path,
			Line:     v.Line,
			Message:  v.Message,
		})
	}
	for _, sf := range secrets.Scan(diffRes) {
		raw = append(raw, audit.Finding{
			RuleID:   sf.RuleID,
			Severity: "error",
			Path:     sf.Path,
			Line:     sf.Line,
			Message:  sf.Message,
		})
	}
	customRules := make([]slop.CustomRuleSpec, 0, len(cfg.CustomRules))
	for _, cr := range cfg.CustomRules {
		customRules = append(customRules, slop.CustomRuleSpec{
			ID:       cr.ID,
			Message:  cr.Message,
			Glob:     cr.Glob,
			Pattern:  cr.Pattern,
			Severity: cr.Severity,
		})
	}
	for _, sf := range slop.ScanWithOptions(diffRes, slop.Options{
		RepoDir:                 repoDir,
		CustomRules:             customRules,
		GlobMatcher:             gitdiff.MatchGlob,
		MaxFunctionLines:        cfg.MaxFunctionLines,
		DisableMaxFunctionLines: cfg.MaxFunctionLines == 0,
	}) {
		raw = append(raw, audit.Finding{
			RuleID:   sf.RuleID,
			Severity: sf.Severity,
			Path:     sf.Path,
			Line:     sf.Line,
			Message:  sf.Message,
		})
	}

	stacks := config.DetectStacks(repoDir)
	raw = append(raw, scanDirtyPacks(repoDir, cfg, stacks, diffRes)...)

	if b, found, bErr := audit.LoadBaseline(repoDir, audit.DefaultBaselineFile); bErr == nil && found {
		raw, _, _ = audit.FilterFindings(raw, b, audit.LineLookupFromDiff(diffRes), repoDir)
	}

	enriched := make([]EnrichedFinding, 0, len(raw))
	for _, f := range raw {
		enriched = append(enriched, enrichFinding(f))
	}
	return DirtySummary{
		OK:           len(enriched) == 0,
		FilesChanged: len(diffRes.Entries),
		LinesAdded:   diffRes.TotalAdded,
		LinesDeleted: diffRes.TotalDeleted,
		FindingCount: len(enriched),
		Stacks:       stacks,
		Findings:     enriched,
	}
}

func scanDirtyPacks(repoDir string, cfg config.Config, stacks []string, diffRes *gitdiff.DiffResult) []audit.Finding {
	reg := all.DefaultRegistry()
	var requested []string
	if cfg.Packs != nil {
		requested = append(requested, cfg.Packs...)
	} else {
		requested = append(requested, stacks...)
	}
	seen := make(map[string]bool)
	input := packs.CheckInput{
		RepoDir:        repoDir,
		Diff:           diffRes,
		RequireSHAPins: cfg.RequireSHAPins,
	}
	var out []audit.Finding
	for _, name := range requested {
		p, ok := reg.Lookup(name)
		if !ok || seen[p.Name()] {
			continue
		}
		seen[p.Name()] = true
		var pfList []packs.Finding
		if ep, hasErr := p.(packs.ErrorPack); hasErr {
			var pErr error
			pfList, pErr = ep.CheckWithError(input)
			if pErr != nil {
				continue
			}
		} else {
			pfList = p.Check(input)
		}
		for _, pf := range pfList {
			out = append(out, audit.Finding{
				RuleID:   pf.RuleID,
				Severity: pf.Severity,
				Path:     pf.Path,
				Line:     pf.Line,
				Message:  pf.Message,
			})
		}
	}
	return out
}
