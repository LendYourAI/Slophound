package phpvanilla

import (
	"github.com/LendYourAI/slophound/internal/packs"
	"regexp"
	"strings"
)

var (
	cssLayerPreludeRe   = regexp.MustCompile(`(?i)^@layer\b`)
	cssMediaContainerRe = regexp.MustCompile(`(?i)^@(?:media|container)\b`)
	cssAttrSelectorRe   = regexp.MustCompile(`\[[^\]]*\]`)
	cssIDSelectorRe     = regexp.MustCompile(`(?:^|[\s,>+~(])#[a-zA-Z_-][a-zA-Z0-9_-]*`)
	cssImportantRe      = regexp.MustCompile(`(?i)!\s*important\b`)
	cssHexColorRe       = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	cssColorFuncRe      = regexp.MustCompile(`(?i)\b(?:rgb|rgba|hsl|hsla|oklch|oklab|color-mix|light-dark)\s*\(`)
	cssVarCallRe        = regexp.MustCompile(`var\(\s*--[a-zA-Z0-9_-]+\s*(?:,[^()]*)?\)`)
	cssRawLengthUnitRe  = regexp.MustCompile(`(?i)(?:^|[^a-zA-Z0-9_-])(-?\d*\.?\d+(?:px|rem|em|ms|s))\b`)
)

type cssFrame struct {
	isLayer bool
	isAt    bool
	prelude string
}

func checkCSSArchitecture(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	tokensCSSPath := normalizeRelPath(cfg.TokensCSSPath)
	files := sc.findFiles(cfg.Paths.CSS, []string{"css"}, false)
	var findings []packs.Finding

	for _, relPath := range files {
		isTokens := normalizeRelPath(relPath) == tokensCSSPath
		stripped := stripCSSComments(sc.readFile(relPath))
		inspectCSSFile(relPath, stripped, isTokens, cfg.CSS.AllowedBreakpoints, &findings)
	}
	return findings
}

func inspectCSSFile(relPath, css string, isTokens bool, allowedBreakpoints []string, findings *[]packs.Finding) {
	n := len(css)
	line := 1
	var stack []cssFrame
	var buf strings.Builder
	bufLine := 1
	var inQuote byte

	for i := 0; i < n; i++ {
		ch := css[i]
		if ch == '\n' {
			line++
		}

		if inQuote != 0 {
			buf.WriteByte(ch)
			if ch == '\\' && i+1 < n {
				i++
				if css[i] == '\n' {
					line++
				}
				buf.WriteByte(css[i])
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}

		if ch == '"' || ch == '\'' {
			if strings.TrimSpace(buf.String()) == "" {
				bufLine = line
			}
			inQuote = ch
			buf.WriteByte(ch)
			continue
		}

		if ch == '{' {
			prelude := strings.TrimSpace(buf.String())
			preludeLine := bufLine
			buf.Reset()
			bufLine = line

			insideLayer := isInsideCSSLayer(stack)
			isAtRule := strings.HasPrefix(prelude, "@")
			isLayerBlock := cssLayerPreludeRe.MatchString(prelude)

			if isLayerBlock {
				stack = append(stack, cssFrame{isLayer: true, isAt: true, prelude: prelude})
				continue
			}

			if !insideLayer {
				*findings = append(*findings, packs.Finding{
					RuleID:   "css-architecture",
					Severity: "error",
					Path:     relPath,
					Line:     preludeLine,
					Message:  "CSS rules must sit inside an @layer block",
				})
			}

			if isAtRule {
				if !isTokens && cssMediaContainerRe.MatchString(prelude) {
					checkCSSRawValues(relPath, prelude, preludeLine, allowedBreakpoints, true, findings)
				}
				stack = append(stack, cssFrame{isLayer: false, isAt: true, prelude: prelude})
				continue
			}

			selWithoutAttr := cssAttrSelectorRe.ReplaceAllString(prelude, "")
			if cssIDSelectorRe.MatchString(selWithoutAttr) {
				*findings = append(*findings, packs.Finding{
					RuleID:   "css-architecture",
					Severity: "error",
					Path:     relPath,
					Line:     preludeLine,
					Message:  "CSS #id selectors are forbidden; use .c-* / .l-* / .u-* classes",
				})
			}

			stack = append(stack, cssFrame{isLayer: false, isAt: false, prelude: prelude})
			continue
		}

		if ch == ';' {
			stmt := strings.TrimSpace(buf.String())
			stmtLine := bufLine
			buf.Reset()
			bufLine = line
			if stmt == "" {
				continue
			}
			checkCSSStatement(relPath, stmt, stmtLine, isTokens, stack, allowedBreakpoints, findings)
			continue
		}

		if ch == '}' {
			stmt := strings.TrimSpace(buf.String())
			stmtLine := bufLine
			buf.Reset()
			bufLine = line
			if stmt != "" {
				checkCSSStatement(relPath, stmt, stmtLine, isTokens, stack, allowedBreakpoints, findings)
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}

		if strings.TrimSpace(buf.String()) == "" && ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' {
			bufLine = line
		}
		buf.WriteByte(ch)
	}
}

func checkCSSStatement(relPath, stmt string, stmtLine int, isTokens bool, stack []cssFrame, allowedBreakpoints []string, findings *[]packs.Finding) {
	if cssImportantRe.MatchString(stmt) {
		*findings = append(*findings, packs.Finding{
			RuleID:   "css-architecture",
			Severity: "error",
			Path:     relPath,
			Line:     stmtLine,
			Message:  "!important is forbidden in CSS",
		})
	}
	if !isTokens && isInsideCSSSelector(stack) {
		if colonPos := strings.IndexByte(stmt, ':'); colonPos >= 0 {
			val := stmt[colonPos+1:]
			checkCSSRawValues(relPath, val, stmtLine, allowedBreakpoints, false, findings)
		}
	}
}

func isInsideCSSLayer(stack []cssFrame) bool {
	for _, f := range stack {
		if f.isLayer {
			return true
		}
	}
	return false
}

func isInsideCSSSelector(stack []cssFrame) bool {
	for _, f := range stack {
		if !f.isAt {
			return true
		}
	}
	return false
}

func checkCSSRawValues(relPath, value string, line int, allowedBreakpoints []string, isBreakpointPrelude bool, findings *[]packs.Finding) {
	cleaned := cssImportantRe.ReplaceAllString(value, "")
	if cssHexColorRe.MatchString(cleaned) || cssColorFuncRe.MatchString(cleaned) {
		*findings = append(*findings, packs.Finding{
			RuleID:   "css-architecture",
			Severity: "error",
			Path:     relPath,
			Line:     line,
			Message:  "Raw color values are forbidden outside tokens.css; use var(--color-*)",
		})
	}

	withoutVars := cleaned
	for step := 0; step < 4; step++ {
		next := cssVarCallRe.ReplaceAllString(withoutVars, "")
		if next == withoutVars {
			break
		}
		withoutVars = next
	}

	if isBreakpointPrelude {
		for _, bp := range allowedBreakpoints {
			withoutVars = replaceCaseInsensitive(withoutVars, bp, "")
		}
	}

	if cssRawLengthUnitRe.MatchString(withoutVars) {
		*findings = append(*findings, packs.Finding{
			RuleID:   "css-architecture",
			Severity: "error",
			Path:     relPath,
			Line:     line,
			Message:  "Raw length/duration literals are forbidden outside tokens.css; use design tokens",
		})
	}
}

func replaceCaseInsensitive(s, old, replacement string) string {
	if old == "" {
		return s
	}
	lowS := strings.ToLower(s)
	lowOld := strings.ToLower(old)
	var b strings.Builder
	i := 0
	for {
		idx := strings.Index(lowS[i:], lowOld)
		if idx < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+idx])
		b.WriteString(replacement)
		i += idx + len(old)
	}
	return b.String()
}

func stripCSSComments(css string) string {
	var out strings.Builder
	n := len(css)
	for i := 0; i < n; {
		if css[i] == '/' && i+1 < n && css[i+1] == '*' {
			i += 2
			for i < n {
				if css[i] == '\n' {
					out.WriteByte('\n')
				}
				if css[i] == '*' && i+1 < n && css[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			continue
		}
		out.WriteByte(css[i])
		i++
	}
	return out.String()
}
