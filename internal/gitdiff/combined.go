package gitdiff

import (
	"bytes"
	"strconv"
	"strings"
)

type numstatEntry struct {
	oldPath   string
	newPath   string
	additions int
	deletions int
}

// runCombinedDiff runs a single git diff invocation collecting raw metadata, numstat counts,
// and unified -U0 hunks without repeating --find-copies-harder passes.
func runCombinedDiff(repoDir string, diffArgs []string) ([]Entry, int, int, []AddedLine, error) {
	args := make([]string, 0, len(diffArgs)+14)
	args = append(args,
		"-c", "core.quotePath=false",
		"diff",
		"--raw",
		"--numstat",
		"-U0",
		"-M",
		"-C",
		"--find-copies-harder",
		"--no-color",
		"--no-ext-diff",
		"-z",
	)
	args = append(args, diffArgs...)
	args = append(args, "--")

	out, err := runGit(repoDir, args...)
	if err != nil {
		return nil, 0, 0, nil, err
	}

	entries, addedCount, deletedCount, patchOut := ParseCombinedDiff(out)
	knownPaths := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !strings.HasPrefix(e.Status, "D") &&
			e.OldMode != "120000" && e.OldMode != "160000" &&
			e.NewMode != "120000" && e.NewMode != "160000" {
			knownPaths[e.Path] = true
		}
	}
	addedLines := ParseUnifiedHunks("", patchOut, knownPaths)
	return entries, addedCount, deletedCount, addedLines, nil
}

// ParseCombinedDiff parses NUL-delimited output from `git diff --raw --numstat -U0 -M -C -z`.
// It populates Additions and Deletions on each returned Entry and returns total added/deleted
// counts along with the trailing unified patch bytes.
func ParseCombinedDiff(raw []byte) (entries []Entry, totalAdded int, totalDeleted int, patch []byte) {
	if len(raw) == 0 {
		return nil, 0, 0, nil
	}

	pos := 0
	for pos < len(raw) && raw[pos] == ':' {
		hdrTok, nextPos, ok := nextNulToken(raw, pos)
		if !ok {
			pos = nextPos
			break
		}
		pos = nextPos
		fields := strings.Fields(string(hdrTok[1:]))
		if len(fields) < 5 {
			continue
		}
		oldMode, newMode, status := fields[0], fields[1], fields[4]
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			oldTok, p1, ok1 := nextNulToken(raw, pos)
			if !ok1 {
				pos = p1
				break
			}
			newTok, p2, ok2 := nextNulToken(raw, p1)
			pos = p2
			if !ok2 {
				break
			}
			entries = append(entries, Entry{
				OldMode:      oldMode,
				NewMode:      newMode,
				Status:       status,
				PreviousPath: string(oldTok),
				Path:         string(newTok),
			})
		} else {
			pathTok, p1, ok1 := nextNulToken(raw, pos)
			pos = p1
			if !ok1 {
				break
			}
			entries = append(entries, Entry{
				OldMode: oldMode,
				NewMode: newMode,
				Status:  status,
				Path:    string(pathTok),
			})
		}
	}

	var stats []numstatEntry
	for pos < len(raw) {
		if raw[pos] == 0 {
			pos++
			break
		}
		tok, nextPos, ok := nextNulToken(raw, pos)
		if !ok {
			pos = nextPos
			break
		}
		pos = nextPos
		if len(tok) == 0 {
			break
		}
		parts := strings.SplitN(string(tok), "\t", 3)
		if len(parts) < 3 {
			break
		}
		oldPath, newPath := "", parts[2]
		if parts[2] == "" {
			oldTok, p1, ok1 := nextNulToken(raw, pos)
			if !ok1 {
				pos = p1
				break
			}
			newTok, p2, ok2 := nextNulToken(raw, p1)
			pos = p2
			if !ok2 {
				break
			}
			oldPath = string(oldTok)
			newPath = string(newTok)
		}
		add := 0
		del := 0
		if n, err := strconv.Atoi(parts[0]); err == nil {
			add = n
		}
		if n, err := strconv.Atoi(parts[1]); err == nil {
			del = n
		}
		totalAdded += add
		totalDeleted += del
		stats = append(stats, numstatEntry{
			oldPath:   oldPath,
			newPath:   newPath,
			additions: add,
			deletions: del,
		})
	}

	attachNumstat(entries, stats)
	if pos < len(raw) {
		patch = raw[pos:]
	}
	return entries, totalAdded, totalDeleted, patch
}

func nextNulToken(data []byte, pos int) (tok []byte, nextPos int, ok bool) {
	if pos >= len(data) {
		return nil, pos, false
	}
	idx := bytes.IndexByte(data[pos:], 0)
	if idx < 0 {
		return data[pos:], len(data), true
	}
	return data[pos : pos+idx], pos + idx + 1, true
}

func attachNumstat(entries []Entry, stats []numstatEntry) {
	if len(entries) == 0 || len(stats) == 0 {
		return
	}
	type pairKey struct{ prev, path string }
	byPair := make(map[pairKey]int, len(entries))
	byPath := make(map[string]int, len(entries))
	for i, e := range entries {
		byPair[pairKey{prev: e.PreviousPath, path: e.Path}] = i
		if _, exists := byPath[e.Path]; !exists {
			byPath[e.Path] = i
		}
	}
	for i, st := range stats {
		if i < len(entries) && entries[i].Path == st.newPath && (st.oldPath == "" || entries[i].PreviousPath == st.oldPath) {
			entries[i].Additions += st.additions
			entries[i].Deletions += st.deletions
			continue
		}
		if idx, ok := byPair[pairKey{prev: st.oldPath, path: st.newPath}]; ok {
			entries[idx].Additions += st.additions
			entries[idx].Deletions += st.deletions
			continue
		}
		if idx, ok := byPath[st.newPath]; ok {
			entries[idx].Additions += st.additions
			entries[idx].Deletions += st.deletions
		}
	}
}
