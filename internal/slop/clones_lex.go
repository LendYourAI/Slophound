package slop

import (
	"path"
	"strings"
	"unicode"
)

type funcLang uint8

const (
	langNone funcLang = iota
	langGo
	langTSJS
	langPython
	langRust
	langPHP
)

func isNonProdCodePath(norm string) bool {
	if isTestdataPath(norm) || isFixturesPath(norm) || isDocsPath(norm) || isNonProdPathForStub(norm) {
		return true
	}
	base := path.Base(norm)
	lowBase := strings.ToLower(base)
	if strings.HasSuffix(base, "Test.php") ||
		strings.HasSuffix(lowBase, "_test.php") ||
		strings.HasSuffix(lowBase, ".test.php") ||
		strings.HasSuffix(lowBase, "_test.rs") ||
		strings.HasSuffix(lowBase, ".test.mjs") ||
		strings.HasSuffix(lowBase, ".spec.mjs") ||
		strings.HasSuffix(lowBase, ".test.cjs") ||
		strings.HasSuffix(lowBase, ".spec.cjs") ||
		strings.HasSuffix(lowBase, ".test.mts") ||
		strings.HasSuffix(lowBase, ".spec.mts") ||
		strings.HasSuffix(lowBase, ".rst") ||
		strings.HasSuffix(lowBase, ".adoc") ||
		strings.HasSuffix(lowBase, ".lock") ||
		lowBase == "go.sum" ||
		lowBase == "package-lock.json" ||
		lowBase == "pnpm-lock.yaml" ||
		lowBase == "yarn.lock" {
		return true
	}
	return false
}

func isDupBlockExemptPath(norm string) bool {
	if isNonProdCodePath(norm) {
		return true
	}
	switch strings.ToLower(path.Ext(norm)) {
	case ".css", ".scss", ".html", ".svg":
		return true
	default:
		return false
	}
}

func isJSXComponentPath(norm string) bool {
	switch strings.ToLower(path.Ext(norm)) {
	case ".tsx", ".jsx", ".svelte":
		return true
	default:
		return false
	}
}

func detectFuncLang(norm string) funcLang {
	switch strings.ToLower(path.Ext(norm)) {
	case ".go":
		return langGo
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".svelte":
		return langTSJS
	case ".py", ".pyw":
		return langPython
	case ".rs":
		return langRust
	case ".php", ".phtml":
		return langPHP
	default:
		return langNone
	}
}

func normalizeDupLine(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if isSingleLineComment(trimmed) || isBraceOrPunctOnly(trimmed) {
		return "", false
	}
	collapsed := strings.Join(strings.Fields(trimmed), " ")
	if collapsed == "" {
		return "", false
	}
	return collapsed, true
}

func isSingleLineComment(trimmed string) bool {
	if strings.HasPrefix(trimmed, "//") {
		return true
	}
	if strings.HasPrefix(trimmed, "#") &&
		!strings.HasPrefix(trimmed, "#[") &&
		!strings.HasPrefix(trimmed, "#include") &&
		!strings.HasPrefix(trimmed, "#define") {
		return true
	}
	if strings.HasPrefix(trimmed, "/*") && strings.HasSuffix(trimmed, "*/") {
		return true
	}
	if strings.HasPrefix(trimmed, "* ") || trimmed == "*" || trimmed == "*/" {
		return true
	}
	if strings.HasPrefix(trimmed, "-- ") || trimmed == "--" {
		return true
	}
	return false
}

func isBraceOrPunctOnly(trimmed string) bool {
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			continue
		}
		switch r {
		case '{', '}', '(', ')', '[', ']', ';', ',':
		default:
			return false
		}
	}
	return true
}

type braceLexState struct {
	inBlockComment     bool
	inBacktick         bool
	templateBraceDepth int
}

// scanBraceLine strips comments and string/char/regex literal contents from line
// while preserving multi-line block comment and backtick literal state.
func (s *braceLexState) scanBraceLine(line string, lang funcLang) string {
	var b strings.Builder
	b.Grow(len(line))

	var quote byte
	escaped := false
	lastSig := byte(0)

	for i := 0; i < len(line); {
		if s.inBlockComment {
			i += s.stepBlockComment(&b, line, i)
			continue
		}
		if s.inBacktick {
			var step int
			step, escaped = s.stepBacktick(&b, line, i, lang, escaped)
			i += step
			continue
		}
		if quote != 0 {
			var step int
			step, quote, escaped = stepQuotedChar(&b, line[i], quote, escaped)
			i += step
			continue
		}

		c := line[i]
		if c == '/' && i+1 < len(line) && line[i+1] == '/' {
			break
		}
		if c == '/' && i+1 < len(line) && line[i+1] == '*' {
			s.inBlockComment = true
			b.WriteString("  ")
			i += 2
			continue
		}
		if lang == langPHP && c == '#' {
			break
		}
		if step, sig, ok := stepLangLiteral(&b, line, i, lang); ok {
			lastSig = sig
			i += step
			continue
		}
		if lang == langTSJS && c == '/' && canStartRegex(lastSig) {
			if endRegex, ok := scanJSRegexEnd(line, i); ok {
				b.WriteString(strings.Repeat(" ", endRegex-i))
				lastSig = '/'
				i = endRegex
				continue
			}
		}
		if c == '`' && (lang == langGo || lang == langTSJS) {
			s.inBacktick = true
			b.WriteByte(' ')
			lastSig = c
			i++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			b.WriteByte(' ')
			lastSig = c
			i++
			continue
		}

		b.WriteByte(c)
		if !unicode.IsSpace(rune(c)) {
			lastSig = c
		}
		i++
	}

	return b.String()
}

func (s *braceLexState) stepBlockComment(b *strings.Builder, line string, i int) int {
	if line[i] == '*' && i+1 < len(line) && line[i+1] == '/' {
		s.inBlockComment = false
		b.WriteString("  ")
		return 2
	}
	b.WriteByte(' ')
	return 1
}

func (s *braceLexState) stepBacktick(b *strings.Builder, line string, i int, lang funcLang, escaped bool) (int, bool) {
	c := line[i]
	if lang == langTSJS {
		if escaped {
			b.WriteByte(' ')
			return 1, false
		}
		if c == '\\' {
			b.WriteByte(' ')
			return 1, true
		}
		if s.templateBraceDepth > 0 {
			if c == '{' {
				s.templateBraceDepth++
			} else if c == '}' {
				s.templateBraceDepth--
			}
			b.WriteByte(' ')
			return 1, false
		}
		if c == '$' && i+1 < len(line) && line[i+1] == '{' {
			s.templateBraceDepth = 1
			b.WriteString("  ")
			return 2, false
		}
	}
	if c == '`' {
		s.inBacktick = false
	}
	b.WriteByte(' ')
	return 1, false
}

func stepQuotedChar(b *strings.Builder, c, quote byte, escaped bool) (int, byte, bool) {
	b.WriteByte(' ')
	if escaped {
		return 1, quote, false
	}
	if c == '\\' {
		return 1, quote, true
	}
	if c == quote {
		return 1, 0, false
	}
	return 1, quote, false
}

func stepLangLiteral(b *strings.Builder, line string, i int, lang funcLang) (step int, sig byte, handled bool) {
	if lang != langRust {
		return 0, 0, false
	}
	if endRaw, _, _, ok := matchRustRawString(line, i); ok {
		b.WriteString(strings.Repeat(" ", endRaw-i))
		return endRaw - i, '"', true
	}
	if line[i] == '\'' {
		if endChar, ok := matchRustCharLiteralEnd(line, i); ok {
			b.WriteString(strings.Repeat(" ", endChar-i))
			return endChar - i, '\'', true
		}
		b.WriteByte('\'')
		return 1, '\'', true
	}
	return 0, 0, false
}

func canStartRegex(prev byte) bool {
	switch prev {
	case 0, '=', '(', '[', ',', ':', '!', '?', '&', '|', ';', '{', '}', '+', '-', '*', '%', '<', '>':
		return true
	default:
		return false
	}
}

func scanJSRegexEnd(line string, start int) (int, bool) {
	inClass := false
	escaped := false
	for i := start + 1; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '[' {
			inClass = true
			continue
		}
		if c == ']' && inClass {
			inClass = false
			continue
		}
		if c == '/' && !inClass {
			j := i + 1
			for j < len(line) && ((line[j] >= 'a' && line[j] <= 'z') || (line[j] >= 'A' && line[j] <= 'Z')) {
				j++
			}
			return j, true
		}
	}
	return 0, false
}

type pyLexState struct {
	tripleQuote string
}

// scanPythonLine strips comments and string contents while tracking multi-line
// triple-quoted strings. startedInTriple reports whether the line began inside one.
func (p *pyLexState) scanPythonLine(line string) (clean string, startedInTriple bool) {
	startedInTriple = p.tripleQuote != ""
	var b strings.Builder
	b.Grow(len(line))

	var quote byte
	escaped := false

	for i := 0; i < len(line); {
		if p.tripleQuote != "" {
			if strings.HasPrefix(line[i:], p.tripleQuote) && !isBackslashEscaped(line, i) {
				p.tripleQuote = ""
				b.WriteString("   ")
				i += 3
				continue
			}
			b.WriteByte(' ')
			i++
			continue
		}

		c := line[i]
		if quote != 0 {
			if escaped {
				escaped = false
				b.WriteByte(' ')
				i++
				continue
			}
			if c == '\\' {
				escaped = true
				b.WriteByte(' ')
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			b.WriteByte(' ')
			i++
			continue
		}

		if c == '#' {
			break
		}
		if i+2 < len(line) && (line[i:i+3] == `"""` || line[i:i+3] == `'''`) {
			p.tripleQuote = line[i : i+3]
			b.WriteString("   ")
			i += 3
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			b.WriteByte(' ')
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), startedInTriple
}

func isBackslashEscaped(s string, pos int) bool {
	count := 0
	for i := pos - 1; i >= 0 && s[i] == '\\'; i-- {
		count++
	}
	return count%2 == 1
}

func pyIndentWidth(line string) int {
	width := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			width++
		case '\t':
			width += 4
		default:
			return width
		}
	}
	return width
}
