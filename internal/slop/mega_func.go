package slop

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

var (
	goFuncStartRe    = regexp.MustCompile(`^\s*func\b`)
	rustFuncStartRe  = regexp.MustCompile(`^\s*(?:pub(?:\s*\([^)]*\))?\s+)?(?:default\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern(?:\s+"[^"]*")?\s+)?fn\s+[A-Za-z_]\w*`)
	phpFuncStartRe   = regexp.MustCompile(`^\s*(?:(?:public|protected|private|static|final|abstract)\s+)*function\s+&?\s*[A-Za-z_]\w*\s*\(`)
	tsjsFuncStartRe  = regexp.MustCompile(`^\s*(?:export\s+(?:default\s+)?)?(?:async\s+)?function\b`)
	tsjsArrowLineRe  = regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+[A-Za-z_$][\w$]*(?:\s*:\s*[^=]+)?\s*=\s*(?:async\s+)?(?:\([^;]*\)|[A-Za-z_$][\w$]*)\s*(?::\s*[^=>{;]+)?=>\s*\{`)
	tsjsArrowHeadRe  = regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+[A-Za-z_$][\w$]*(?:\s*:\s*[^=]+)?\s*=\s*(?:async\s+)?\(`)
	tsjsMethodHeadRe = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|async|override|readonly|get|set)\s+)*\*?\s*([A-Za-z_$][\w$]*)\s*(?:<[^>{}()]+>)?\s*\(`)
	pyFuncStartRe    = regexp.MustCompile(`^\s*(?:async\s+)?def\s+[A-Za-z_]\w*\s*\(`)
)

var tsjsNonMethodKeywords = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true,
	"with": true, "return": true, "throw": true, "else": true, "do": true,
	"try": true, "finally": true, "typeof": true, "delete": true, "void": true,
	"await": true, "yield": true, "new": true, "super": true, "import": true,
	"export": true, "case": true, "function": true, "class": true,
	"interface": true, "type": true, "enum": true, "namespace": true,
}

type rawHunk struct {
	path  string
	lang  funcLang
	isJSX bool
	items []codeLine
}

// scanMegaFunctions flags newly added functions exceeding opts.MaxFunctionLines
// (default 150) or opts.MaxJSXComponentLines (default 250 for .tsx/.jsx/.svelte)
// in production diffs.
func scanMegaFunctions(lines []gitdiff.AddedLine, opts Options) []Finding {
	if opts.DisableMaxFunctionLines && opts.DisableMaxJSXComponentLines {
		return nil
	}
	maxLines := opts.MaxFunctionLines
	if maxLines <= 0 {
		maxLines = DefaultMaxFunctionLines
	}
	jsxMaxLines := opts.MaxJSXComponentLines
	if jsxMaxLines <= 0 {
		jsxMaxLines = DefaultMaxJSXComponentLines
	}

	hunks := buildFuncHunks(lines, opts.RepoDir)
	var findings []Finding
	for i := 0; i < len(hunks); i++ {
		h := hunks[i]
		limit := maxLines
		limitName := "max_function_lines"
		if h.isJSX {
			if opts.DisableMaxJSXComponentLines {
				continue
			}
			limit = jsxMaxLines
			limitName = "max_jsx_component_lines"
		} else if opts.DisableMaxFunctionLines {
			continue
		}
		if h.lang == langPython {
			findings = append(findings, scanPythonMegaFuncs(h, limit, lines, opts.RepoDir)...)
		} else {
			findings = append(findings, scanBraceMegaFuncs(h, limit, limitName, lines, opts.RepoDir)...)
		}
	}
	return findings
}

func buildFuncHunks(lines []gitdiff.AddedLine, repoDir string) []rawHunk {
	codeLines := collectProdCodeLines(lines, repoDir, false)
	var hunks []rawHunk
	var cur *rawHunk
	prevPath := ""
	prevLine := 0
	prevHunkKey := 0

	for i := 0; i < len(codeLines); i++ {
		cl := codeLines[i]
		norm := normalizePath(cl.path)
		lang := detectFuncLang(norm)
		if lang == langNone {
			cur = nil
			prevPath = ""
			prevLine = 0
			prevHunkKey = 0
			continue
		}
		if cur == nil || cl.path != prevPath || cl.line != prevLine+1 || cl.hunkKey != prevHunkKey {
			hunks = append(hunks, rawHunk{
				path:  cl.path,
				lang:  lang,
				isJSX: isJSXComponentPath(norm),
			})
			cur = &hunks[len(hunks)-1]
		}
		cur.items = append(cur.items, cl)
		prevPath = cl.path
		prevLine = cl.line
		prevHunkKey = cl.hunkKey
	}
	return hunks
}

type pyFuncFrame struct {
	startLine    int
	startOrigIdx int
	indent       int
	inSig        bool
	sigParens    int
	lastBodyLine int
}

func scanPythonMegaFuncs(h rawHunk, maxLines int, lines []gitdiff.AddedLine, repoDir string) []Finding {
	var findings []Finding
	var stack []pyFuncFrame
	var lex pyLexState

	emitIfMega := func(fr pyFuncFrame) {
		count := fr.lastBodyLine - fr.startLine + 1
		if count > maxLines && !IsSuppressedWithRepo(repoDir, lines, fr.startOrigIdx, "SLOP-MEGA-FUNC") {
			findings = append(findings, Finding{
				RuleID:   "SLOP-MEGA-FUNC",
				Severity: "error",
				Path:     h.path,
				Line:     fr.startLine,
				Message:  fmt.Sprintf("newly added function (%d lines) exceeds max_function_lines (%d)", count, maxLines),
			})
		}
	}

	for _, cl := range h.items {
		clean, startedInTriple := lex.scanPythonLine(cl.text)
		if startedInTriple {
			for k := 0; k < len(stack); k++ {
				stack[k].lastBodyLine = cl.line
			}
			continue
		}
		trimmedClean := strings.TrimSpace(clean)
		if trimmedClean == "" {
			continue
		}

		indent := pyIndentWidth(cl.text)
		if len(stack) > 0 && stack[len(stack)-1].inSig {
			top := &stack[len(stack)-1]
			top.sigParens += parenBalance(clean)
			if top.sigParens <= 0 && strings.HasSuffix(trimmedClean, ":") {
				top.inSig = false
			}
			for k := 0; k < len(stack); k++ {
				stack[k].lastBodyLine = cl.line
			}
			continue
		}

		for len(stack) > 0 && indent <= stack[len(stack)-1].indent {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			emitIfMega(top)
		}

		if pyFuncStartRe.MatchString(clean) {
			bal := parenBalance(clean)
			inSig := !(bal <= 0 && strings.HasSuffix(trimmedClean, ":"))
			stack = append(stack, pyFuncFrame{
				startLine:    cl.line,
				startOrigIdx: cl.origIdx,
				indent:       indent,
				inSig:        inSig,
				sigParens:    bal,
				lastBodyLine: cl.line,
			})
			for k := 0; k < len(stack)-1; k++ {
				stack[k].lastBodyLine = cl.line
			}
			continue
		}

		for k := 0; k < len(stack); k++ {
			stack[k].lastBodyLine = cl.line
		}
	}

	for i := len(stack) - 1; i >= 0; i-- {
		emitIfMega(stack[i])
	}
	return findings
}

type pendingBraceFunc struct {
	startLine    int
	startOrigIdx int
	waitDepth    int
	sawSigClose  bool
	isArrow      bool
	sawArrow     bool
}

type braceFuncFrame struct {
	startLine    int
	startOrigIdx int
	bodyDepth    int
}

func scanBraceMegaFuncs(h rawHunk, maxLines int, limitName string, lines []gitdiff.AddedLine, repoDir string) []Finding {
	var findings []Finding
	var lex braceLexState
	var stack []braceFuncFrame
	var pending *pendingBraceFunc
	braceDepth := 0
	parenDepth := 0
	lastLine := 0

	emitIfMega := func(startLine, startOrigIdx, endLine int) {
		count := endLine - startLine + 1
		if count > maxLines && !IsSuppressedWithRepo(repoDir, lines, startOrigIdx, "SLOP-MEGA-FUNC") {
			findings = append(findings, Finding{
				RuleID:   "SLOP-MEGA-FUNC",
				Severity: "error",
				Path:     h.path,
				Line:     startLine,
				Message:  fmt.Sprintf("newly added function (%d lines) exceeds %s (%d)", count, limitName, maxLines),
			})
		}
	}

	for _, cl := range h.items {
		lastLine = cl.line
		wasInLex := lex.inBlockComment || lex.inBacktick
		clean := lex.scanBraceLine(cl.text, h.lang)
		trimmed := strings.TrimSpace(clean)

		if pending != nil && pending.sawSigClose && trimmed != "" && !canContinuePendingSig(trimmed, h.lang, pending.isArrow) {
			pending = nil
		}

		if pending == nil && !wasInLex && trimmed != "" && parenDepth == 0 {
			if isArrow, ok := matchBraceFuncStart(trimmed, h.lang, braceDepth); ok {
				pending = &pendingBraceFunc{
					startLine:    cl.line,
					startOrigIdx: cl.origIdx,
					waitDepth:    braceDepth,
					isArrow:      isArrow,
				}
			}
		}

		for i := 0; i < len(clean); i++ {
			switch clean[i] {
			case '(':
				if pending != nil && parenDepth == 0 {
					pending.sawSigClose = false
				}
				parenDepth++
			case ')':
				if parenDepth > 0 {
					parenDepth--
				}
				if pending != nil && parenDepth == 0 {
					pending.sawSigClose = true
				}
			case ';':
				if pending != nil && parenDepth == 0 {
					pending = nil
				}
			case '=':
				if pending != nil && pending.isArrow && parenDepth == 0 && i+1 < len(clean) && clean[i+1] == '>' {
					pending.sawArrow = true
				}
			case '{':
				braceDepth++
				if pending != nil && parenDepth == 0 && (!pending.isArrow || pending.sawArrow) {
					stack = append(stack, braceFuncFrame{
						startLine:    pending.startLine,
						startOrigIdx: pending.startOrigIdx,
						bodyDepth:    braceDepth,
					})
					pending = nil
				}
			case '}':
				if braceDepth > 0 {
					for len(stack) > 0 && stack[len(stack)-1].bodyDepth == braceDepth {
						top := stack[len(stack)-1]
						stack = stack[:len(stack)-1]
						emitIfMega(top.startLine, top.startOrigIdx, cl.line)
					}
					braceDepth--
					if pending != nil && braceDepth < pending.waitDepth {
						pending = nil
					}
				}
			}
		}

		if pending != nil && parenDepth == 0 && !pending.sawSigClose && !strings.Contains(clean, "(") {
			if pending.isArrow && strings.Contains(clean, "=>") {
				pending.sawSigClose = true
			}
		}
		if pending != nil && parenDepth == 0 && strings.Contains(clean, ")") {
			pending.sawSigClose = true
		}
	}

	for i := len(stack) - 1; i >= 0; i-- {
		emitIfMega(stack[i].startLine, stack[i].startOrigIdx, lastLine)
	}
	return findings
}

func matchBraceFuncStart(trimmed string, lang funcLang, braceDepth int) (isArrow bool, ok bool) {
	switch lang {
	case langGo:
		return false, goFuncStartRe.MatchString(trimmed)
	case langRust:
		return false, rustFuncStartRe.MatchString(trimmed)
	case langPHP:
		return false, phpFuncStartRe.MatchString(trimmed)
	case langTSJS:
		if tsjsFuncStartRe.MatchString(trimmed) {
			return false, true
		}
		if tsjsArrowLineRe.MatchString(trimmed) {
			return true, true
		}
		if tsjsArrowHeadRe.MatchString(trimmed) && !strings.Contains(trimmed, ";") {
			return true, true
		}
		if braceDepth >= 1 {
			if m := tsjsMethodHeadRe.FindStringSubmatch(trimmed); m != nil {
				if !tsjsNonMethodKeywords[m[1]] {
					return false, true
				}
			}
		}
	}
	return false, false
}

func canContinuePendingSig(trimmed string, lang funcLang, isArrow bool) bool {
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, ":") {
		return true
	}
	if lang == langRust && strings.HasPrefix(trimmed, "where") {
		return true
	}
	if isArrow && strings.HasPrefix(trimmed, "=>") {
		return true
	}
	return false
}

func parenBalance(clean string) int {
	bal := 0
	for i := 0; i < len(clean); i++ {
		switch clean[i] {
		case '(':
			bal++
		case ')':
			bal--
		}
	}
	return bal
}
