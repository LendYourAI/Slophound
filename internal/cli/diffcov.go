package cli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/fspath"
	"github.com/LendYourAI/slophound/internal/gitdiff"
)

// DiffCovFileResult holds covered/uncovered executable diff line counts for one file.
type DiffCovFileResult struct {
	Path           string `json:"path"`
	CoveredLines   int    `json:"covered_lines"`
	UncoveredLines int    `json:"uncovered_lines"`
	Flagged        bool   `json:"flagged"`
}

// DiffCovReport summarizes diff-line coverage across modified/added production files.
type DiffCovReport struct {
	OK             bool                `json:"ok"`
	CoveredLines   int                 `json:"covered_lines"`
	UncoveredLines int                 `json:"uncovered_lines"`
	FlaggedFiles   []string            `json:"flagged_files,omitempty"`
	Files          []DiffCovFileResult `json:"files,omitempty"`
}

type covLineMap map[string]map[int]int

func analyzeDiffCoverage(repoDir, baseRef, headRef, coverProfilePath, lcovPath string) (DiffCovReport, int, error) {
	dir, rootReal, err := fspath.ConfineRoot(repoDir)
	if err != nil {
		return DiffCovReport{}, 2, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}

	modPrefix, err := readGoModulePrefix(dir)
	if err != nil {
		return DiffCovReport{}, 2, err
	}

	cov := make(covLineMap)
	if strings.TrimSpace(coverProfilePath) != "" {
		confined, cErr := fspath.ConfineExistingFile(dir, coverProfilePath)
		if cErr != nil {
			return DiffCovReport{}, 2, fmt.Errorf("--coverprofile: %w", cErr)
		}
		raw, rErr := os.ReadFile(confined)
		if rErr != nil {
			return DiffCovReport{}, 2, fmt.Errorf("read --coverprofile %s: %w", coverProfilePath, rErr)
		}
		if pErr := parseGoCoverProfile(string(raw), modPrefix, absDir, rootReal, cov); pErr != nil {
			return DiffCovReport{}, 2, fmt.Errorf("parse --coverprofile %s: %w", coverProfilePath, pErr)
		}
	}

	if strings.TrimSpace(lcovPath) != "" {
		confined, cErr := fspath.ConfineExistingFile(dir, lcovPath)
		if cErr != nil {
			return DiffCovReport{}, 2, fmt.Errorf("--lcov: %w", cErr)
		}
		raw, rErr := os.ReadFile(confined)
		if rErr != nil {
			return DiffCovReport{}, 2, fmt.Errorf("read --lcov %s: %w", lcovPath, rErr)
		}
		if pErr := parseLCOV(string(raw), modPrefix, absDir, rootReal, cov); pErr != nil {
			return DiffCovReport{}, 2, fmt.Errorf("parse --lcov %s: %w", lcovPath, pErr)
		}
	}

	diffRes, dErr := gitdiff.Inspect(gitdiff.Options{
		RepoDir: dir,
		BaseRef: baseRef,
		HeadRef: headRef,
	})
	if dErr != nil {
		return DiffCovReport{}, 2, dErr
	}

	addedByFile := make(map[string]map[int]bool)
	for _, al := range diffRes.AddedLines {
		if strings.TrimSpace(al.Text) == "" || isExcludedTestPath(al.Path) {
			continue
		}
		p := normalizeRepoRel(al.Path)
		if p == "" {
			continue
		}
		if addedByFile[p] == nil {
			addedByFile[p] = make(map[int]bool)
		}
		addedByFile[p][al.Line] = true
	}

	var paths []string
	for p := range addedByFile {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	report := DiffCovReport{OK: true}
	for _, p := range paths {
		lineHits, ok := cov[p]
		if !ok {
			continue
		}
		var covered, uncovered int
		for ln := range addedByFile[p] {
			hits, isExec := lineHits[ln]
			if !isExec {
				continue
			}
			if hits > 0 {
				covered++
			} else {
				uncovered++
			}
		}
		if covered == 0 && uncovered == 0 {
			continue
		}
		flagged := covered == 0 && uncovered > 0
		report.CoveredLines += covered
		report.UncoveredLines += uncovered
		report.Files = append(report.Files, DiffCovFileResult{
			Path:           p,
			CoveredLines:   covered,
			UncoveredLines: uncovered,
			Flagged:        flagged,
		})
		if flagged {
			report.FlaggedFiles = append(report.FlaggedFiles, p)
		}
	}

	if len(report.FlaggedFiles) > 0 {
		report.OK = false
		return report, 1, nil
	}
	return report, 0, nil
}

func readGoModulePrefix(repoDir string) (string, error) {
	goModProbe := filepath.Join(repoDir, "go.mod")
	if _, err := os.Lstat(goModProbe); os.IsNotExist(err) {
		return "", nil
	}
	confined, err := fspath.ConfineExistingFile(repoDir, "go.mod")
	if err != nil {
		return "", fmt.Errorf("confine go.mod: %w", err)
	}
	raw, err := os.ReadFile(confined)
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(strings.TrimRight(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			if idx := strings.Index(mod, "//"); idx >= 0 {
				mod = strings.TrimSpace(mod[:idx])
			}
			return strings.Trim(mod, `"`), nil
		}
	}
	return "", nil
}

func parseGoCoverProfile(content, modPrefix, absDir, rootReal string, cov covLineMap) error {
	for i, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.TrimRight(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return fmt.Errorf("line %d: expected '<file>:<range> <numStmt> <count>'", i+1)
		}
		colon := strings.LastIndex(fields[0], ":")
		if colon <= 0 {
			return fmt.Errorf("line %d: missing file/range separator", i+1)
		}
		rawFile := fields[0][:colon]
		span := fields[0][colon+1:]
		startLine, endLine, err := parseCoverSpan(span)
		if err != nil {
			return fmt.Errorf("line %d: %w", i+1, err)
		}
		numStmt, err := strconv.Atoi(fields[1])
		if err != nil || numStmt < 0 {
			return fmt.Errorf("line %d: invalid numStmt %q", i+1, fields[1])
		}
		count, err := strconv.Atoi(fields[2])
		if err != nil || count < 0 {
			return fmt.Errorf("line %d: invalid count %q", i+1, fields[2])
		}
		if numStmt == 0 {
			continue
		}
		norm := normalizeCoveragePath(rawFile, modPrefix, absDir, rootReal)
		if norm == "" {
			continue
		}
		for ln := startLine; ln <= endLine; ln++ {
			recordCovHit(cov, norm, ln, count)
		}
	}
	return nil
}

func parseCoverSpan(span string) (int, int, error) {
	comma := strings.Index(span, ",")
	if comma <= 0 {
		return 0, 0, fmt.Errorf("invalid range %q", span)
	}
	startLine, err := parseLineDotCol(span[:comma])
	if err != nil {
		return 0, 0, err
	}
	endLine, err := parseLineDotCol(span[comma+1:])
	if err != nil {
		return 0, 0, err
	}
	if endLine < startLine {
		return 0, 0, fmt.Errorf("end line %d before start line %d", endLine, startLine)
	}
	return startLine, endLine, nil
}

func parseLineDotCol(part string) (int, error) {
	dot := strings.Index(part, ".")
	if dot <= 0 {
		return 0, fmt.Errorf("invalid position %q", part)
	}
	n, err := strconv.Atoi(part[:dot])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid line number in %q", part)
	}
	return n, nil
}

func parseLCOV(content, modPrefix, absDir, rootReal string, cov covLineMap) error {
	curFile := ""
	for i, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.TrimRight(rawLine, "\r"))
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "SF:"):
			rawFile := strings.TrimSpace(strings.TrimPrefix(line, "SF:"))
			curFile = normalizeCoveragePath(rawFile, modPrefix, absDir, rootReal)
		case strings.HasPrefix(line, "DA:"):
			if curFile == "" {
				return fmt.Errorf("line %d: DA record before SF", i+1)
			}
			parts := strings.Split(strings.TrimPrefix(line, "DA:"), ",")
			if len(parts) < 2 {
				return fmt.Errorf("line %d: invalid DA record %q", i+1, line)
			}
			ln, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil || ln <= 0 {
				return fmt.Errorf("line %d: invalid DA line %q", i+1, parts[0])
			}
			hits, err := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err != nil || hits < 0 {
				return fmt.Errorf("line %d: invalid DA hits %q", i+1, parts[1])
			}
			recordCovHit(cov, curFile, ln, hits)
		case line == "end_of_record":
			curFile = ""
		}
	}
	return nil
}

func recordCovHit(cov covLineMap, relPath string, line, hits int) {
	m := cov[relPath]
	if m == nil {
		m = make(map[int]int)
		cov[relPath] = m
	}
	if prev, ok := m[line]; !ok || hits > prev {
		m[line] = hits
	}
}

func normalizeCoveragePath(rawFile, modPrefix, absDir, rootReal string) string {
	trimmed := strings.TrimSpace(rawFile)
	if trimmed == "" {
		return ""
	}
	slash := strings.ReplaceAll(trimmed, "\\", "/")
	if modPrefix != "" && strings.HasPrefix(slash, modPrefix+"/") {
		return normalizeRepoRel(strings.TrimPrefix(slash, modPrefix+"/"))
	}
	if filepath.IsAbs(trimmed) {
		cleaned := filepath.Clean(trimmed)
		for _, base := range []string{rootReal, absDir} {
			if base == "" {
				continue
			}
			if rel, err := filepath.Rel(base, cleaned); err == nil && isSubRelPath(rel) {
				return normalizeRepoRel(filepath.ToSlash(rel))
			}
		}
		if evalPath, err := filepath.EvalSymlinks(cleaned); err == nil {
			if rel, err := filepath.Rel(rootReal, evalPath); err == nil && isSubRelPath(rel) {
				return normalizeRepoRel(filepath.ToSlash(rel))
			}
		}
	}
	return normalizeRepoRel(slash)
}

func normalizeRepoRel(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	p = strings.TrimPrefix(p, "./")
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

func isSubRelPath(rel string) bool {
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}

func isExcludedTestPath(relPath string) bool {
	norm := normalizeRepoRel(relPath)
	if norm == "" {
		return true
	}
	low := strings.ToLower(norm)
	base := path.Base(low)
	if strings.HasSuffix(base, "_test.go") {
		return true
	}
	if strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") {
		return true
	}
	if strings.HasPrefix(low, "tests/") || strings.Contains(low, "/tests/") {
		return true
	}
	return false
}
