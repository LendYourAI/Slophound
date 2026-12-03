package phpvanilla

import "strings"

func lexSimpleStringVar(src string, pos int, line int, tokens *[]Token) int {
	n := len(src)
	start := pos
	pos++ // skip '$'
	for pos < n && isIdentCont(src[pos]) {
		pos++
	}
	*tokens = append(*tokens, Token{Kind: TokVariable, Text: src[start:pos], Line: line})

	if pos+2 <= n && src[pos:pos+2] == "->" && pos+2 < n && isIdentStart(src[pos+2]) {
		*tokens = append(*tokens, Token{Kind: TokObjectOperator, Text: "->", Line: line})
		pos += 2
		pStart := pos
		for pos < n && isIdentCont(src[pos]) {
			pos++
		}
		*tokens = append(*tokens, Token{Kind: TokIdent, Text: src[pStart:pos], Line: line})
		return pos
	}
	if pos < n && src[pos] == '[' {
		*tokens = append(*tokens, Token{Kind: TokPunct, Text: "[", Line: line})
		pos++
		bStart := pos
		for pos < n && src[pos] != ']' && src[pos] != '\n' && src[pos] != '"' {
			pos++
		}
		if pos > bStart {
			*tokens = append(*tokens, Token{Kind: TokIdent, Text: src[bStart:pos], Line: line})
		}
		if pos < n && src[pos] == ']' {
			*tokens = append(*tokens, Token{Kind: TokPunct, Text: "]", Line: line})
			pos++
		}
	}
	return pos
}

func findNextPHPTag(src string, from int) int {
	n := len(src)
	for i := from; i < n-1; i++ {
		if src[i] == '<' && src[i+1] == '?' {
			if i+2 < n && src[i+2] == '=' {
				return i
			}
			if i+5 <= n && strings.EqualFold(src[i:i+5], "<?php") {
				if i+5 == n || isWhitespace(src[i+5]) {
					return i
				}
			}
		}
	}
	return -1
}

// scanSimpleDoubleQuoted returns the closing quote index and whether any interpolation exists.
func scanSimpleDoubleQuoted(src string, start int) (int, bool) {
	n := len(src)
	pos := start + 1
	for pos < n {
		ch := src[pos]
		if ch == '\\' && pos+1 < n {
			pos += 2
			continue
		}
		if ch == '"' {
			return pos + 1, false
		}
		if ch == '{' && pos+1 < n && src[pos+1] == '$' {
			return 0, true
		}
		if ch == '$' && pos+1 < n {
			nxt := src[pos+1]
			if nxt == '{' || isIdentStart(nxt) {
				return 0, true
			}
		}
		pos++
	}
	return n, false
}

type heredocHeader struct {
	label     string
	isNowdoc  bool
	headerEnd int
}

func tryParseHeredocHeader(src string, start int) (heredocHeader, bool) {
	n := len(src)
	pos := start + 3 // after <<<
	for pos < n && (src[pos] == ' ' || src[pos] == '\t') {
		pos++
	}
	if pos >= n {
		return heredocHeader{}, false
	}
	var quote byte
	if src[pos] == '\'' || src[pos] == '"' {
		quote = src[pos]
		pos++
	}
	if pos >= n || !isIdentStart(src[pos]) {
		return heredocHeader{}, false
	}
	labelStart := pos
	pos = scanIdent(src, pos)
	label := src[labelStart:pos]
	if quote != 0 {
		if pos >= n || src[pos] != quote {
			return heredocHeader{}, false
		}
		pos++
	}
	// Must be followed by \r?\n
	if pos < n && src[pos] == '\r' {
		pos++
	}
	if pos >= n || src[pos] != '\n' {
		return heredocHeader{}, false
	}
	pos++
	return heredocHeader{
		label:     label,
		isNowdoc:  quote == '\'',
		headerEnd: pos,
	}, true
}

func isAtLineStart(src string, pos int) bool {
	return pos == 0 || src[pos-1] == '\n'
}

func matchHeredocEndLine(src string, pos int, label string) (int, bool) {
	n := len(src)
	p := pos
	for p < n && (src[p] == ' ' || src[p] == '\t') {
		p++
	}
	if p+len(label) > n || src[p:p+len(label)] != label {
		return 0, false
	}
	after := p + len(label)
	if after < n && isIdentCont(src[after]) {
		return 0, false
	}
	return after, true
}

func scanNumber(src string, pos int) int {
	n := len(src)
	for pos < n {
		c := src[pos]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') ||
			c == 'x' || c == 'X' || c == 'b' || c == 'B' || c == 'o' || c == 'O' ||
			c == '.' || c == '_' {
			pos++
			continue
		}
		if (c == '+' || c == '-') && pos > 0 && (src[pos-1] == 'e' || src[pos-1] == 'E') {
			pos++
			continue
		}
		break
	}
	return pos
}

func scanIdent(src string, pos int) int {
	n := len(src)
	for pos < n && isIdentCont(src[pos]) {
		pos++
	}
	return pos
}

func scanQualifiedTail(src string, pos int) int {
	n := len(src)
	pos = scanIdent(src, pos)
	for pos < n && src[pos] == '\\' && pos+1 < n && isIdentStart(src[pos+1]) {
		pos = scanIdent(src, pos+1)
	}
	return pos
}

func isWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c >= 0x80
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// IsIgnorable reports whether tok is whitespace or a comment.
