package slop

import (
	"path"
	"strings"
	"unicode"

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

type svelteScriptLex struct {
	inBlockComment bool
	quote          byte
	escaped        bool
	templateStack  []int
}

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
	var jsLex svelteScriptLex
	blockID := blockOffset

	for idx, raw := range rawLines {
		line := strings.TrimRight(raw, "\r")
		startedInScript := state == svelteScriptBody
		var buf strings.Builder
		inLineComment := false
		lastSig := byte(0)
		lastCodePos := -1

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
						jsLex = svelteScriptLex{}
						state = svelteScriptBody
					} else {
						state = svelteStyleBody
					}
					i++
					continue
				}
				i++
			case svelteScriptBody:
				step, closed := jsLex.stepScriptChar(line, i, &buf, &inLineComment, &lastSig, &lastCodePos)
				i += step
				if closed {
					jsLex = svelteScriptLex{}
					state = svelteTop
				}
			case svelteStyleBody:
				if endIdx, ok := matchSvelteCloseTag(line, i, "</style"); ok {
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
				if matchSvelteOpenTag(line, i, "<script") {
					state = svelteScriptTag
					tagQuote = 0
					i += len("<script")
					continue
				}
				if matchSvelteOpenTag(line, i, "<style") {
					state = svelteStyleTag
					tagQuote = 0
					i += len("<style")
					continue
				}
				i++
			}
		}

		if state == svelteScriptBody {
			if jsLex.quote != 0 && !jsLex.escaped {
				jsLex.quote = 0
			}
			jsLex.escaped = false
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

func (l *svelteScriptLex) stepScriptChar(line string, i int, buf *strings.Builder, inLineComment *bool, lastSig *byte, lastCodePos *int) (step int, closed bool) {
	c := line[i]
	if *inLineComment {
		buf.WriteByte(c)
		return 1, false
	}
	if l.inBlockComment {
		if c == '*' && i+1 < len(line) && line[i+1] == '/' {
			l.inBlockComment = false
			buf.WriteString("*/")
			return 2, false
		}
		buf.WriteByte(c)
		return 1, false
	}
	if l.quote != 0 {
		buf.WriteByte(c)
		if l.escaped {
			l.escaped = false
			return 1, false
		}
		if c == '\\' {
			l.escaped = true
			return 1, false
		}
		if c == l.quote {
			l.quote = 0
		}
		return 1, false
	}
	if len(l.templateStack) > 0 && l.templateStack[len(l.templateStack)-1] == 0 {
		buf.WriteByte(c)
		if l.escaped {
			l.escaped = false
			return 1, false
		}
		if c == '\\' {
			l.escaped = true
			return 1, false
		}
		if c == '$' && i+1 < len(line) && line[i+1] == '{' {
			l.templateStack[len(l.templateStack)-1] = 1
			buf.WriteByte('{')
			*lastSig = '{'
			*lastCodePos = i + 1
			return 2, false
		}
		if c == '`' {
			l.templateStack = l.templateStack[:len(l.templateStack)-1]
			*lastSig = '`'
			*lastCodePos = i
		}
		return 1, false
	}

	if endIdx, ok := matchSvelteCloseTag(line, i, "</script"); ok {
		return endIdx - i, true
	}
	if c == '/' && i+1 < len(line) && line[i+1] == '/' {
		*inLineComment = true
		buf.WriteString("//")
		return 2, false
	}
	if c == '/' && i+1 < len(line) && line[i+1] == '*' {
		l.inBlockComment = true
		buf.WriteString("/*")
		return 2, false
	}
	if c == '/' && (canStartRegex(*lastSig) || endsWithRegexKeyword(line, *lastCodePos)) {
		if endRegex, ok := scanJSRegexEnd(line, i); ok {
			buf.WriteString(line[i:endRegex])
			*lastSig = '/'
			*lastCodePos = endRegex - 1
			return endRegex - i, false
		}
	}
	if c == '\'' || c == '"' {
		l.quote = c
		l.escaped = false
		buf.WriteByte(c)
		*lastSig = c
		*lastCodePos = i
		return 1, false
	}
	if c == '`' {
		l.templateStack = append(l.templateStack, 0)
		l.escaped = false
		buf.WriteByte(c)
		*lastSig = c
		*lastCodePos = i
		return 1, false
	}
	if len(l.templateStack) > 0 && l.templateStack[len(l.templateStack)-1] > 0 {
		if c == '{' {
			l.templateStack[len(l.templateStack)-1]++
		} else if c == '}' {
			l.templateStack[len(l.templateStack)-1]--
			if l.templateStack[len(l.templateStack)-1] == 0 {
				buf.WriteByte(c)
				*lastSig = c
				*lastCodePos = i
				return 1, false
			}
		}
	}

	buf.WriteByte(c)
	if !unicode.IsSpace(rune(c)) {
		*lastSig = c
		*lastCodePos = i
	}
	return 1, false
}

func endsWithRegexKeyword(line string, lastCodePos int) bool {
	if lastCodePos < 0 || lastCodePos >= len(line) {
		return false
	}
	end := lastCodePos + 1
	start := lastCodePos
	for start >= 0 && isIdentChar(line[start]) {
		start--
	}
	word := line[start+1 : end]
	switch word {
	case "return", "throw", "case", "else", "do", "typeof", "void", "delete", "await", "yield", "in", "of", "new":
		return true
	default:
		return false
	}
}

func hasASCIIFoldPrefix(line string, idx int, lowerPrefix string) bool {
	if idx+len(lowerPrefix) > len(line) {
		return false
	}
	for k := 0; k < len(lowerPrefix); k++ {
		b := line[idx+k]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if b != lowerPrefix[k] {
			return false
		}
	}
	return true
}

func matchSvelteOpenTag(line string, i int, lowerPrefix string) bool {
	if !hasASCIIFoldPrefix(line, i, lowerPrefix) {
		return false
	}
	next := i + len(lowerPrefix)
	if next >= len(line) {
		return true
	}
	c := line[next]
	return c == '>' || c == '/' || c == ' ' || c == '\t'
}

func matchSvelteCloseTag(line string, i int, lowerPrefix string) (int, bool) {
	if !hasASCIIFoldPrefix(line, i, lowerPrefix) {
		return 0, false
	}
	j := i + len(lowerPrefix)
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j < len(line) && line[j] == '>' {
		return j + 1, true
	}
	return 0, false
}
