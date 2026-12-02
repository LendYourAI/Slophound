package phpvanilla

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/packs"
)

// 17. raw-output
func checkRawOutput(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.Templates, []string{"php"}, false)
	allowedHelpers := make(map[string]bool, len(cfg.Templates.AllowedEchoHelpers))
	for _, h := range cfg.Templates.AllowedEchoHelpers {
		allowedHelpers[strings.ToLower(h)] = true
	}

	var findings []packs.Finding
	for _, relPath := range files {
		if pathMatchesAnyPrefix(relPath, cfg.Owners.RawOutputAllowlist) {
			continue
		}
		tokens := sc.tokenize(relPath)
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind == TokOpenTagWithEcho {
				if !isSingleSafeEchoCall(tokens, i, allowedHelpers) {
					findings = append(findings, packs.Finding{
						RuleID:   "raw-output",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "<?= in template must contain solely a single allowed escape helper call (e, url, asset, component, slot, asset_tags)",
					})
				}
				continue
			}

			if tok.Kind == TokEcho || tok.Kind == TokPrint {
				findings = append(findings, packs.Finding{
					RuleID:   "raw-output",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  fmt.Sprintf("Raw '%s' is forbidden in templates; use <?= e(...) ?>", tok.Text),
				})
				continue
			}

			if GlobalFunctionName(tok) == "printf" && !IsMethodOrDeclarationName(tokens, i) {
				nextIdx := NextSignificantIndex(tokens, i)
				if nextIdx >= 0 && tokens[nextIdx].Text == "(" {
					findings = append(findings, packs.Finding{
						RuleID:   "raw-output",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "printf() is forbidden in templates; use <?= e(...) ?>",
					})
				}
			}
		}
	}
	return findings
}

func isSingleSafeEchoCall(tokens []Token, openTagIdx int, allowedHelpers map[string]bool) bool {
	firstExpr := NextSignificantIndex(tokens, openTagIdx)
	if firstExpr < 0 {
		return false
	}
	fn := GlobalFunctionName(tokens[firstExpr])
	if fn == "" || !allowedHelpers[fn] {
		return false
	}
	afterFn := NextSignificantIndex(tokens, firstExpr)
	if afterFn < 0 || tokens[afterFn].Text != "(" {
		return false
	}
	_, closeIdx, ok := ExtractCallArguments(tokens, afterFn)
	if !ok {
		return false
	}
	trailingIdx := NextSignificantIndex(tokens, closeIdx)
	if trailingIdx < 0 || tokens[trailingIdx].Kind == TokCloseTag {
		return true
	}
	if tokens[trailingIdx].Text == ";" {
		afterSemi := NextSignificantIndex(tokens, trailingIdx)
		return afterSemi < 0 || tokens[afterSemi].Kind == TokCloseTag
	}
	return false
}

// 18. inline-script-style
var (
	htmlScriptTagRe  = regexp.MustCompile(`(?i)<script\b([^>]*)>`)
	htmlSrcAttrRe    = regexp.MustCompile(`(?i)\bsrc\s*=`)
	htmlStyleTagRe   = regexp.MustCompile(`(?i)<style\b`)
	htmlAnyTagRe     = regexp.MustCompile(`(?s)<[a-zA-Z][a-zA-Z0-9-]*\b([^>]*)>`)
	htmlStyleAttrRe  = regexp.MustCompile(`(?i)\bstyle\s*=`)
	htmlEventAttrRe  = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	htmlJSUrlAttrRe  = regexp.MustCompile(`(?i)\b(?:href|src|action)\s*=\s*["']?\s*javascript:`)
	jsStyleMutateRe  = regexp.MustCompile(`\.\s*style\s*(?:\.|\[)`)
	nonNewlineByteRe = regexp.MustCompile(`[^\n]`)
)

func checkInlineScriptStyle(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	htmlFiles := sc.findFiles(cfg.Paths.HTML, []string{"php", "html", "htm"}, false)
	jsFiles := sc.findFiles(cfg.Paths.JS, []string{"js", "mjs"}, false)
	var findings []packs.Finding

	for _, relPath := range htmlFiles {
		raw := sc.readFile(relPath)
		markup := raw
		if strings.HasSuffix(strings.ToLower(relPath), ".php") {
			markup = extractHTMLFromPHP(sc.tokenize(relPath))
		}
		checkHTMLMarkup(relPath, markup, &findings)
	}

	for _, relPath := range jsFiles {
		stripped := stripJSCommentsAndStrings(sc.readFile(relPath))
		for _, loc := range jsStyleMutateRe.FindAllStringIndex(stripped, -1) {
			line := 1 + strings.Count(stripped[:loc[0]], "\n")
			findings = append(findings, packs.Finding{
				RuleID:   "inline-script-style",
				Severity: "error",
				Path:     relPath,
				Line:     line,
				Message:  "Direct .style mutation in JS is forbidden; toggle is-* classes or ARIA/hidden attributes",
			})
		}
	}
	return findings
}

func extractHTMLFromPHP(tokens []Token) string {
	var out strings.Builder
	for _, tok := range tokens {
		if tok.Kind == TokInlineHTML {
			out.WriteString(tok.Text)
		} else {
			out.WriteString(nonNewlineByteRe.ReplaceAllString(tok.Text, " "))
		}
	}
	return out.String()
}

func checkHTMLMarkup(relPath, markup string, findings *[]packs.Finding) {
	for _, m := range htmlScriptTagRe.FindAllStringSubmatchIndex(markup, -1) {
		attrs := markup[m[2]:m[3]]
		line := 1 + strings.Count(markup[:m[0]], "\n")
		if !htmlSrcAttrRe.MatchString(attrs) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "inline-script-style",
				Severity: "error",
				Path:     relPath,
				Line:     line,
				Message:  "Inline <script> without src= is forbidden under CSP",
			})
		}
	}

	for _, loc := range htmlStyleTagRe.FindAllStringIndex(markup, -1) {
		line := 1 + strings.Count(markup[:loc[0]], "\n")
		*findings = append(*findings, packs.Finding{
			RuleID:   "inline-script-style",
			Severity: "error",
			Path:     relPath,
			Line:     line,
			Message:  "<style> tag is forbidden; place styles in layered CSS files",
		})
	}

	for _, m := range htmlAnyTagRe.FindAllStringSubmatchIndex(markup, -1) {
		attrs := markup[m[2]:m[3]]
		baseOffset := m[2]

		for _, loc := range htmlStyleAttrRe.FindAllStringIndex(attrs, -1) {
			line := 1 + strings.Count(markup[:baseOffset+loc[0]], "\n")
			*findings = append(*findings, packs.Finding{
				RuleID:   "inline-script-style",
				Severity: "error",
				Path:     relPath,
				Line:     line,
				Message:  "Inline style= attribute is forbidden under CSP",
			})
		}
		for _, loc := range htmlEventAttrRe.FindAllStringIndex(attrs, -1) {
			line := 1 + strings.Count(markup[:baseOffset+loc[0]], "\n")
			*findings = append(*findings, packs.Finding{
				RuleID:   "inline-script-style",
				Severity: "error",
				Path:     relPath,
				Line:     line,
				Message:  "Inline HTML event attribute (on*=) is forbidden",
			})
		}
		for _, loc := range htmlJSUrlAttrRe.FindAllStringIndex(attrs, -1) {
			line := 1 + strings.Count(markup[:baseOffset+loc[0]], "\n")
			*findings = append(*findings, packs.Finding{
				RuleID:   "inline-script-style",
				Severity: "error",
				Path:     relPath,
				Line:     line,
				Message:  "javascript: URL is forbidden",
			})
		}
	}
}

// 19. js-sinks
var jsSinkPatterns = []struct {
	re *regexp.Regexp
}{
	{regexp.MustCompile(`\b(?:innerHTML|outerHTML)\b|\binsertAdjacentHTML\s*\(|\bdocument\s*\.\s*write\s*\(`)},
	{regexp.MustCompile(`\beval\s*\(`)},
	{regexp.MustCompile(`\bnew\s+Function\s*\(`)},
}

func checkJSSinks(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.JS, []string{"js", "mjs"}, false)
	var findings []packs.Finding

	for _, relPath := range files {
		stripped := stripJSCommentsAndStrings(sc.readFile(relPath))
		for _, pat := range jsSinkPatterns {
			for _, loc := range pat.re.FindAllStringIndex(stripped, -1) {
				line := 1 + strings.Count(stripped[:loc[0]], "\n")
				matched := stripped[loc[0]:loc[1]]
				findings = append(findings, packs.Finding{
					RuleID:   "js-sinks",
					Severity: "error",
					Path:     relPath,
					Line:     line,
					Message:  fmt.Sprintf("Unsafe JS sink '%s' is forbidden; clone <template> nodes and use textContent", matched),
				})
			}
		}
	}
	return findings
}

func stripJSCommentsAndStrings(js string) string {
	var out strings.Builder
	n := len(js)
	for i := 0; i < n; {
		ch := js[i]
		var next byte
		if i+1 < n {
			next = js[i+1]
		}
		if ch == '/' && next == '/' {
			for i < n && js[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && next == '*' {
			i += 2
			for i < n {
				if js[i] == '\n' {
					out.WriteByte('\n')
				}
				if js[i] == '*' && i+1 < n && js[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			quote := ch
			out.WriteByte(quote)
			out.WriteByte(quote)
			i++
			for i < n {
				if js[i] == '\n' {
					out.WriteByte('\n')
				}
				if js[i] == '\\' && i+1 < n {
					if js[i+1] == '\n' {
						out.WriteByte('\n')
					}
					i += 2
					continue
				}
				if js[i] == quote {
					i++
					break
				}
				i++
			}
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.String()
}

// 20. no-node
var forbiddenBundlerConfigRe = regexp.MustCompile(`(?i)^(?:vite|webpack|tailwind)\.config\.(?:js|ts|mjs|cjs)$`)

var forbiddenNodeNames = map[string]bool{
	"package.json":      true,
	"package-lock.json": true,
	"pnpm-lock.yaml":    true,
	"yarn.lock":         true,
	"node_modules":      true,
}

func checkNoNode(sc *repoScanner, _ Config, _ RunOptions) []packs.Finding {
	entries := sc.findAllEntriesExcludingGit()
	var findings []packs.Finding

	for _, relPath := range entries {
		parts := strings.Split(relPath, "/")
		base := parts[len(parts)-1]
		isChildOfNodeModules := false
		for _, seg := range parts[:len(parts)-1] {
			if seg == "node_modules" {
				isChildOfNodeModules = true
				break
			}
		}
		if isChildOfNodeModules {
			continue
		}

		if forbiddenNodeNames[base] || forbiddenBundlerConfigRe.MatchString(base) {
			findings = append(findings, packs.Finding{
				RuleID:   "no-node",
				Severity: "error",
				Path:     relPath,
				Line:     1,
				Message:  fmt.Sprintf("Node/npm/bundler artifact '%s' is forbidden in zero-build PHP repositories", relPath),
			})
		}
	}
	return findings
}

// 21. css-architecture
var (
	cssLayerPreludeRe    = regexp.MustCompile(`(?i)^@layer\b`)
	cssMediaContainerRe  = regexp.MustCompile(`(?i)^@(?:media|container)\b`)
	cssAttrSelectorRe    = regexp.MustCompile(`\[[^\]]*\]`)
	cssIDSelectorRe      = regexp.MustCompile(`(?:^|[\s,>+~(])#[a-zA-Z_-][a-zA-Z0-9_-]*`)
	cssImportantRe       = regexp.MustCompile(`(?i)!\s*important\b`)
	cssHexColorRe        = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	cssColorFuncRe       = regexp.MustCompile(`(?i)\b(?:rgb|rgba|hsl|hsla|oklch|oklab|color-mix|light-dark)\s*\(`)
	cssVarCallRe         = regexp.MustCompile(`var\(\s*--[a-zA-Z0-9_-]+\s*(?:,[^()]*)?\)`)
	cssRawLengthUnitRe   = regexp.MustCompile(`(?i)(?:^|[^a-zA-Z0-9_-])(-?\d*\.?\d+(?:px|rem|em|ms|s))\b`)
)

type cssFrame struct {
	isLayer bool
	isAt    bool
	prelude string
}

func checkCSSArchitecture(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	tokensCSSPath := strings.TrimLeft(strings.ReplaceAll(cfg.TokensCSSPath, "\\", "/"), "./")
	files := sc.findFiles(cfg.Paths.CSS, []string{"css"}, false)
	var findings []packs.Finding

	for _, relPath := range files {
		isTokens := strings.TrimLeft(relPath, "./") == tokensCSSPath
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
