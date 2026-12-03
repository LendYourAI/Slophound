package phpvanilla

import "strings"

func Tokenize(src string) []Token {
	var tokens []Token
	n := len(src)
	pos := 0
	line := 1

	stack := []lexerFrame{{mode: modeHTML}}
	top := func() *lexerFrame {
		return &stack[len(stack)-1]
	}
	push := func(f lexerFrame) {
		stack = append(stack, f)
	}
	pop := func() {
		if len(stack) > 1 {
			stack = stack[:len(stack)-1]
		}
	}

	countNewlines := func(s string) int {
		c := 0
		for i := 0; i < len(s); i++ {
			if s[i] == '\n' {
				c++
			}
		}
		return c
	}

	emit := func(kind TokenKind, text string, startLine int) {
		tokens = append(tokens, Token{Kind: kind, Text: text, Line: startLine})
		line += countNewlines(text)
	}

	for pos < n {
		cur := top()
		switch cur.mode {
		case modeHTML:
			nextTag := findNextPHPTag(src, pos)
			if nextTag < 0 {
				emit(TokInlineHTML, src[pos:], line)
				pos = n
				continue
			}
			if nextTag > pos {
				emit(TokInlineHTML, src[pos:nextTag], line)
				pos = nextTag
			}
			if strings.HasPrefix(src[pos:], "<?=") {
				emit(TokOpenTagWithEcho, "<?=", line)
				pos += 3
				push(lexerFrame{mode: modePHP})
			} else {
				// <?php
				emit(TokOpenTag, src[pos:pos+5], line)
				pos += 5
				push(lexerFrame{mode: modePHP})
			}

		case modeDoubleQuote:
			if src[pos] == '"' {
				emit(TokQuote, "\"", line)
				pos++
				pop()
				continue
			}
			start := pos
			startLine := line
			for pos < n {
				ch := src[pos]
				if ch == '"' {
					break
				}
				if ch == '\\' && pos+1 < n {
					pos += 2
					continue
				}
				if ch == '{' && pos+1 < n && src[pos+1] == '$' {
					break
				}
				if ch == '$' && pos+1 < n {
					nxt := src[pos+1]
					if nxt == '{' || isIdentStart(nxt) {
						break
					}
				}
				pos++
			}
			if pos > start {
				emit(TokEncapsedWhitespace, src[start:pos], startLine)
				continue
			}
			// Must be {$..., ${..., or $var.
			if src[pos] == '{' && pos+1 < n && src[pos+1] == '$' {
				emit(TokCurlyOpen, "{", line)
				pos++
				push(lexerFrame{mode: modePHP, braceDepth: 1})
				continue
			}
			if src[pos] == '$' && pos+1 < n && src[pos+1] == '{' {
				emit(TokDollarOpenCurly, "${", line)
				pos += 2
				push(lexerFrame{mode: modePHP, braceDepth: 1})
				continue
			}
			// Simple $var interpolation inside double-quoted string.
			pos = lexSimpleStringVar(src, pos, line, &tokens)

		case modeHeredoc:
			// Check if current position is at line start (or pos itself starts a line) matching heredocEnd.
			if isAtLineStart(src, pos) {
				if endPos, ok := matchHeredocEndLine(src, pos, cur.heredocEnd); ok {
					emit(TokEndHeredoc, src[pos:endPos], line)
					pos = endPos
					pop()
					continue
				}
			}
			start := pos
			startLine := line
			for pos < n {
				if pos > start && isAtLineStart(src, pos) {
					if _, ok := matchHeredocEndLine(src, pos, cur.heredocEnd); ok {
						break
					}
				}
				ch := src[pos]
				if ch == '\\' && pos+1 < n {
					pos += 2
					continue
				}
				if ch == '{' && pos+1 < n && src[pos+1] == '$' {
					break
				}
				if ch == '$' && pos+1 < n {
					nxt := src[pos+1]
					if nxt == '{' || isIdentStart(nxt) {
						break
					}
				}
				pos++
			}
			if pos > start {
				emit(TokEncapsedWhitespace, src[start:pos], startLine)
				continue
			}
			if src[pos] == '{' && pos+1 < n && src[pos+1] == '$' {
				emit(TokCurlyOpen, "{", line)
				pos++
				push(lexerFrame{mode: modePHP, braceDepth: 1})
				continue
			}
			if src[pos] == '$' && pos+1 < n && src[pos+1] == '{' {
				emit(TokDollarOpenCurly, "${", line)
				pos += 2
				push(lexerFrame{mode: modePHP, braceDepth: 1})
				continue
			}
			pos = lexSimpleStringVar(src, pos, line, &tokens)

		case modePHP:
			ch := src[pos]

			// Whitespace
			if isWhitespace(ch) {
				start := pos
				for pos < n && isWhitespace(src[pos]) {
					pos++
				}
				emit(TokWhitespace, src[start:pos], line)
				continue
			}

			// Close tag ?>
			if ch == '?' && pos+1 < n && src[pos+1] == '>' {
				emit(TokCloseTag, "?>", line)
				pos += 2
				pop()
				continue
			}

			// Line comments // or # (not #[)
			if (ch == '/' && pos+1 < n && src[pos+1] == '/') || (ch == '#' && (pos+1 >= n || src[pos+1] != '[')) {
				start := pos
				for pos < n && src[pos] != '\n' {
					if src[pos] == '?' && pos+1 < n && src[pos+1] == '>' {
						break
					}
					pos++
				}
				emit(TokComment, src[start:pos], line)
				continue
			}

			// PHP 8 attribute #[
			if ch == '#' && pos+1 < n && src[pos+1] == '[' {
				emit(TokAttribute, "#[", line)
				pos += 2
				continue
			}

			// Block / doc comment /* ... */
			if ch == '/' && pos+1 < n && src[pos+1] == '*' {
				start := pos
				startLine := line
				pos += 2
				isDoc := pos < n && src[pos] == '*' && (pos+1 >= n || src[pos+1] != '/')
				for pos < n {
					if src[pos] == '*' && pos+1 < n && src[pos+1] == '/' {
						pos += 2
						break
					}
					pos++
				}
				if isDoc {
					emit(TokDocComment, src[start:pos], startLine)
				} else {
					emit(TokComment, src[start:pos], startLine)
				}
				continue
			}

			// Single-quoted string
			if ch == '\'' {
				start := pos
				startLine := line
				pos++
				for pos < n {
					if src[pos] == '\\' && pos+1 < n {
						pos += 2
						continue
					}
					if src[pos] == '\'' {
						pos++
						break
					}
					pos++
				}
				emit(TokConstantString, src[start:pos], startLine)
				continue
			}

			// Double-quoted string
			if ch == '"' {
				if endPos, hasInterp := scanSimpleDoubleQuoted(src, pos); !hasInterp {
					emit(TokConstantString, src[pos:endPos], line)
					pos = endPos
				} else {
					emit(TokQuote, "\"", line)
					pos++
					push(lexerFrame{mode: modeDoubleQuote})
				}
				continue
			}

			// Heredoc / Nowdoc <<<
			if ch == '<' && pos+2 < n && src[pos+1] == '<' && src[pos+2] == '<' {
				if hd, ok := tryParseHeredocHeader(src, pos); ok {
					emit(TokStartHeredoc, src[pos:hd.headerEnd], line)
					pos = hd.headerEnd
					if hd.isNowdoc {
						// Nowdoc has zero interpolation: consume until closing tag.
						bodyStart := pos
						bodyStartLine := line
						for pos < n {
							if isAtLineStart(src, pos) {
								if endPos, matched := matchHeredocEndLine(src, pos, hd.label); matched {
									if pos > bodyStart {
										emit(TokEncapsedWhitespace, src[bodyStart:pos], bodyStartLine)
									}
									emit(TokEndHeredoc, src[pos:endPos], line)
									pos = endPos
									goto heredocDone
								}
							}
							pos++
						}
						if pos > bodyStart {
							emit(TokEncapsedWhitespace, src[bodyStart:pos], bodyStartLine)
						}
					heredocDone:
						continue
					}
					push(lexerFrame{mode: modeHeredoc, heredocEnd: hd.label})
					continue
				}
			}

			// Backtick shell execution
			if ch == '`' {
				emit(TokBacktick, "`", line)
				pos++
				start := pos
				startLine := line
				for pos < n {
					if src[pos] == '\\' && pos+1 < n {
						pos += 2
						continue
					}
					if src[pos] == '`' {
						if pos > start {
							emit(TokEncapsedWhitespace, src[start:pos], startLine)
						}
						emit(TokBacktick, "`", line)
						pos++
						goto backtickDone
					}
					pos++
				}
				if pos > start {
					emit(TokEncapsedWhitespace, src[start:pos], startLine)
				}
			backtickDone:
				continue
			}

			// Brace tracking for interpolation frames
			if ch == '{' {
				if cur.braceDepth > 0 {
					cur.braceDepth++
				}
				emit(TokPunct, "{", line)
				pos++
				continue
			}
			if ch == '}' {
				if cur.braceDepth > 0 {
					cur.braceDepth--
					emit(TokPunct, "}", line)
					pos++
					if cur.braceDepth == 0 {
						pop()
					}
					continue
				}
				emit(TokPunct, "}", line)
				pos++
				continue
			}

			// Variable $ident
			if ch == '$' && pos+1 < n && isIdentStart(src[pos+1]) {
				start := pos
				pos++
				for pos < n && isIdentCont(src[pos]) {
					pos++
				}
				emit(TokVariable, src[start:pos], line)
				continue
			}

			// Number literal
			if (ch >= '0' && ch <= '9') || (ch == '.' && pos+1 < n && src[pos+1] >= '0' && src[pos+1] <= '9') {
				start := pos
				pos = scanNumber(src, pos)
				emit(TokNumber, src[start:pos], line)
				continue
			}

			// Leading backslash: fully qualified name \Foo or \Foo\Bar
			if ch == '\\' && pos+1 < n && isIdentStart(src[pos+1]) {
				start := pos
				pos = scanQualifiedTail(src, pos+1)
				emit(TokNameFullyQualified, src[start:pos], line)
				continue
			}

			// Identifier, keyword, or qualified/relative name
			if isIdentStart(ch) {
				start := pos
				pos = scanIdent(src, pos)
				first := src[start:pos]

				// Check for qualified name Ident\Ident...
				if pos < n && src[pos] == '\\' && pos+1 < n && isIdentStart(src[pos+1]) {
					pos = scanQualifiedTail(src, pos+1)
					full := src[start:pos]
					if strings.EqualFold(first, "namespace") {
						emit(TokNameRelative, full, line)
					} else {
						emit(TokNameQualified, full, line)
					}
					continue
				}

				if kw, ok := keywordMap[strings.ToLower(first)]; ok {
					emit(kw, first, line)
				} else {
					emit(TokIdent, first, line)
				}
				continue
			}

			// Multi-character operators
			if pos+3 <= n {
				tri := src[pos : pos+3]
				switch tri {
				case "?->":
					emit(TokNullsafeObjectOperator, tri, line)
					pos += 3
					continue
				case "===", "!==", "<=>", "...", "<<=", ">>=", "**=":
					emit(TokPunct, tri, line)
					pos += 3
					continue
				}
			}
			if pos+2 <= n {
				duo := src[pos : pos+2]
				switch duo {
				case "->":
					emit(TokObjectOperator, duo, line)
					pos += 2
					continue
				case "::":
					emit(TokDoubleColon, duo, line)
					pos += 2
					continue
				case "==":
					emit(TokIsEqual, duo, line)
					pos += 2
					continue
				case "!=", "<>":
					emit(TokIsNotEqual, duo, line)
					pos += 2
					continue
				case ".=":
					emit(TokConcatEqual, duo, line)
					pos += 2
					continue
				case "=>", "??", "<=", ">=", "<<", ">>", "**", "++", "--", "&&", "||", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=":
					emit(TokPunct, duo, line)
					pos += 2
					continue
				}
			}

			emit(TokPunct, src[pos:pos+1], line)
			pos++
		}
	}

	return tokens
}

// lexSimpleStringVar parses $var and optional simple ->prop or [key] directly attached inside string interpolation.
