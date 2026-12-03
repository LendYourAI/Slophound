package phpvanilla

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/packs"
	"regexp"
	"strings"
)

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
