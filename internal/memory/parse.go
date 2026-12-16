package memory

import (
	"fmt"
	"strings"
	"unicode"
)

// ParseCard parses YAML frontmatter and Markdown body from a memory card file.
func ParseCard(raw string, relPath string) (Card, error) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return Card{}, fmt.Errorf("missing opening YAML frontmatter delimiter '---'")
	}

	endIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		return Card{}, fmt.Errorf("missing closing YAML frontmatter delimiter '---'")
	}

	card := Card{RelPath: relPath}
	if err := parseFrontmatterLines(lines[1:endIdx], &card); err != nil {
		return Card{}, err
	}

	body := strings.TrimSpace(strings.Join(lines[endIdx+1:], "\n"))
	card.Body = body
	card.Tokens = EstimateCardTokens(card)
	return card, nil
}

func parseFrontmatterLines(fmLines []string, card *Card) error {
	inPaths := false
	for idx, rawLine := range fmLines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		isIndented := strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t")
		if inPaths && (isIndented || strings.HasPrefix(trimmed, "-")) {
			if strings.HasPrefix(trimmed, "-") {
				item, err := parseListItemValue(trimmed)
				if err != nil {
					return fmt.Errorf("frontmatter line %d: %w", idx+2, err)
				}
				card.Paths = append(card.Paths, item)
				continue
			}
			return fmt.Errorf("frontmatter line %d: expected '-' list item under paths", idx+2)
		}
		inPaths = false

		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			return fmt.Errorf("frontmatter line %d: expected key: value", idx+2)
		}
		key := strings.TrimSpace(trimmed[:colon])
		valRaw := strings.TrimSpace(trimmed[colon+1:])
		valPart, err := stripInlineComment(valRaw)
		if err != nil {
			return fmt.Errorf("frontmatter line %d: %w", idx+2, err)
		}

		switch key {
		case "id":
			card.ID = unquoteScalar(valPart)
		case "title":
			card.Title = unquoteScalar(valPart)
		case "kind":
			card.Kind = unquoteScalar(valPart)
		case "verified_commit":
			card.VerifiedCommit = unquoteScalar(valPart)
		case "evidence":
			card.Evidence = unquoteScalar(valPart)
		case "updated_at":
			card.UpdatedAt = unquoteScalar(valPart)
		case "paths":
			if valPart == "" {
				inPaths = true
				continue
			}
			if strings.HasPrefix(valPart, "[") && strings.HasSuffix(valPart, "]") {
				items, listErr := parseFlowStringList(valPart)
				if listErr != nil {
					return fmt.Errorf("frontmatter line %d: %w", idx+2, listErr)
				}
				card.Paths = append(card.Paths, items...)
				continue
			}
			card.Paths = append(card.Paths, unquoteScalar(valPart))
		default:
			return fmt.Errorf("frontmatter line %d: unsupported field %q", idx+2, key)
		}
	}
	return nil
}

func parseListItemValue(trimmed string) (string, error) {
	if trimmed == "-" {
		return "", nil
	}
	if !strings.HasPrefix(trimmed, "- ") && !strings.HasPrefix(trimmed, "-\t") {
		return "", fmt.Errorf("malformed YAML list item %q", trimmed)
	}
	rest := strings.TrimSpace(trimmed[1:])
	valPart, err := stripInlineComment(rest)
	if err != nil {
		return "", err
	}
	return unquoteScalar(valPart), nil
}

func stripInlineComment(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") {
		return "", nil
	}
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && !escaped {
				escaped = true
				continue
			}
			if c == quote && !escaped {
				quote = 0
			}
			escaped = false
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i]), nil
		}
	}
	if quote != 0 {
		return "", fmt.Errorf("unterminated quoted string")
	}
	return s, nil
}

func parseFlowStringList(raw string) ([]string, error) {
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return nil, nil
	}
	var items []string
	var cur strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && !escaped {
				escaped = true
				cur.WriteByte(c)
				continue
			}
			if c == quote && !escaped {
				quote = 0
			}
			escaped = false
			cur.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		if c == ',' {
			items = append(items, unquoteScalar(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in paths flow list")
	}
	items = append(items, unquoteScalar(cur.String()))
	return items, nil
}

func unquoteScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		inner := s[1 : len(s)-1]
		inner = strings.ReplaceAll(inner, `\"`, `"`)
		inner = strings.ReplaceAll(inner, `\\`, `\`)
		return inner
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

func quoteYAMLString(s string) string {
	esc := strings.ReplaceAll(s, `\`, `\\`)
	esc = strings.ReplaceAll(esc, `"`, `\"`)
	return `"` + esc + `"`
}

// FormatCard serializes a memory card as deterministic LF Markdown with YAML frontmatter.
func FormatCard(c Card) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("id: " + c.ID + "\n")
	b.WriteString("title: " + quoteYAMLString(c.Title) + "\n")
	b.WriteString("kind: " + c.Kind + "\n")
	b.WriteString("paths:\n")
	for _, p := range c.Paths {
		b.WriteString("  - " + quoteYAMLString(p) + "\n")
	}
	if strings.TrimSpace(c.VerifiedCommit) != "" {
		b.WriteString("verified_commit: " + quoteYAMLString(c.VerifiedCommit) + "\n")
	}
	if strings.TrimSpace(c.Evidence) != "" {
		b.WriteString("evidence: " + quoteYAMLString(c.Evidence) + "\n")
	}
	b.WriteString("updated_at: " + quoteYAMLString(c.UpdatedAt) + "\n")
	b.WriteString("---\n")
	b.WriteString(strings.TrimSpace(strings.ReplaceAll(c.Body, "\r\n", "\n")))
	b.WriteByte('\n')
	return b.String()
}

// SlugifyID produces a deterministic mem-<slug> identifier from a card title.
func SlugifyID(title string) string {
	var b strings.Builder
	b.WriteString("mem-")
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '.' {
			if b.Len() > 4 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 60 {
			break
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "mem" || out == "" {
		return "mem-note"
	}
	return out
}

// HasControlChars reports whether s contains ASCII control characters.
func HasControlChars(s string, allowNewline bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\t' {
			continue
		}
		if allowNewline && c == '\n' {
			continue
		}
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}
