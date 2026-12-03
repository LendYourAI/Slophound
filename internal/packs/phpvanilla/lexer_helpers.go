package phpvanilla

import "strings"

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
