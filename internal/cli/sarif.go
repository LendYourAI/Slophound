package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/rules"
	"github.com/LendYourAI/slophound/internal/secrets"
)

const (
	sarifSchemaURL = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifVersion   = "2.1.0"
	slophoundURI   = "https://github.com/LendYourAI/slophound"
)

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name            string      `json:"name"`
	SemanticVersion string      `json:"semanticVersion"`
	InformationURI  string      `json:"informationUri"`
	Rules           []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID                   string                   `json:"id"`
	Name                 string                   `json:"name,omitempty"`
	ShortDescription     sarifMessage             `json:"shortDescription"`
	FullDescription      *sarifMessage            `json:"fullDescription,omitempty"`
	Help                 *sarifMultiformatMessage `json:"help,omitempty"`
	HelpURI              string                   `json:"helpUri,omitempty"`
	DefaultConfiguration sarifRuleConfiguration   `json:"defaultConfiguration"`
	Properties           *sarifRuleProperties     `json:"properties,omitempty"`
}

type sarifRuleConfiguration struct {
	Level string `json:"level"`
}

type sarifRuleProperties struct {
	SecuritySeverity string   `json:"security-severity,omitempty"`
	Tags             []string `json:"tags,omitempty"`
}

type sarifMultiformatMessage struct {
	Text     string `json:"text"`
	Markdown string `json:"markdown,omitempty"`
}

type sarifResult struct {
	RuleID    string          `json:"ruleId"`
	Level     string          `json:"level"`
	Message   sarifMessage    `json:"message"`
	Locations []sarifLocation `json:"locations"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           *sarifRegion          `json:"region,omitempty"`
}

type sarifArtifactLocation struct {
	URI       string `json:"uri"`
	URIBaseID string `json:"uriBaseId,omitempty"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

var secretContentRuleIDs = map[string]bool{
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

func buildSARIFReport(report Report, repoDir string) sarifLog {
	ruleSeverity := make(map[string]string)
	ruleOrder := make([]string, 0)
	for _, f := range report.Findings {
		id := normalizeSARIFRuleID(f.RuleID)
		if _, seen := ruleSeverity[id]; !seen {
			ruleSeverity[id] = f.Severity
			ruleOrder = append(ruleOrder, id)
		}
	}
	sort.Strings(ruleOrder)

	driverRules := make([]sarifRule, 0, len(ruleOrder))
	for _, id := range ruleOrder {
		driverRules = append(driverRules, buildSARIFRule(id, ruleSeverity[id]))
	}

	fallbackURI := sarifFallbackURI(repoDir)
	results := make([]sarifResult, 0, len(report.Findings))
	for _, f := range report.Findings {
		ruleID := normalizeSARIFRuleID(f.RuleID)
		sev := f.Severity
		if strings.TrimSpace(sev) == "" {
			if meta, ok := rules.Lookup(ruleID); ok {
				sev = meta.Severity
			}
		}
		var region *sarifRegion
		if f.Line > 0 {
			region = &sarifRegion{StartLine: f.Line}
		}
		results = append(results, sarifResult{
			RuleID:  ruleID,
			Level:   sarifLevel(sev),
			Message: sarifMessage{Text: sanitizeSARIFMessage(ruleID, f.Message)},
			Locations: []sarifLocation{
				{
					PhysicalLocation: sarifPhysicalLocation{
						ArtifactLocation: sarifArtifactLocation{
							URI:       normalizeSARIFURI(f.Path, fallbackURI),
							URIBaseID: "%SRCROOT%",
						},
						Region: region,
					},
				},
			},
		})
	}

	return sarifLog{
		Schema:  sarifSchemaURL,
		Version: sarifVersion,
		Runs: []sarifRun{
			{
				Tool: sarifTool{
					Driver: sarifDriver{
						Name:            "Slophound",
						SemanticVersion: Version,
						InformationURI:  slophoundURI,
						Rules:           driverRules,
					},
				},
				Results: results,
			},
		},
	}
}

func buildSARIFRule(ruleID, fallbackSeverity string) sarifRule {
	if meta, ok := rules.Lookup(ruleID); ok {
		title := strings.TrimSpace(meta.Title)
		if title == "" {
			title = ruleID
		}
		rationale := strings.TrimSpace(meta.Rationale)
		if rationale == "" {
			rationale = title
		}
		helpText := rationale
		helpMD := fmt.Sprintf("**%s**\n\n%s", title, rationale)
		if good := strings.TrimSpace(meta.GoodExample); good != "" {
			helpText = fmt.Sprintf("%s\n\nGood Example:\n%s", rationale, good)
			helpMD = fmt.Sprintf("%s\n\n**Good Example:**\n```\n%s\n```", helpMD, good)
		}
		tags := make([]string, 0, 2)
		if cat := strings.TrimSpace(meta.Category); cat != "" {
			tags = append(tags, cat)
		}
		if pack := strings.TrimSpace(meta.Pack); pack != "" {
			tags = append(tags, pack)
		}
		var props *sarifRuleProperties
		if strings.TrimSpace(meta.SecuritySeverity) != "" || len(tags) > 0 {
			props = &sarifRuleProperties{
				SecuritySeverity: strings.TrimSpace(meta.SecuritySeverity),
				Tags:             tags,
			}
		}
		return sarifRule{
			ID:               ruleID,
			Name:             title,
			ShortDescription: sarifMessage{Text: title},
			FullDescription:  &sarifMessage{Text: rationale},
			Help: &sarifMultiformatMessage{
				Text:     helpText,
				Markdown: helpMD,
			},
			HelpURI:              slophoundURI,
			DefaultConfiguration: sarifRuleConfiguration{Level: sarifLevel(meta.Severity)},
			Properties:           props,
		}
	}

	return sarifRule{
		ID:               ruleID,
		Name:             ruleID,
		ShortDescription: sarifMessage{Text: fmt.Sprintf("Custom guardrail rule %s", ruleID)},
		FullDescription:  &sarifMessage{Text: "Repository-configured Slophound guardrail rule."},
		Help: &sarifMultiformatMessage{
			Text: "Update the flagged code to satisfy the repository .slophound.json custom rule.",
		},
		HelpURI:              slophoundURI,
		DefaultConfiguration: sarifRuleConfiguration{Level: sarifLevel(fallbackSeverity)},
		Properties: &sarifRuleProperties{
			Tags: []string{"custom"},
		},
	}
}

func normalizeSARIFRuleID(raw string) string {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "slophound-check"
	}
	return id
}

func sarifLevel(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "error", "err", "critical", "high":
		return "error"
	case "warning", "warn", "medium":
		return "warning"
	case "note", "info", "low":
		return "note"
	default:
		return "error"
	}
}

func sanitizeSARIFMessage(ruleID, raw string) string {
	if secretContentRuleIDs[strings.ToLower(strings.TrimSpace(ruleID))] {
		return fmt.Sprintf("potential secret detected (%s)", ruleID)
	}
	cleaned := sanitizeOneLine(raw)
	if cleaned != "" {
		if _, matched := secrets.MatchLine(cleaned); matched {
			return fmt.Sprintf("potential secret detected (%s)", ruleID)
		}
		return cleaned
	}
	if meta, ok := rules.Lookup(ruleID); ok && strings.TrimSpace(meta.Title) != "" {
		return strings.TrimSpace(meta.Title)
	}
	return fmt.Sprintf("guardrail violation (%s)", ruleID)
}

func sarifFallbackURI(repoDir string) string {
	if strings.TrimSpace(repoDir) != "" {
		cfgPath := filepath.Join(repoDir, ".slophound.json")
		if info, err := os.Lstat(cfgPath); err == nil && info.Mode()&os.ModeSymlink == 0 && !info.IsDir() {
			return ".slophound.json"
		}
	}
	return "README.md"
}

func normalizeSARIFURI(pathStr, fallback string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(pathStr), "\\", "/")
	for strings.HasPrefix(norm, "./") {
		norm = strings.TrimPrefix(norm, "./")
	}
	norm = strings.TrimLeft(norm, "/")
	if norm == "" || norm == "." {
		return fallback
	}
	return norm
}

func encodeSARIF(report Report, repoDir string) ([]byte, error) {
	payload := buildSARIFReport(report, repoDir)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *App) renderSARIF(report Report, repoDir string) error {
	data, err := encodeSARIF(report, repoDir)
	if err != nil {
		return err
	}
	_, err = a.Stdout.Write(data)
	return err
}

func writeSARIFFile(repoDir, outPath string, report Report) error {
	target, err := confineSARIFOutPath(repoDir, outPath)
	if err != nil {
		return err
	}
	data, err := encodeSARIF(report, repoDir)
	if err != nil {
		return fmt.Errorf("encode SARIF: %w", err)
	}
	if err := contract.WriteFileAtomic(target, data, 0o644); err != nil {
		return fmt.Errorf("write --sarif-out %q: %w", outPath, err)
	}
	return nil
}

func confineSARIFOutPath(repoDir, outPath string) (string, error) {
	trimmed := strings.TrimSpace(outPath)
	if trimmed == "" {
		return "", fmt.Errorf("--sarif-out requires a non-empty path")
	}
	if hasParentTraversal(trimmed) {
		return "", fmt.Errorf("--sarif-out %q must not contain '..' traversal", outPath)
	}
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	absRoot, err := filepath.Abs(repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve repo root: %w", err)
	}
	rootReal, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repo symlinks: %w", err)
	}

	var relPath string
	if filepath.IsAbs(trimmed) {
		rel, rErr := relativeWithinRoot(absRoot, rootReal, filepath.Clean(trimmed))
		if rErr != nil {
			return "", fmt.Errorf("--sarif-out %q escapes repository root", outPath)
		}
		relPath = rel
	} else {
		if filepath.VolumeName(trimmed) != "" {
			return "", fmt.Errorf("--sarif-out %q escapes repository root", outPath)
		}
		cleaned := filepath.Clean(trimmed)
		if !isStrictSubRel(cleaned) {
			return "", fmt.Errorf("--sarif-out %q escapes repository root", outPath)
		}
		relPath = cleaned
	}

	parts := strings.Split(filepath.ToSlash(relPath), "/")
	cur := rootReal
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("--sarif-out %q contains invalid path segment", outPath)
		}
		cur = filepath.Join(cur, part)
		info, lErr := os.Lstat(cur)
		if lErr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("--sarif-out %q traverses or targets a symlink", outPath)
			}
			if i == len(parts)-1 {
				if info.IsDir() {
					return "", fmt.Errorf("--sarif-out %q is a directory", outPath)
				}
			} else {
				if !info.IsDir() {
					return "", fmt.Errorf("--sarif-out %q parent %q is not a directory", outPath, part)
				}
				curReal, eErr := filepath.EvalSymlinks(cur)
				if eErr != nil {
					return "", fmt.Errorf("resolve --sarif-out parent: %w", eErr)
				}
				if !isStrictSubPath(rootReal, curReal) {
					return "", fmt.Errorf("--sarif-out %q escapes repository root", outPath)
				}
			}
			continue
		}
		if os.IsNotExist(lErr) {
			break
		}
		return "", fmt.Errorf("stat --sarif-out %q: %w", outPath, lErr)
	}

	finalTarget := filepath.Join(rootReal, relPath)
	if !isStrictSubPath(rootReal, finalTarget) {
		return "", fmt.Errorf("--sarif-out %q escapes repository root", outPath)
	}
	return finalTarget, nil
}

func hasParentTraversal(raw string) bool {
	norm := strings.ReplaceAll(raw, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func relativeWithinRoot(absRoot, rootReal, target string) (string, error) {
	if rel, err := filepath.Rel(rootReal, target); err == nil && isStrictSubRel(rel) {
		return rel, nil
	}
	if rel, err := filepath.Rel(absRoot, target); err == nil && isStrictSubRel(rel) {
		return rel, nil
	}
	return "", fmt.Errorf("outside root")
}

func isStrictSubRel(rel string) bool {
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}

func isStrictSubPath(rootReal, target string) bool {
	rel, err := filepath.Rel(rootReal, target)
	return err == nil && isStrictSubRel(rel)
}
