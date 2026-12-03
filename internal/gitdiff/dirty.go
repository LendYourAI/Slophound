package gitdiff

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const emptyTreeHash = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func inspectDirty(repoDir string) (*DiffResult, error) {
	if _, err := runGit(repoDir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return nil, fmt.Errorf("gitdiff: not a git repository: %s", repoDir)
	}

	repoReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return nil, fmt.Errorf("gitdiff: resolve repo dir %s: %w", repoDir, err)
	}

	baseTree := emptyTreeHash
	if _, ok := gitRevParse(repoDir, "HEAD^{commit}"); ok {
		baseTree = "HEAD"
	}

	rawOut, err := runGit(repoDir, "diff", "--raw", "-M", "-C", "--find-copies-harder", "-z", baseTree, "--")
	if err != nil {
		return nil, err
	}
	entries := ParseRawDiff(rawOut)

	lsOut, err := runGit(repoDir, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	tracked := parseNulStrings(lsOut)

	numOut, err := runGit(repoDir, "diff", "--numstat", "-M", "-z", baseTree, "--")
	if err != nil {
		return nil, err
	}
	addedCount, deletedCount := ParseNumstat(numOut)

	patchOut, err := runGit(repoDir, "-c", "core.quotePath=false", "diff", "-U0", "-M", "-C", "--find-copies-harder", "--no-color", "--no-ext-diff", "-z", baseTree, "--")
	if err != nil {
		return nil, err
	}

	knownPaths := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !strings.HasPrefix(e.Status, "D") && e.OldMode != "120000" && e.OldMode != "160000" && e.NewMode != "120000" && e.NewMode != "160000" {
			knownPaths[e.Path] = true
		}
	}
	addedLines := ParseUnifiedHunks("", patchOut, knownPaths)

	untrackedOut, err := runGit(repoDir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	seenEntries := make(map[string]bool, len(entries))
	for _, e := range entries {
		seenEntries[e.Path] = true
	}

	for _, rel := range parseNulStrings(untrackedOut) {
		if seenEntries[rel] {
			continue
		}
		entry, lines, nAdded, ok, err := inspectUntrackedFile(repoDir, repoReal, rel)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		seenEntries[rel] = true
		entries = append(entries, entry)
		addedLines = append(addedLines, lines...)
		addedCount += nAdded
	}

	return &DiffResult{
		DiffSpec:          "dirty",
		Entries:           entries,
		TrackedPaths:      tracked,
		TotalAdded:        addedCount,
		TotalDeleted:      deletedCount,
		TotalChangedLines: addedCount + deletedCount,
		AddedLines:        addedLines,
	}, nil
}

func inspectUntrackedFile(repoDir, repoReal, rel string) (Entry, []AddedLine, int, bool, error) {
	if rel == "" || hasTraversalOrAbs(rel) {
		return Entry{}, nil, 0, false, nil
	}
	fullPath := filepath.Join(repoDir, filepath.FromSlash(rel))
	info, err := os.Lstat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, nil, 0, false, nil
		}
		return Entry{}, nil, 0, false, fmt.Errorf("gitdiff: lstat %s: %w", rel, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Entry{}, nil, 0, false, nil
	}
	resolved, err := filepath.EvalSymlinks(fullPath)
	if err != nil || !isWithinRepoRoot(repoReal, resolved) {
		return Entry{}, nil, 0, false, nil
	}

	data, err := os.ReadFile(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, nil, 0, false, nil
		}
		return Entry{}, nil, 0, false, fmt.Errorf("gitdiff: read %s: %w", rel, err)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return Entry{}, nil, 0, false, nil
	}

	entry := Entry{
		OldMode: "000000",
		NewMode: "100644",
		Status:  "A",
		Path:    rel,
	}
	if len(data) == 0 {
		return entry, nil, 0, true, nil
	}

	text := string(data)
	rawLines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		rawLines = rawLines[:len(rawLines)-1]
	}
	lines := make([]AddedLine, 0, len(rawLines))
	for idx, ln := range rawLines {
		lines = append(lines, AddedLine{
			Path: rel,
			Line: idx + 1,
			Text: strings.TrimSuffix(ln, "\r"),
		})
	}
	return entry, lines, len(rawLines), true, nil
}

func isWithinRepoRoot(rootReal, candidateReal string) bool {
	ca, cb := filepath.Clean(rootReal), filepath.Clean(candidateReal)
	if ca == cb || (runtime.GOOS == "windows" && strings.EqualFold(ca, cb)) {
		return true
	}
	rel, err := filepath.Rel(ca, cb)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
