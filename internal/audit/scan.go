package audit

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

type scanStats struct {
	filesScanned     int
	linesScanned     int
	skippedBinary    int
	skippedSymlink   int
	skippedOversized int
	auditedFiles     []auditedFileStat
}

func buildFullRepoDiff(repoDir string, maxFileBytes int64) (*gitdiff.DiffResult, map[LineKey]string, scanStats, error) {
	if _, err := runGit(repoDir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return nil, nil, scanStats{}, fmt.Errorf("not a git repository: %s", repoDir)
	}
	repoReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return nil, nil, scanStats{}, fmt.Errorf("resolve repo dir %s: %w", repoDir, err)
	}

	lsOut, err := runGit(repoDir, "ls-files", "-z")
	if err != nil {
		return nil, nil, scanStats{}, err
	}
	tracked := parseNulStrings(lsOut)

	entries := make([]gitdiff.Entry, 0, len(tracked))
	addedLines := make([]gitdiff.AddedLine, 0)
	lineTexts := make(map[LineKey]string)
	var stats scanStats

	for _, rel := range tracked {
		if rel == "" || hasTraversalOrAbs(rel) {
			continue
		}
		fullPath := filepath.Join(repoDir, filepath.FromSlash(rel))
		info, lErr := os.Lstat(fullPath)
		if lErr != nil {
			if os.IsNotExist(lErr) {
				continue
			}
			return nil, nil, stats, fmt.Errorf("lstat %s: %w", rel, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			stats.skippedSymlink++
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		resolved, eErr := filepath.EvalSymlinks(fullPath)
		if eErr != nil || !isWithinRepoRoot(repoReal, resolved) {
			stats.skippedSymlink++
			continue
		}
		if maxFileBytes > 0 && info.Size() > maxFileBytes {
			stats.skippedOversized++
			continue
		}

		data, rErr := os.ReadFile(fullPath)
		if rErr != nil {
			if os.IsNotExist(rErr) {
				continue
			}
			return nil, nil, stats, fmt.Errorf("read %s: %w", rel, rErr)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			stats.skippedBinary++
			continue
		}

		stats.filesScanned++
		entries = append(entries, gitdiff.Entry{
			OldMode: "000000",
			NewMode: "100644",
			Status:  "A",
			Path:    rel,
		})

		if len(data) == 0 {
			stats.auditedFiles = append(stats.auditedFiles, auditedFileStat{path: rel, lines: 0})
			continue
		}
		text := string(data)
		rawLines := strings.Split(text, "\n")
		if strings.HasSuffix(text, "\n") {
			rawLines = rawLines[:len(rawLines)-1]
		}
		stats.auditedFiles = append(stats.auditedFiles, auditedFileStat{path: rel, lines: len(rawLines)})
		normRel := NormalizePath(rel)
		for idx, ln := range rawLines {
			cleanLine := strings.TrimSuffix(ln, "\r")
			lineNum := idx + 1
			addedLines = append(addedLines, gitdiff.AddedLine{
				Path: rel,
				Line: lineNum,
				Text: cleanLine,
			})
			lineTexts[LineKey{Path: normRel, Line: lineNum}] = cleanLine
			stats.linesScanned++
		}
	}

	diffRes := &gitdiff.DiffResult{
		DiffSpec:          "audit",
		Entries:           entries,
		TrackedPaths:      tracked,
		TotalAdded:        stats.linesScanned,
		TotalChangedLines: stats.linesScanned,
		AddedLines:        addedLines,
	}
	return diffRes, lineTexts, stats, nil
}

func runGit(repoDir string, args ...string) ([]byte, error) {
	fullArgs := append([]string{"-C", repoDir}, args...)
	cmd := exec.Command("git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.Bytes(), nil
}

func parseNulStrings(raw []byte) []string {
	tokens := bytes.Split(raw, []byte{0})
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if len(tok) > 0 {
			out = append(out, string(tok))
		}
	}
	return out
}

func hasTraversalOrAbs(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") || filepath.IsAbs(p) {
		return true
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isWithinRepoRoot(rootReal, candidateReal string) bool {
	ca, cb := filepath.Clean(rootReal), filepath.Clean(candidateReal)
	if ca == cb || (runtime.GOOS == "windows" && strings.EqualFold(ca, cb)) {
		return true
	}
	rel, err := filepath.Rel(ca, cb)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
