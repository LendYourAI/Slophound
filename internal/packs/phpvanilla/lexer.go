package phpvanilla

import (
	"strings"
)

// TokenKind identifies lexical token categories produced by the pure-Go PHP lexer.
type TokenKind int

const (
	TokInlineHTML TokenKind = iota
	TokOpenTag
	TokOpenTagWithEcho
	TokCloseTag
	TokWhitespace
	TokComment
	TokDocComment
	TokAttribute
	TokConstantString
	TokQuote
	TokEncapsedWhitespace
	TokStartHeredoc
	TokEndHeredoc
	TokCurlyOpen
	TokDollarOpenCurly
	TokBacktick
	TokVariable
	TokNumber
	TokIdent
	TokNameQualified
	TokNameFullyQualified
	TokNameRelative

	// Keywords
	TokDeclare
	TokClass
	TokFinal
	TokReadonly
	TokAbstract
	TokInterface
	TokTrait
	TokEnum
	TokFunction
	TokConst
	TokNew
	TokUse
	TokNamespace
	TokAs
	TokEval
	TokEmpty
	TokEcho
	TokPrint
	TokPrivate
	TokProtected
	TokPublic
	TokStatic

	// Operators and punctuation
	TokObjectOperator
	TokNullsafeObjectOperator
	TokDoubleColon
	TokIsEqual
	TokIsNotEqual
	TokConcatEqual
	TokPunct
)

// Token represents a single PHP lexical token with its 1-based start line.
type Token struct {
	Kind TokenKind
	Text string
	Line int
}

// StringLiteral holds an extracted PHP string literal with interpolation metadata.
type StringLiteral struct {
	Text             string
	Line             int
	HasInterpolation bool
}

// NamespaceRef represents an imported or inline namespace reference in PHP code.
type NamespaceRef struct {
	FQN  string
	Line int
}

var keywordMap = map[string]TokenKind{
	"declare":    TokDeclare,
	"class":      TokClass,
	"final":      TokFinal,
	"readonly":   TokReadonly,
	"abstract":   TokAbstract,
	"interface":  TokInterface,
	"trait":      TokTrait,
	"enum":       TokEnum,
	"function":   TokFunction,
	"const":      TokConst,
	"new":        TokNew,
	"use":        TokUse,
	"namespace":  TokNamespace,
	"as":         TokAs,
	"eval":       TokEval,
	"empty":      TokEmpty,
	"echo":       TokEcho,
	"print":      TokPrint,
	"private":    TokPrivate,
	"protected":  TokProtected,
	"public":     TokPublic,
	"static":     TokStatic,
}

type lexMode int

const (
	modeHTML lexMode = iota
	modePHP
	modeDoubleQuote
	modeHeredoc
)

type lexerFrame struct {
	mode       lexMode
	braceDepth int
	heredocEnd string
}

// Tokenize lexes PHP source into tokens without executing PHP.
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
func IsIgnorable(tok Token) bool {
	return tok.Kind == TokWhitespace || tok.Kind == TokComment || tok.Kind == TokDocComment
}

// PrevSignificantIndex returns the index of the previous non-whitespace, non-comment token, or -1.
func PrevSignificantIndex(tokens []Token, index int) int {
	for i := index - 1; i >= 0; i-- {
		if !IsIgnorable(tokens[i]) {
			return i
		}
	}
	return -1
}

// NextSignificantIndex returns the index of the next non-whitespace, non-comment token, or -1.
func NextSignificantIndex(tokens []Token, index int) int {
	for i := index + 1; i < len(tokens); i++ {
		if !IsIgnorable(tokens[i]) {
			return i
		}
	}
	return -1
}

// IsMethodOrDeclarationName returns true when token at index is preceded by ->, ?->, ::, function, const, class, interface, trait, or enum.
func IsMethodOrDeclarationName(tokens []Token, index int) bool {
	prevIdx := PrevSignificantIndex(tokens, index)
	if prevIdx < 0 {
		return false
	}
	switch tokens[prevIdx].Kind {
	case TokObjectOperator, TokNullsafeObjectOperator, TokDoubleColon,
		TokFunction, TokConst, TokClass, TokInterface, TokTrait, TokEnum:
		return true
	}
	return false
}

// ExtractCallArguments parses comma-separated argument token slices from a "(" token at openParenIndex.
func ExtractCallArguments(tokens []Token, openParenIndex int) (args [][]Token, closeIndex int, ok bool) {
	if openParenIndex < 0 || openParenIndex >= len(tokens) || tokens[openParenIndex].Text != "(" {
		return nil, -1, false
	}

	depth := 0
	var current []Token

	for i := openParenIndex; i < len(tokens); i++ {
		tok := tokens[i]
		if i == openParenIndex {
			depth = 1
			continue
		}

		if tok.Text == "(" || tok.Text == "[" || tok.Text == "{" || tok.Kind == TokCurlyOpen || tok.Kind == TokDollarOpenCurly {
			depth++
			current = append(current, tok)
			continue
		}

		if tok.Text == ")" || tok.Text == "]" || tok.Text == "}" {
			depth--
			if depth == 0 {
				if len(current) > 0 {
					args = append(args, current)
				}
				return args, i, true
			}
			current = append(current, tok)
			continue
		}

		if tok.Text == "," && depth == 1 {
			args = append(args, current)
			current = nil
			continue
		}

		if !IsIgnorable(tok) {
			current = append(current, tok)
		}
	}

	return nil, -1, false
}

// UnquoteString strips matching outer single or double quotes from a constant string token.
func UnquoteString(lit string) string {
	if len(lit) >= 2 {
		first := lit[0]
		last := lit[len(lit)-1]
		if (first == '\'' && last == '\'') || (first == '"' && last == '"') {
			return lit[1 : len(lit)-1]
		}
	}
	return lit
}

// ExtractStringLiterals returns constant and interpolated string literals (replacing interpolated expressions with ' __VAR__ ').
func ExtractStringLiterals(tokens []Token) []StringLiteral {
	var literals []StringLiteral
	count := len(tokens)

	for i := 0; i < count; i++ {
		tok := tokens[i]
		if tok.Kind == TokConstantString {
			literals = append(literals, StringLiteral{
				Text:             UnquoteString(tok.Text),
				Line:             tok.Line,
				HasInterpolation: false,
			})
			continue
		}

		if tok.Kind == TokQuote || tok.Kind == TokStartHeredoc {
			isHeredoc := tok.Kind == TokStartHeredoc
			var buf strings.Builder
			hasInterpolation := false
			startLine := tok.Line
			interpBraceDepth := 0

			for j := i + 1; j < count; j++ {
				inner := tokens[j]
				if interpBraceDepth == 0 {
					if !isHeredoc && inner.Kind == TokQuote {
						i = j
						break
					}
					if isHeredoc && inner.Kind == TokEndHeredoc {
						i = j
						break
					}
				}

				if inner.Kind == TokCurlyOpen || inner.Kind == TokDollarOpenCurly {
					hasInterpolation = true
					if interpBraceDepth == 0 {
						buf.WriteString(" __VAR__ ")
					}
					interpBraceDepth++
					continue
				}

				if interpBraceDepth > 0 {
					if inner.Text == "{" {
						interpBraceDepth++
					} else if inner.Text == "}" {
						interpBraceDepth--
					}
					continue
				}

				if inner.Kind == TokVariable {
					hasInterpolation = true
					buf.WriteString(" __VAR__ ")
					if j+1 < count && tokens[j+1].Kind == TokObjectOperator {
						j += 2
					} else if j+1 < count && tokens[j+1].Text == "[" {
						bracketDepth := 1
						j++
						for j+1 < count && bracketDepth > 0 {
							j++
							if tokens[j].Text == "[" {
								bracketDepth++
							} else if tokens[j].Text == "]" {
								bracketDepth--
							}
						}
					}
					continue
				}

				if inner.Kind == TokEncapsedWhitespace {
					buf.WriteString(inner.Text)
				}
			}

			literals = append(literals, StringLiteral{
				Text:             buf.String(),
				Line:             startLine,
				HasInterpolation: hasInterpolation,
			})
		}
	}

	return literals
}

// GlobalFunctionName returns lowercase unqualified function name for TokIdent or single-segment \fn.
func GlobalFunctionName(tok Token) string {
	if tok.Kind == TokIdent {
		return strings.ToLower(tok.Text)
	}
	if tok.Kind == TokNameFullyQualified {
		trimmed := strings.TrimLeft(tok.Text, "\\")
		if !strings.Contains(trimmed, "\\") {
			return strings.ToLower(trimmed)
		}
	}
	return ""
}

// ExtractNamespaceReferences collects imported and inline namespace FQNs (excluding comments, strings, and namespace declarations).
func ExtractNamespaceReferences(tokens []Token) []NamespaceRef {
	var refs []NamespaceRef
	count := len(tokens)

	for i := 0; i < count; i++ {
		tok := tokens[i]
		if IsIgnorable(tok) {
			continue
		}

		// Skip namespace declaration: namespace App\Foo;
		if tok.Kind == TokNamespace {
			next := NextSignificantIndex(tokens, i)
			if next >= 0 && tokens[next].Text != "\\" {
				for i < count && tokens[i].Text != ";" && tokens[i].Text != "{" {
					i++
				}
				continue
			}
		}

		// Parse use statements (single, aliased, and grouped use Prefix\{A, B};), ignoring closure use ($x).
		if tok.Kind == TokUse {
			prev := PrevSignificantIndex(tokens, i)
			if prev >= 0 && tokens[prev].Text == ")" {
				continue
			}
			i = parseUseStatement(tokens, i+1, &refs)
			continue
		}

		if tok.Kind == TokNameQualified || tok.Kind == TokNameFullyQualified {
			refs = append(refs, NamespaceRef{
				FQN:  strings.TrimLeft(tok.Text, "\\"),
				Line: tok.Line,
			})
		}
	}

	return refs
}

func parseUseStatement(tokens []Token, startIndex int, refs *[]NamespaceRef) int {
	count := len(tokens)
	i := startIndex

	for i < count && IsIgnorable(tokens[i]) {
		i++
	}
	if i < count && (tokens[i].Kind == TokFunction || tokens[i].Kind == TokConst) {
		i++
	}

	var currentName strings.Builder
	currentLine := tokens[startIndex-1].Line
	groupPrefix := ""
	hasGroupPrefix := false

	flushName := func() {
		name := currentName.String()
		if name == "" {
			return
		}
		full := strings.TrimLeft(name, "\\")
		if hasGroupPrefix {
			full = groupPrefix + full
		}
		*refs = append(*refs, NamespaceRef{
			FQN:  strings.TrimLeft(full, "\\"),
			Line: currentLine,
		})
		currentName.Reset()
	}

	for ; i < count; i++ {
		tok := tokens[i]
		if IsIgnorable(tok) {
			continue
		}
		if tok.Text == ";" {
			flushName()
			return i
		}
		if tok.Text == "{" {
			groupPrefix = strings.Trim(strings.TrimLeft(currentName.String(), "\\"), "\\") + "\\"
			hasGroupPrefix = true
			currentName.Reset()
			continue
		}
		if tok.Text == "}" {
			flushName()
			groupPrefix = ""
			hasGroupPrefix = false
			continue
		}
		if tok.Text == "," {
			flushName()
			continue
		}
		if tok.Kind == TokAs {
			next := NextSignificantIndex(tokens, i)
			if next >= 0 {
				i = next
			}
			continue
		}
		if tok.Kind == TokFunction || tok.Kind == TokConst {
			continue
		}
		if currentName.Len() == 0 {
			currentLine = tok.Line
		}
		currentName.WriteString(tok.Text)
	}

	return i
}
