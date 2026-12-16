package slop

import (
	"fmt"
	"hash/fnv"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

const dupBlockMinLines = 18

type dupItem struct {
	text    string
	origIdx int
	line    int
}

type dupHunk struct {
	path  string
	items []dupItem
}

type dupWindowLoc struct {
	hunkIdx int
	offset  int
}

// scanDuplicateBlocks flags newly added blocks of 18+ consecutive normalized
// non-trivial lines duplicated within or across production files in the diff.
func scanDuplicateBlocks(lines []gitdiff.AddedLine, repoDir string) []Finding {
	hunks := buildDupHunks(lines, repoDir)
	if len(hunks) == 0 {
		return nil
	}

	var findings []Finding
	seen := make(map[uint64][]dupWindowLoc)

	for hIdx := 0; hIdx < len(hunks); hIdx++ {
		h := hunks[hIdx]
		for off := 0; off+dupBlockMinLines <= len(h.items); {
			win := h.items[off : off+dupBlockMinLines]
			key := hashDupWindow(win)
			matchLoc, matched := findDupMatch(hunks, seen[key], hIdx, off, win)
			if !matched {
				seen[key] = append(seen[key], dupWindowLoc{hunkIdx: hIdx, offset: off})
				off++
				continue
			}

			mh := hunks[matchLoc.hunkIdx]
			matchLen := extendDupMatch(h.items, off, mh.items, matchLoc.offset, hIdx == matchLoc.hunkIdx)
			if !IsSuppressedWithRepo(repoDir, lines, h.items[off].origIdx, "SLOP-DUP-BLOCK") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-DUP-BLOCK",
					Severity: "error",
					Path:     h.path,
					Line:     h.items[off].line,
					Message: fmt.Sprintf(
						"duplicate code block (%d normalized lines) matches %s:%d",
						matchLen, mh.path, mh.items[matchLoc.offset].line,
					),
				})
			}
			off += matchLen
		}
	}

	return findings
}

func buildDupHunks(lines []gitdiff.AddedLine, repoDir string) []dupHunk {
	codeLines := collectProdCodeLines(lines, repoDir, true)
	var hunks []dupHunk
	var cur *dupHunk
	prevPath := ""
	prevLine := 0
	prevHunkKey := 0

	for i := 0; i < len(codeLines); i++ {
		cl := codeLines[i]
		if cur == nil || cl.path != prevPath || cl.line != prevLine+1 || cl.hunkKey != prevHunkKey {
			hunks = append(hunks, dupHunk{path: cl.path})
			cur = &hunks[len(hunks)-1]
		}
		prevPath = cl.path
		prevLine = cl.line
		prevHunkKey = cl.hunkKey

		if normText, ok := normalizeDupLine(cl.text); ok {
			cur.items = append(cur.items, dupItem{
				text:    normText,
				origIdx: cl.origIdx,
				line:    cl.line,
			})
		}
	}

	filtered := hunks[:0]
	for i := 0; i < len(hunks); i++ {
		if len(hunks[i].items) >= dupBlockMinLines {
			filtered = append(filtered, hunks[i])
		}
	}
	return filtered
}

func hashDupWindow(win []dupItem) uint64 {
	h := fnv.New64a()
	sep := []byte{'\n'}
	for i := 0; i < len(win); i++ {
		_, _ = h.Write([]byte(win[i].text))
		_, _ = h.Write(sep)
	}
	return h.Sum64()
}

func findDupMatch(hunks []dupHunk, locs []dupWindowLoc, curHunk, curOff int, win []dupItem) (dupWindowLoc, bool) {
	for i := 0; i < len(locs); i++ {
		loc := locs[i]
		if loc.hunkIdx == curHunk && loc.offset+dupBlockMinLines > curOff {
			continue
		}
		cand := hunks[loc.hunkIdx].items[loc.offset : loc.offset+dupBlockMinLines]
		if dupWindowsEqual(cand, win) {
			return loc, true
		}
	}
	return dupWindowLoc{}, false
}

func dupWindowsEqual(a, b []dupItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if a[i].text != b[i].text {
			return false
		}
	}
	return true
}

func extendDupMatch(cur []dupItem, curOff int, prev []dupItem, prevOff int, sameHunk bool) int {
	n := dupBlockMinLines
	for curOff+n < len(cur) && prevOff+n < len(prev) {
		if sameHunk && prevOff+n >= curOff {
			break
		}
		if cur[curOff+n].text != prev[prevOff+n].text {
			break
		}
		n++
	}
	return n
}
