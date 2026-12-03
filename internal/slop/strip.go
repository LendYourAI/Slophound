package slop

import (
	"strings"
	"unicode/utf8"
)

// StripQuotedLiterals replaces the interior of "...", '...', and `...` literals
// with spaces while preserving quotes and surrounding syntax.
func StripQuotedLiterals(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	var quote byte
	escaped := false

	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if quote != '`' && escaped {
				escaped = false
				b.WriteByte(' ')
				continue
			}
			if quote != '`' && c == '\\' {
				escaped = true
				b.WriteByte(' ')
				continue
			}
			if c == quote {
				quote = 0
				b.WriteByte(c)
				continue
			}
			b.WriteByte(' ')
			continue
		}

		if c == '"' || c == '\'' || c == '`' {
			quote = c
			b.WriteByte(c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// StripSlashSlashComments removes // comments outside quoted strings.
func StripSlashSlashComments(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if quote != '`' && escaped {
				escaped = false
				continue
			}
			if quote != '`' && c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		if c == '/' && i+1 < len(line) && line[i+1] == '/' {
			return line[:i]
		}
	}
	return line
}

// StripHashComments removes # comments outside quoted strings (ignoring Rust #[...]).
func StripHashComments(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if quote != '`' && escaped {
				escaped = false
				continue
			}
			if quote != '`' && c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		if c == '#' {
			if i+1 < len(line) && line[i+1] == '[' {
				continue
			}
			return line[:i]
		}
	}
	return line
}

// StripLineComments removes both // and # comments outside quoted strings.
func StripLineComments(line string) string {
	return StripHashComments(StripSlashSlashComments(line))
}

// StripRustLiterals replaces Rust string ("...", r#"..."#) and valid char ('x', '\n')
// literals with spaces while leaving Rust lifetime annotations ('a, 'static, '_) intact.
func StripRustLiterals(line string) string {
	return scanRustLine(line, true, false)
}

// StripRustSlashComments removes // comments outside Rust string/char literals
// without misinterpreting Rust lifetime annotations ('a, 'static, '_) as open quotes.
func StripRustSlashComments(line string) string {
	return scanRustLine(line, false, true)
}

func scanRustLine(line string, stripStrings bool, stripComments bool) string {
	var b strings.Builder
	b.Grow(len(line))

	for i := 0; i < len(line); {
		c := line[i]

		if stripComments && c == '/' && i+1 < len(line) && line[i+1] == '/' {
			return b.String()
		}

		// Raw string literal: r"...", r#"..."#, br#"..."#, cr#"..."#.
		if endRaw, startContent, endContent, ok := matchRustRawString(line, i); ok {
			if stripStrings {
				b.WriteString(line[i:startContent])
				b.WriteString(strings.Repeat(" ", endContent-startContent))
				b.WriteString(line[endContent:endRaw])
			} else {
				b.WriteString(line[i:endRaw])
			}
			i = endRaw
			continue
		}

		// Standard double-quoted string literal "...".
		if c == '"' {
			end := scanDoubleQuotedEnd(line, i)
			if stripStrings {
				b.WriteByte('"')
				if end > i+1 && line[end-1] == '"' {
					b.WriteString(strings.Repeat(" ", end-i-2))
					b.WriteByte('"')
				} else {
					b.WriteString(strings.Repeat(" ", end-i-1))
				}
			} else {
				b.WriteString(line[i:end])
			}
			i = end
			continue
		}

		// Single quote: only treat as a char literal if it closes as a valid Rust char literal.
		// Otherwise it is a lifetime ('a, 'static, '_) or label and must remain untouched.
		if c == '\'' {
			if endChar, ok := matchRustCharLiteralEnd(line, i); ok {
				if stripStrings {
					b.WriteByte('\'')
					b.WriteString(strings.Repeat(" ", endChar-i-2))
					b.WriteByte('\'')
				} else {
					b.WriteString(line[i:endChar])
				}
				i = endChar
				continue
			}
		}

		b.WriteByte(c)
		i++
	}

	return b.String()
}

func scanDoubleQuotedEnd(line string, start int) int {
	escaped := false
	for i := start + 1; i < len(line); i++ {
		if escaped {
			escaped = false
			continue
		}
		if line[i] == '\\' {
			escaped = true
			continue
		}
		if line[i] == '"' {
			return i + 1
		}
	}
	return len(line)
}

func matchRustRawString(line string, i int) (endIdx, contentStart, contentEnd int, ok bool) {
	rPos := i
	switch line[i] {
	case 'r':
	case 'b', 'c':
		if i+1 >= len(line) || line[i+1] != 'r' {
			return 0, 0, 0, false
		}
		rPos = i + 1
	default:
		return 0, 0, 0, false
	}

	if i > 0 && isIdentChar(line[i-1]) {
		return 0, 0, 0, false
	}

	hashes := 0
	p := rPos + 1
	for p < len(line) && line[p] == '#' {
		hashes++
		p++
	}
	if p >= len(line) || line[p] != '"' {
		return 0, 0, 0, false
	}

	contentStart = p + 1
	closing := `"` + strings.Repeat("#", hashes)
	if idx := strings.Index(line[contentStart:], closing); idx >= 0 {
		contentEnd = contentStart + idx
		return contentEnd + len(closing), contentStart, contentEnd, true
	}
	return len(line), contentStart, len(line), true
}

func matchRustCharLiteralEnd(line string, i int) (int, bool) {
	if i+2 >= len(line) {
		return 0, false
	}
	next := line[i+1]
	if next == '\'' {
		return 0, false
	}
	if next == '\\' {
		// Escaped char literal: '\n', '\'', '\\', '\x7f', '\u{10FFFF}'.
		if i+3 >= len(line) {
			return 0, false
		}
		esc := line[i+2]
		switch esc {
		case 'n', 'r', 't', '\\', '0', '\'', '"':
			if line[i+3] == '\'' {
				return i + 4, true
			}
			return 0, false
		case 'x':
			if i+5 < len(line) && line[i+5] == '\'' {
				return i + 6, true
			}
			return 0, false
		case 'u':
			if i+4 < len(line) && line[i+3] == '{' {
				if closeBrace := strings.IndexByte(line[i+4:], '}'); closeBrace >= 1 && closeBrace <= 6 {
					endQuote := i + 4 + closeBrace + 1
					if endQuote < len(line) && line[endQuote] == '\'' {
						return endQuote + 1, true
					}
				}
			}
			return 0, false
		default:
			return 0, false
		}
	}

	_, size := utf8.DecodeRuneInString(line[i+1:])
	if size <= 0 {
		return 0, false
	}
	closeIdx := i + 1 + size
	if closeIdx < len(line) && line[closeIdx] == '\'' {
		return closeIdx + 1, true
	}
	return 0, false
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}
