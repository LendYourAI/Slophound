package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/gitdiff"
)

const (
	// DefaultBaselineFile is the default repo-relative baseline ratchet file.
	DefaultBaselineFile = ".slophound-baseline.json"
	// BaselineVersion is the schema version for .slophound-baseline.json.
	BaselineVersion = 1
)

// Baseline stores SHA256 finding fingerprints to ratchet legacy findings safely.
// It never stores raw secret text or source line contents.
type Baseline struct {
	Version     int             `json:"version"`
	GeneratedAt string          `json:"generated_at,omitempty"`
	Entries     []BaselineEntry `json:"entries"`
}

// BaselineEntry records one fingerprinted finding occurrence budget.
type BaselineEntry struct {
	Fingerprint string `json:"fingerprint"`
	RuleID      string `json:"rule_id"`
	Path        string `json:"path,omitempty"`
	Count       int    `json:"count,omitempty"`
}

// BaselineStatus summarizes baseline presence and ratchet comparison against the repository.
type BaselineStatus struct {
	Exists           bool      `json:"exists"`
	File             string    `json:"file"`
	Version          int       `json:"version,omitempty"`
	GeneratedAt      string    `json:"generated_at,omitempty"`
	EntryCount       int       `json:"entry_count"`
	TotalBudget      int       `json:"total_budget"`
	ActiveFindings   int       `json:"active_findings"`
	BaselinedMatched int       `json:"baselined_matched"`
	StaleEntries     int       `json:"stale_entries"`
	Score            int       `json:"score"`
	RawScore         int       `json:"raw_score"`
	Unbaselined      []Finding `json:"unbaselined,omitempty"`
}

// NormalizePath cleans slash separators and leading ./ from a repo-relative path.
func NormalizePath(p string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	for strings.HasPrefix(norm, "./") {
		norm = strings.TrimPrefix(norm, "./")
	}
	return strings.TrimLeft(norm, "/")
}

// Fingerprint computes sha256(ruleID + "|" + normPath + "|" + sha256(trimmedLine)).
func Fingerprint(ruleID, filePath, lineText string) string {
	normRule := strings.TrimSpace(ruleID)
	normPath := NormalizePath(filePath)
	trimmedLine := strings.TrimSpace(lineText)
	lineHash := sha256Hex(trimmedLine)
	return sha256Hex(normRule + "|" + normPath + "|" + lineHash)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// LineLookupFromDiff builds a LineKey -> line text map from parsed DiffResult added lines.
func LineLookupFromDiff(res *gitdiff.DiffResult) map[LineKey]string {
	out := make(map[LineKey]string)
	if res == nil {
		return out
	}
	for _, al := range res.AddedLines {
		if al.Line <= 0 {
			continue
		}
		out[LineKey{Path: NormalizePath(al.Path), Line: al.Line}] = al.Text
	}
	return out
}

// BuildBaseline constructs a deterministic Baseline from findings without storing secret/line text.
func BuildBaseline(findings []Finding, lineLookup map[LineKey]string, repoDir string, now time.Time) Baseline {
	if now.IsZero() {
		now = time.Now()
	}
	byFP := make(map[string]*BaselineEntry)
	diskCache := make(map[string][]string)

	for _, f := range findings {
		lineText := resolveFindingLine(repoDir, f, lineLookup, diskCache)
		fp := Fingerprint(f.RuleID, f.Path, lineText)
		if entry, exists := byFP[fp]; exists {
			entry.Count++
			continue
		}
		byFP[fp] = &BaselineEntry{
			Fingerprint: fp,
			RuleID:      strings.TrimSpace(f.RuleID),
			Path:        NormalizePath(f.Path),
			Count:       1,
		}
	}

	entries := make([]BaselineEntry, 0, len(byFP))
	for _, e := range byFP {
		entries = append(entries, *e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].RuleID != entries[j].RuleID {
			return entries[i].RuleID < entries[j].RuleID
		}
		if entries[i].Path != entries[j].Path {
			return entries[i].Path < entries[j].Path
		}
		return entries[i].Fingerprint < entries[j].Fingerprint
	})

	return Baseline{
		Version:     BaselineVersion,
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Entries:     entries,
	}
}

// FilterFindings filters out findings matching baselined fingerprints up to each entry's Count.
func FilterFindings(findings []Finding, b Baseline, lineLookup map[LineKey]string, repoDir string) (unbaselined []Finding, baselinedCount int, staleCount int) {
	remaining := make(map[string]int, len(b.Entries))
	for _, e := range b.Entries {
		fp := strings.ToLower(strings.TrimSpace(e.Fingerprint))
		if fp == "" {
			continue
		}
		cnt := e.Count
		if cnt <= 0 {
			cnt = 1
		}
		remaining[fp] += cnt
	}

	diskCache := make(map[string][]string)
	unbaselined = make([]Finding, 0)
	for _, f := range findings {
		lineText := resolveFindingLine(repoDir, f, lineLookup, diskCache)
		fp := Fingerprint(f.RuleID, f.Path, lineText)
		if rem := remaining[fp]; rem > 0 {
			remaining[fp] = rem - 1
			baselinedCount++
			continue
		}
		unbaselined = append(unbaselined, f)
	}

	for _, rem := range remaining {
		if rem > 0 {
			staleCount += rem
		}
	}
	return unbaselined, baselinedCount, staleCount
}

// ConfineBaselinePath validates that baselinePath stays strictly inside repoDir without symlink escape.
func ConfineBaselinePath(repoDir, baselinePath string) (string, error) {
	trimmed := strings.TrimSpace(baselinePath)
	if trimmed == "" {
		trimmed = DefaultBaselineFile
	}
	if hasParentTraversal(trimmed) {
		return "", fmt.Errorf("baseline path %q must not contain '..' traversal", baselinePath)
	}
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	rootInfo, err := os.Lstat(repoDir)
	if err != nil {
		return "", fmt.Errorf("stat repo dir %s: %w", repoDir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink repo directory: %s", repoDir)
	}
	if !rootInfo.IsDir() {
		return "", fmt.Errorf("repo path is not a directory: %s", repoDir)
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
			return "", fmt.Errorf("baseline path %q escapes repository root", baselinePath)
		}
		relPath = rel
	} else {
		if filepath.VolumeName(trimmed) != "" {
			return "", fmt.Errorf("baseline path %q escapes repository root", baselinePath)
		}
		cleaned := filepath.Clean(trimmed)
		if !isStrictSubRel(cleaned) {
			return "", fmt.Errorf("baseline path %q escapes repository root", baselinePath)
		}
		relPath = cleaned
	}

	parts := strings.Split(filepath.ToSlash(relPath), "/")
	cur := rootReal
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("baseline path %q contains invalid path segment", baselinePath)
		}
		cur = filepath.Join(cur, part)
		info, lErr := os.Lstat(cur)
		if lErr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("baseline path %q traverses or targets a symlink", baselinePath)
			}
			if i == len(parts)-1 {
				if info.IsDir() {
					return "", fmt.Errorf("baseline path %q is a directory", baselinePath)
				}
			} else {
				if !info.IsDir() {
					return "", fmt.Errorf("baseline path %q parent %q is not a directory", baselinePath, part)
				}
				curReal, eErr := filepath.EvalSymlinks(cur)
				if eErr != nil {
					return "", fmt.Errorf("resolve baseline parent: %w", eErr)
				}
				if !isStrictSubPath(rootReal, curReal) {
					return "", fmt.Errorf("baseline path %q escapes repository root", baselinePath)
				}
			}
			continue
		}
		if os.IsNotExist(lErr) {
			break
		}
		return "", fmt.Errorf("stat baseline path %q: %w", baselinePath, lErr)
	}

	finalTarget := filepath.Join(rootReal, relPath)
	if !isStrictSubPath(rootReal, finalTarget) {
		return "", fmt.Errorf("baseline path %q escapes repository root", baselinePath)
	}
	return finalTarget, nil
}

// LoadBaseline reads and validates a symlink-confined baseline JSON file.
// Returns (zero, false, nil) when the file does not exist.
func LoadBaseline(repoDir, baselinePath string) (Baseline, bool, error) {
	target, err := ConfineBaselinePath(repoDir, baselinePath)
	if err != nil {
		return Baseline{}, false, err
	}
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return Baseline{}, false, nil
		}
		return Baseline{}, false, fmt.Errorf("stat baseline %s: %w", baselinePath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return Baseline{}, false, fmt.Errorf("baseline path %q must be a regular non-symlink file", baselinePath)
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		return Baseline{}, false, fmt.Errorf("read baseline %s: %w", baselinePath, err)
	}
	var b Baseline
	if err := json.Unmarshal(raw, &b); err != nil {
		return Baseline{}, false, fmt.Errorf("invalid baseline JSON %s: %w", baselinePath, err)
	}
	if b.Version != 0 && b.Version != BaselineVersion {
		return Baseline{}, false, fmt.Errorf("unsupported baseline version %d in %s", b.Version, baselinePath)
	}
	if b.Version == 0 {
		b.Version = BaselineVersion
	}
	if b.Entries == nil {
		b.Entries = []BaselineEntry{}
	}
	for i := range b.Entries {
		b.Entries[i].Fingerprint = strings.ToLower(strings.TrimSpace(b.Entries[i].Fingerprint))
		if b.Entries[i].Fingerprint == "" {
			return Baseline{}, false, fmt.Errorf("baseline entry %d missing fingerprint", i)
		}
		if b.Entries[i].Count <= 0 {
			b.Entries[i].Count = 1
		}
	}
	return b, true, nil
}

// SaveBaseline atomically writes b to a symlink-confined path inside repoDir.
func SaveBaseline(repoDir, baselinePath string, b Baseline) (string, error) {
	if b.Version == 0 {
		b.Version = BaselineVersion
	}
	if b.Entries == nil {
		b.Entries = []BaselineEntry{}
	}
	target, err := ConfineBaselinePath(repoDir, baselinePath)
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode baseline JSON: %w", err)
	}
	data = append(data, '\n')
	if err := contract.WriteFileAtomic(target, data, 0o644); err != nil {
		return "", fmt.Errorf("write baseline %s: %w", baselinePath, err)
	}
	return target, nil
}

// CreateBaseline scans repoDir and writes a fresh baseline file atomically.
func CreateBaseline(opts Options, now time.Time) (Baseline, string, error) {
	scanOpts := opts
	scanOpts.NoBaseline = true
	res, err := RunDetailed(scanOpts)
	if err != nil {
		return Baseline{}, "", err
	}
	rel := strings.TrimSpace(opts.BaselinePath)
	if rel == "" {
		rel = DefaultBaselineFile
	}
	b := BuildBaseline(res.RawFindings, res.LineTexts, opts.RepoDir, now)
	target, err := SaveBaseline(opts.RepoDir, rel, b)
	if err != nil {
		return Baseline{}, "", err
	}
	return b, target, nil
}

// EvaluateBaseline loads the baseline file and compares it against a full-repo audit.
func EvaluateBaseline(opts Options) (BaselineStatus, error) {
	rel := strings.TrimSpace(opts.BaselinePath)
	if rel == "" {
		rel = DefaultBaselineFile
	}
	b, found, err := LoadBaseline(opts.RepoDir, rel)
	if err != nil {
		return BaselineStatus{}, err
	}
	if !found {
		return BaselineStatus{
			Exists: false,
			File:   rel,
		}, nil
	}

	scanOpts := opts
	scanOpts.NoBaseline = true
	res, err := RunDetailed(scanOpts)
	if err != nil {
		return BaselineStatus{}, err
	}
	unbaselined, matched, stale := FilterFindings(res.RawFindings, b, res.LineTexts, opts.RepoDir)
	totalBudget := 0
	for _, e := range b.Entries {
		totalBudget += e.Count
	}
	return BaselineStatus{
		Exists:           true,
		File:             rel,
		Version:          b.Version,
		GeneratedAt:      b.GeneratedAt,
		EntryCount:       len(b.Entries),
		TotalBudget:      totalBudget,
		ActiveFindings:   len(unbaselined),
		BaselinedMatched: matched,
		StaleEntries:     stale,
		Score:            ComputeScore(unbaselined),
		RawScore:         ComputeScore(res.RawFindings),
		Unbaselined:      unbaselined,
	}, nil
}

func resolveFindingLine(repoDir string, f Finding, lineLookup map[LineKey]string, diskCache map[string][]string) string {
	if f.Line <= 0 || strings.TrimSpace(f.Path) == "" {
		return ""
	}
	norm := NormalizePath(f.Path)
	if lineLookup != nil {
		if text, ok := lineLookup[LineKey{Path: norm, Line: f.Line}]; ok {
			return text
		}
	}
	if strings.TrimSpace(repoDir) == "" || hasParentTraversal(norm) {
		return ""
	}
	lines, cached := diskCache[norm]
	if !cached {
		lines = readConfinedRepoLines(repoDir, norm)
		diskCache[norm] = lines
	}
	if f.Line >= 1 && f.Line <= len(lines) {
		return lines[f.Line-1]
	}
	return ""
}

func readConfinedRepoLines(repoDir, normRel string) []string {
	rootReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return nil
	}
	full := filepath.Join(repoDir, filepath.FromSlash(normRel))
	info, err := os.Lstat(full)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > DefaultMaxFileBytes {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil || !isWithinRepoRoot(rootReal, resolved) {
		return nil
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	return strings.Split(text, "\n")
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
