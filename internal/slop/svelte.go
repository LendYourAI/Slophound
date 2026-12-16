package slop

import (
	"path"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

type codeLine struct {
	path    string
	line    int
	text    string
	origIdx int
	hunkKey int
}

type svelteLineInfo struct {
	text    string
	blockID int
}

type svelteParseState uint8

const (
	svelteTop svelteParseState = iota
	svelteHTMLComment
	svelteScriptTag
	svelteScriptBody
	svelteStyleTag
	svelteStyleBody
)

func collectProdCodeLines(lines []gitdiff.AddedLine, repoDir string, dupMode bool) []codeLine {
	var out []codeLine
	svelteCache := make(map[string]map[int]svelteLineInfo)

	for i := 0; i < len(lines); i++ {
		al := lines[i]
		norm := normalizePath(al.Path)
		if dupMode {
			if isDupBlockExemptPath(norm) {
				continue
			}
		} else if isNonProdCodePath(norm) {
			continue
		}

		if strings.EqualFold(path.Ext(norm), ".svelte") {
			extracted, cached := svelteCache[al.Path]
			if !cached {
				extracted = extractSvelteScriptLinesForPath(lines, al.Path, repoDir)
				svelteCache[al.Path] = extracted
			}
			if info, ok := extracted[i]; ok {
				out = append(out, codeLine{
					path:    al.Path,
					line:    al.Line,
					text:    info.text,
					origIdx: i,
					hunkKey: info.blockID,
				})
			}
			continue
		}

		out = append(out, codeLine{
			path:    al.Path,
			line:    al.Line,
			text:    al.Text,
			origIdx: i,
		})
	}
	return out
}

func extractSvelteScriptLinesForPath(lines []gitdiff.AddedLine, targetPath, repoDir string) map[int]svelteLineInfo {
	type indexedLine struct {
		origIdx int
		line    int
		text    string
	}
	var pathLines []indexedLine
	for i := 0; i < len(lines); i++ {
		if lines[i].Path == targetPath {
			pathLines = append(pathLines, indexedLine{
				origIdx: i,
				line:    lines[i].Line,
				text:    lines[i].Text,
			})
		}
	}
	if len(pathLines) == 0 {
		return nil
	}

	result := make(map[int]svelteLineInfo)
	if strings.TrimSpace(repoDir) != "" {
		if diskLines, ok := ReadRepoLines(repoDir, targetPath); ok {
			allMatch := true
			for _, pl := range pathLines {
				if pl.line < 1 || pl.line > len(diskLines) {
					allMatch = false
					break
				}
				if strings.TrimRight(diskLines[pl.line-1], "\r") != strings.TrimRight(pl.text, "\r") {
					allMatch = false
					break
				}
			}
			if allMatch {
				parsed := parseSvelteLines(diskLines, 0)
				for _, pl := range pathLines {
					if info, ok := parsed[pl.line-1]; ok {
						result[pl.origIdx] = info
					}
				}
				return result
			}
		}
	}

	// Fallback: parse contiguous diff hunks in memory when disk context is absent.
	blockOffset := 0
	for start := 0; start < len(pathLines); {
		end := start + 1
		for end < len(pathLines) && pathLines[end].line == pathLines[end-1].line+1 {
			end++
		}
		raw := make([]string, 0, end-start)
		for k := start; k < end; k++ {
			raw = append(raw, pathLines[k].text)
		}
		parsed := parseSvelteLines(raw, blockOffset)
		maxBlock := blockOffset
		for relIdx, info := range parsed {
			result[pathLines[start+relIdx].origIdx] = info
			if info.blockID > maxBlock {
				maxBlock = info.blockID
			}
		}
		blockOffset = maxBlock + 1
		start = end
	}
	return result
}

// parseSvelteLines extracts lines belonging to <script...>...</script> blocks
// from rawLines, returning a map from 0-based slice index to extracted script
// text and blockID while ignoring markup and <style> blocks.
func parseSvelteLines(rawLines []string, blockOffset int) map[int]svelteLineInfo {
	out := make(map[int]svelteLineInfo)
	state := svelteTop
	var tagQuote byte
	blockID := blockOffset

	for idx, raw := range rawLines {
		line := strings.TrimRight(raw, "\r")
		lowLine := strings.ToLower(line)
		startedInScript := state == svelteScriptBody
		var buf strings.Builder

		for i := 0; i < len(line); {
			switch state {
			case svelteHTMLComment:
				if strings.HasPrefix(line[i:], "-->") {
					state = svelteTop
					i += 3
				} else {
					i++
				}
			case svelteScriptTag, svelteStyleTag:
				c := line[i]
				if tagQuote != 0 {
					if c == tagQuote {
						tagQuote = 0
					}
					i++
					continue
				}
				if c == '"' || c == '\'' {
					tagQuote = c
					i++
					continue
				}
				if strings.HasPrefix(line[i:], "/>") {
					state = svelteTop
					i += 2
					continue
				}
				if c == '>' {
					if state == svelteScriptTag {
						blockID++
						state = svelteScriptBody
					} else {
						state = svelteStyleBody
					}
					i++
					continue
				}
				i++
			case svelteScriptBody:
				if endIdx, ok := matchSvelteCloseTag(lowLine, i, "</script"); ok {
					state = svelteTop
					i = endIdx
					continue
				}
				buf.WriteByte(line[i])
				i++
			case svelteStyleBody:
				if endIdx, ok := matchSvelteCloseTag(lowLine, i, "</style"); ok {
					state = svelteTop
					i = endIdx
					continue
				}
				i++
			default: // svelteTop
				if strings.HasPrefix(line[i:], "<!--") {
					state = svelteHTMLComment
					i += 4
					continue
				}
				if matchSvelteOpenTag(lowLine, i, "<script") {
					state = svelteScriptTag
					tagQuote = 0
					i += len("<script")
					continue
				}
				if matchSvelteOpenTag(lowLine, i, "<style") {
					state = svelteStyleTag
					tagQuote = 0
					i += len("<style")
					continue
				}
				i++
			}
		}

		extracted := buf.String()
		if (startedInScript && state == svelteScriptBody) || strings.TrimSpace(extracted) != "" {
			out[idx] = svelteLineInfo{
				text:    extracted,
				blockID: blockID,
			}
		}
	}

	return out
}

func matchSvelteOpenTag(lowLine string, i int, prefix string) bool {
	if !strings.HasPrefix(lowLine[i:], prefix) {
		return false
	}
	next := i + len(prefix)
	if next >= len(lowLine) {
		return true
	}
	c := lowLine[next]
	return c == '>' || c == '/' || c == ' ' || c == '\t'
}

func matchSvelteCloseTag(lowLine string, i int, prefix string) (int, bool) {
	if !strings.HasPrefix(lowLine[i:], prefix) {
		return 0, false
	}
	j := i + len(prefix)
	for j < len(lowLine) && (lowLine[j] == ' ' || lowLine[j] == '\t') {
		j++
	}
	if j < len(lowLine) && lowLine[j] == '>' {
		return j + 1, true
	}
	return 0, false
}
