package audit

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"github.com/LendYourAI/slophound/internal/rules"
	"github.com/LendYourAI/slophound/internal/secrets"
	"github.com/LendYourAI/slophound/internal/slop"
)

// DefaultMaxFileBytes bounds individual tracked files read during full-repo audit.
const DefaultMaxFileBytes int64 = 2 * 1024 * 1024

// LineKey uniquely identifies a 1-based line inside a normalized repo-relative path.
type LineKey struct {
	Path string
	Line int
}

// Finding represents a normalized guardrail finding produced by a full-repo audit.
type Finding struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

// Summary holds aggregate metrics and 0-100 health score telemetry for an audit run.
type Summary struct {
	OK               bool     `json:"ok"`
	Score            int      `json:"score"`
	RawScore         int      `json:"raw_score"`
	FilesScanned     int      `json:"files_scanned"`
	LinesScanned     int      `json:"lines_scanned"`
	SkippedBinary    int      `json:"skipped_binary,omitempty"`
	SkippedSymlink   int      `json:"skipped_symlink,omitempty"`
	SkippedOversized int      `json:"skipped_oversized,omitempty"`
	FindingCount     int      `json:"finding_count"`
	RawFindingCount  int      `json:"raw_finding_count"`
	BaselinedCount   int      `json:"baselined_count"`
	StaleBaseline    int      `json:"stale_baseline,omitempty"`
	ErrorCount       int         `json:"error_count"`
	WarningCount     int         `json:"warning_count"`
	Stacks           []string    `json:"stacks,omitempty"`
	TestHealth       *TestHealth `json:"test_health,omitempty"`
	DurationMS       int64       `json:"duration_ms"`
}

// Report is the structured output of `slophound audit`.
type Report struct {
	OK           bool      `json:"ok"`
	Score        int       `json:"score"`
	BaselineFile string    `json:"baseline_file,omitempty"`
	Summary      Summary   `json:"summary"`
	Findings     []Finding `json:"findings"`
}

// Options configures a full-repo audit scan.
type Options struct {
	RepoDir      string
	Packs        []string
	BaselinePath string
	NoBaseline   bool
	MaxFileBytes int64
	SkipSecrets  bool
	SkipSlop     bool
	SkipPacks    bool
}

// ScanResult holds full-repo scan results before/after baseline filtering plus line text lookup.
type ScanResult struct {
	Report      Report
	RawFindings []Finding
	LineTexts   map[LineKey]string
}

var secretRuleIDSet = map[string]bool{
	"github-pat":        true,
	"github-token":      true,
	"aws-access-key":    true,
	"pem-private-key":   true,
	"lya-service-token": true,
	"slack-token":       true,
	"provider-api-key":  true,
	"secret-assignment": true,
	"secret-pattern":    true,
	"sensitive-file":    true,
}

// Run executes a full-repo audit and returns the scored Report.
func Run(opts Options) (Report, error) {
	res, err := RunDetailed(opts)
	if err != nil {
		return Report{}, err
	}
	return res.Report, nil
}

// RunDetailed executes a full-repo audit and returns raw findings, filtered report, and line lookup.
func RunDetailed(opts Options) (*ScanResult, error) {
	start := time.Now()
	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFileBytes
	}

	cfg, err := config.Load(repoDir)
	if err != nil {
		return nil, err
	}

	reg := all.DefaultRegistry()
	for _, name := range opts.Packs {
		if _, ok := reg.Lookup(name); !ok {
			return nil, fmt.Errorf("unknown pack %q", name)
		}
	}

	diffRes, lineTexts, stats, err := buildFullRepoDiff(repoDir, maxBytes)
	if err != nil {
		return nil, err
	}

	rawFindings := make([]Finding, 0)
	if !opts.SkipSecrets {
		for _, sf := range secrets.Scan(diffRes) {
			rawFindings = append(rawFindings, Finding{
				RuleID:   sf.RuleID,
				Severity: "error",
				Path:     sf.Path,
				Line:     sf.Line,
				Message:  sf.Message,
			})
		}
	}

	if !opts.SkipSlop {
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
			rawFindings = append(rawFindings, Finding{
				RuleID:   sf.RuleID,
				Severity: sf.Severity,
				Path:     sf.Path,
				Line:     sf.Line,
				Message:  sf.Message,
			})
		}
	}

	stacks := config.DetectStacks(repoDir)
	if !opts.SkipPacks {
		packFindings, err := runAuditPacks(repoDir, cfg, reg, stacks, opts.Packs, diffRes)
		if err != nil {
			return nil, err
		}
		rawFindings = append(rawFindings, packFindings...)
	}

	sortFindings(rawFindings)

	activeFindings := rawFindings
	baselinedCount := 0
	staleCount := 0
	usedBaseline := ""

	if !opts.NoBaseline {
		baselineRel := strings.TrimSpace(opts.BaselinePath)
		explicit := baselineRel != ""
		if !explicit {
			baselineRel = DefaultBaselineFile
		}
		b, found, bErr := LoadBaseline(repoDir, baselineRel)
		if bErr != nil {
			return nil, bErr
		}
		if explicit && !found {
			return nil, fmt.Errorf("baseline file not found: %s", opts.BaselinePath)
		}
		if found {
			usedBaseline = baselineRel
			activeFindings, baselinedCount, staleCount = FilterFindings(rawFindings, b, lineTexts, repoDir)
		}
	}

	if activeFindings == nil {
		activeFindings = []Finding{}
	}

	rawScore := ComputeScore(rawFindings)
	score := ComputeScore(activeFindings)
	errCount, warnCount := countSeverities(activeFindings)
	ok := len(activeFindings) == 0

	rep := Report{
		OK:           ok,
		Score:        score,
		BaselineFile: usedBaseline,
		Summary: Summary{
			OK:               ok,
			Score:            score,
			RawScore:         rawScore,
			FilesScanned:     stats.filesScanned,
			LinesScanned:     stats.linesScanned,
			SkippedBinary:    stats.skippedBinary,
			SkippedSymlink:   stats.skippedSymlink,
			SkippedOversized: stats.skippedOversized,
			FindingCount:     len(activeFindings),
			RawFindingCount:  len(rawFindings),
			BaselinedCount:   baselinedCount,
			StaleBaseline:    staleCount,
			ErrorCount:       errCount,
			WarningCount:     warnCount,
			Stacks:           stacks,
			TestHealth:       computeTestHealth(stats.auditedFiles, cfg),
			DurationMS:       time.Since(start).Milliseconds(),
		},
		Findings: activeFindings,
	}

	return &ScanResult{
		Report:      rep,
		RawFindings: rawFindings,
		LineTexts:   lineTexts,
	}, nil
}

func runAuditPacks(
	repoDir string,
	cfg config.Config,
	reg *packs.Registry,
	stacks []string,
	cliPacks []string,
	diffRes *gitdiff.DiffResult,
) ([]Finding, error) {
	var requested []string
	if cfg.Packs != nil {
		requested = append(requested, cfg.Packs...)
	} else {
		requested = append(requested, stacks...)
		if cfg.PHPVanilla != nil && cfg.PHPVanilla.Enabled != nil {
			if *cfg.PHPVanilla.Enabled {
				requested = append(requested, "php-vanilla")
			} else {
				filtered := requested[:0]
				for _, s := range requested {
					if !strings.EqualFold(s, "php-vanilla") {
						filtered = append(filtered, s)
					}
				}
				requested = filtered
			}
		}
	}
	requested = append(requested, cliPacks...)

	seen := make(map[string]bool)
	input := packs.CheckInput{
		RepoDir:        repoDir,
		Diff:           diffRes,
		RequireSHAPins: cfg.RequireSHAPins,
	}
	var findings []Finding
	for _, name := range requested {
		p, ok := reg.Lookup(name)
		if !ok {
			continue
		}
		canonical := p.Name()
		if seen[canonical] {
			continue
		}
		seen[canonical] = true

		var packFindings []packs.Finding
		if ep, hasErr := p.(packs.ErrorPack); hasErr {
			var packErr error
			packFindings, packErr = ep.CheckWithError(input)
			if packErr != nil {
				return nil, packErr
			}
		} else {
			packFindings = p.Check(input)
		}
		for _, pf := range packFindings {
			findings = append(findings, Finding{
				RuleID:   pf.RuleID,
				Severity: pf.Severity,
				Path:     pf.Path,
				Line:     pf.Line,
				Message:  pf.Message,
			})
		}
	}
	return findings, nil
}

// ComputeScore calculates a deterministic 0-100 health score from findings.
func ComputeScore(findings []Finding) int {
	score := 100
	for _, f := range findings {
		score -= findingPenalty(f)
		if score <= 0 {
			return 0
		}
	}
	if score > 100 {
		return 100
	}
	return score
}

func findingPenalty(f Finding) int {
	sev := strings.ToLower(strings.TrimSpace(f.Severity))
	cat := ""
	if meta, ok := rules.Lookup(f.RuleID); ok {
		cat = strings.ToLower(strings.TrimSpace(meta.Category))
		if sev == "" {
			sev = strings.ToLower(strings.TrimSpace(meta.Severity))
		}
	}
	if secretRuleIDSet[strings.ToLower(strings.TrimSpace(f.RuleID))] {
		cat = "security"
	}

	switch sev {
	case "warning", "warn", "medium":
		switch cat {
		case "security":
			return 8
		case "supply-chain", "config":
			return 5
		default:
			return 3
		}
	case "note", "info", "low":
		return 1
	default:
		switch cat {
		case "security":
			return 20
		case "supply-chain", "config":
			return 12
		default:
			return 8
		}
	}
}

func countSeverities(findings []Finding) (errors int, warnings int) {
	for _, f := range findings {
		sev := strings.ToLower(strings.TrimSpace(f.Severity))
		if sev == "warning" || sev == "warn" || sev == "medium" {
			warnings++
		} else if sev != "note" && sev != "info" && sev != "low" {
			errors++
		}
	}
	return errors, warnings
}

func sortFindings(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		pi := NormalizePath(findings[i].Path)
		pj := NormalizePath(findings[j].Path)
		if pi != pj {
			return pi < pj
		}
		if findings[i].Line != findings[j].Line {
			return findings[i].Line < findings[j].Line
		}
		return findings[i].RuleID < findings[j].RuleID
	})
}
