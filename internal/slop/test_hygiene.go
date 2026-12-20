package slop

import (
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

var (
	testSkipJSSkipRe  = regexp.MustCompile(`\b(?:it|test|describe)\.skip\s*\(|\b(?:xit|xdescribe)\s*\(`)
	testSkipJSDotOnRe = regexp.MustCompile(`\b(?:it|test|describe)\.only\s*\(`)
	testSkipJSFitRe   = regexp.MustCompile(`(?:^|[^.\w$])(?:fit|fdescribe)\s*\(\s*["'\x60]`)
	testSkipGoNowRe   = regexp.MustCompile(`\bt\.SkipNow\s*\(`)
	testSkipGoRe      = regexp.MustCompile(`\bt\.Skip\s*\(`)
	testSkipRustRe    = regexp.MustCompile(`#\[ignore\b`)
	testSkipPHPRe     = regexp.MustCompile(`->markTestSkipped\s*\(`)
	testSkipPyRe      = regexp.MustCompile(`@(?:pytest\.mark\.skip|unittest\.skip)(?:\s*\(|\b)`)
	testReasonAlphaRe = regexp.MustCompile(`[A-Za-z0-9]`)
	testPyKwargRe     = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)$`)

	testEmptyJSSingleRe = regexp.MustCompile(`(?:^|[^.\w$])(?:it|test)\s*\([^)]*,\s*(?:async\s*)?(?:\([^)]*\)\s*=>|function(?:\s+[A-Za-z_$][\w$]*)?\s*\([^)]*\))\s*\{\s*\}\s*\)`)
	testEmptyJSOpenRe   = regexp.MustCompile(`(?:^|[^.\w$])(?:it|test)\s*\([^)]*,\s*(?:async\s*)?(?:\([^)]*\)\s*=>|function(?:\s+[A-Za-z_$][\w$]*)?\s*\([^)]*\))\s*\{\s*$`)
	testEmptyGoSingleRe = regexp.MustCompile(`^\s*func\s+Test[A-Z_]\w*\s*\([^)]*\*testing\.T\s*\)\s*\{\s*\}\s*$`)
	testEmptyGoOpenRe   = regexp.MustCompile(`^\s*func\s+Test[A-Z_]\w*\s*\([^)]*\*testing\.T\s*\)\s*\{\s*$`)
	testEmptyGoSubSigRe = regexp.MustCompile(`\bt\.Run\s*\([^)]*,\s*func\s*\([^)]*\*testing\.T\s*\)\s*\{\s*\}\s*\)`)
	testEmptyGoSubOpRe  = regexp.MustCompile(`\bt\.Run\s*\([^)]*,\s*func\s*\([^)]*\*testing\.T\s*\)\s*\{\s*$`)
	testEmptyRustAttrRe = regexp.MustCompile(`^\s*#\[\s*(?:\w+::)*test\s*\]\s*$`)
	testEmptyRustSigRe  = regexp.MustCompile(`^\s*(?:pub\s+)?(?:async\s+)?fn\s+[A-Za-z_]\w*\s*\([^)]*\)(?:\s*->\s*[^{]+)?\s*\{(.*)$`)
	testEmptyPySingleRe = regexp.MustCompile(`^\s*(?:async\s+)?def\s+test_[A-Za-z0-9_]*\s*\([^)]*\)(?:\s*->\s*[^:]+)?\s*:\s*(?:pass|\.\.\.)\s*$`)
	testEmptyPyOpenRe   = regexp.MustCompile(`^\s*(?:async\s+)?def\s+test_[A-Za-z0-9_]*\s*\([^)]*\)(?:\s*->\s*[^:]+)?\s*:\s*$`)
	testEmptyPHPSigRe   = regexp.MustCompile(`^\s*(?:(?:public|protected|private|final)\s+)*function\s+test[A-Za-z0-9_]*\s*\([^)]*\)(?:\s*:\s*[?\\A-Za-z0-9_|]+)?\s*\{(.*)$`)
	testEmptyCloseRe    = regexp.MustCompile(`^\s*\}\s*(?:\)\s*)?;?\s*$`)
)

func matchTestSkip(normPath, text string) string {
	if strings.HasSuffix(strings.ToLower(normPath), ".rs") {
		noComment := StripRustSlashComments(text)
		noStr := StripRustLiterals(noComment)
		if hasBareRustIgnore(noStr, noComment) {
			return "skipped Rust test (#[ignore]) without reason"
		}
		return ""
	}

	noComment := StripSlashSlashComments(text)
	noStr := StripQuotedLiterals(noComment)

	if testSkipJSSkipRe.MatchString(noStr) {
		return "skipped JS/TS test marker"
	}
	if isJSExt(normPath) {
		if testSkipJSDotOnRe.MatchString(noStr) || (isTestPathForEmpty(normPath) && testSkipJSFitRe.MatchString(noStr)) {
			return "focused JS/TS test marker (.only/fit/fdescribe)"
		}
	}
	if testSkipGoNowRe.MatchString(noStr) {
		return "skipped Go test (t.SkipNow) without reason"
	}
	for _, loc := range testSkipGoRe.FindAllStringIndex(noStr, -1) {
		if !callArgHasReason(noComment, loc[1]-1) {
			return "skipped Go test (t.Skip) without reason"
		}
	}
	if hasBareRustIgnore(noStr, noComment) {
		return "skipped Rust test (#[ignore]) without reason"
	}
	for _, loc := range testSkipPHPRe.FindAllStringIndex(noStr, -1) {
		if !callArgHasReason(noComment, loc[1]-1) {
			return "skipped PHP test (->markTestSkipped) without reason"
		}
	}

	noPyComment := StripHashComments(text)
	noPyStr := StripQuotedLiterals(noPyComment)
	for _, loc := range testSkipPyRe.FindAllStringIndex(noPyStr, -1) {
		if !pySkipHasReason(noPyComment, loc[0], loc[1]) {
			return "skipped Python test decorator without reason"
		}
	}
	return ""
}

func hasBareRustIgnore(noStr, noComment string) bool {
	locs := testSkipRustRe.FindAllStringIndex(noStr, -1)
	for _, loc := range locs {
		closeIdx := strings.IndexByte(noStr[loc[0]:], ']')
		if closeIdx < 0 {
			return true
		}
		rawAttr := noComment[loc[0] : loc[0]+closeIdx+1]
		eqIdx := strings.IndexByte(rawAttr, '=')
		if eqIdx < 0 {
			return true
		}
		val := strings.TrimSpace(rawAttr[eqIdx+1 : len(rawAttr)-1])
		val = trimStringQuotes(val)
		if !testReasonAlphaRe.MatchString(val) {
			return true
		}
	}
	return false
}

func callArgHasReason(noComment string, openParenIdx int) bool {
	if openParenIdx < 0 || openParenIdx >= len(noComment) || noComment[openParenIdx] != '(' {
		return false
	}
	arg, ok := extractParenContent(noComment, openParenIdx)
	if !ok {
		return false
	}
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		return false
	}
	unquoted := trimStringQuotes(trimmed)
	return testReasonAlphaRe.MatchString(unquoted)
}

func pySkipHasReason(noPyComment string, matchStart, matchEnd int) bool {
	if matchEnd > len(noPyComment) || matchStart >= matchEnd {
		return false
	}
	if noPyComment[matchEnd-1] != '(' {
		return false
	}
	arg, ok := extractParenContent(noPyComment, matchEnd-1)
	if !ok {
		return false
	}
	for _, part := range splitTopLevelArgs(arg) {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if m := testPyKwargRe.FindStringSubmatch(trimmed); m != nil {
			if m[1] == "reason" {
				return testReasonAlphaRe.MatchString(trimStringQuotes(m[2]))
			}
			continue
		}
		if testReasonAlphaRe.MatchString(trimStringQuotes(trimmed)) {
			return true
		}
	}
	return false
}

func splitTopLevelArgs(s string) []string {
	var parts []string
	start := 0
	depth := 0
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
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
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func isJSExt(norm string) bool {
	switch strings.ToLower(path.Ext(norm)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
		return true
	default:
		return false
	}
}

func extractParenContent(s string, openIdx int) (string, bool) {
	depth := 0
	var quote byte
	escaped := false
	for i := openIdx; i < len(s); i++ {
		c := s[i]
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
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				return s[openIdx+1 : i], true
			}
		}
	}
	return "", false
}

func trimStringQuotes(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "r") && strings.Contains(s, `"`) {
		s = strings.TrimPrefix(s, "r")
		s = strings.Trim(s, "#")
	}
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') || (first == '`' && last == '`') {
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

func scanEmptyTests(lines []gitdiff.AddedLine, repoDir string) []Finding {
	var findings []Finding
	diskCache := make(map[string][]string)

	for i := 0; i < len(lines); i++ {
		al := lines[i]
		norm := normalizePath(al.Path)
		if isTestdataPath(norm) || isDocsPath(norm) {
			continue
		}

		ext := strings.ToLower(path.Ext(norm))
		var msg string
		switch ext {
		case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
			if isTestPathForEmpty(norm) {
				msg = matchEmptyJSTest(lines, i)
			}
		case ".go":
			if strings.HasSuffix(strings.ToLower(path.Base(norm)), "_test.go") {
				msg = matchEmptyGoTest(lines, i)
			}
		case ".rs":
			msg = matchEmptyRustTest(lines, i)
		case ".py":
			if isTestPathForEmpty(norm) {
				msg = matchEmptyPythonTest(lines, i, repoDir, diskCache)
			}
		case ".php":
			if isTestPathForEmpty(norm) {
				msg = matchEmptyPHPTest(lines, i)
			}
		}

		if msg != "" && !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-TEST-EMPTY") {
			findings = append(findings, Finding{
				RuleID:   "SLOP-TEST-EMPTY",
				Severity: "error",
				Path:     al.Path,
				Line:     al.Line,
				Message:  msg,
			})
		}
	}
	return findings
}

func isTestPathForEmpty(norm string) bool {
	low := strings.ToLower(norm)
	for _, seg := range []string{"test", "tests", "__tests__", "spec", "specs"} {
		if hasPathSegment(low, seg) {
			return true
		}
	}
	base := path.Base(norm)
	lowBase := strings.ToLower(base)
	return strings.HasSuffix(lowBase, "_test.go") ||
		strings.HasSuffix(lowBase, "_test.rs") ||
		strings.HasSuffix(lowBase, "_test.py") ||
		(strings.HasPrefix(lowBase, "test_") && strings.HasSuffix(lowBase, ".py")) ||
		strings.Contains(lowBase, ".test.") ||
		strings.Contains(lowBase, ".spec.") ||
		strings.HasSuffix(base, "Test.php") ||
		strings.HasSuffix(lowBase, "_test.php")
}

func hasOnlyCommentsUntilCloseBrace(lines []gitdiff.AddedLine, openIdx int, lang funcLang, lex *braceLexState) bool {
	cur := lines[openIdx]
	for j := openIdx + 1; j < len(lines) && j <= openIdx+8; j++ {
		next := lines[j]
		if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
			return false
		}
		clean := lex.scanBraceLine(next.Text, lang)
		if testEmptyCloseRe.MatchString(clean) {
			return true
		}
		if strings.TrimSpace(clean) != "" {
			return false
		}
	}
	return false
}

func matchEmptyJSTest(lines []gitdiff.AddedLine, idx int) string {
	var lex braceLexState
	clean := lex.scanBraceLine(lines[idx].Text, langTSJS)
	if testEmptyJSSingleRe.MatchString(clean) {
		return "empty JS/TS test block has no assertions or behavior"
	}
	if testEmptyJSOpenRe.MatchString(clean) && hasOnlyCommentsUntilCloseBrace(lines, idx, langTSJS, &lex) {
		return "empty JS/TS test block has no assertions or behavior"
	}
	return ""
}

func matchEmptyGoTest(lines []gitdiff.AddedLine, idx int) string {
	var lex braceLexState
	clean := lex.scanBraceLine(lines[idx].Text, langGo)
	if testEmptyGoSingleRe.MatchString(clean) || testEmptyGoSubSigRe.MatchString(clean) {
		return "empty Go test function has no assertions or behavior"
	}
	if (testEmptyGoOpenRe.MatchString(clean) || testEmptyGoSubOpRe.MatchString(clean)) &&
		hasOnlyCommentsUntilCloseBrace(lines, idx, langGo, &lex) {
		return "empty Go test function has no assertions or behavior"
	}
	return ""
}

func matchEmptyRustTest(lines []gitdiff.AddedLine, idx int) string {
	cur := lines[idx]
	var attrLex braceLexState
	clean := attrLex.scanBraceLine(cur.Text, langRust)
	if !testEmptyRustAttrRe.MatchString(clean) {
		return ""
	}
	for j := idx + 1; j < len(lines) && j <= idx+5; j++ {
		next := lines[j]
		if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
			return ""
		}
		var sigLex braceLexState
		nClean := strings.TrimSpace(sigLex.scanBraceLine(next.Text, langRust))
		if nClean == "" || strings.HasPrefix(nClean, "#[") {
			continue
		}
		m := testEmptyRustSigRe.FindStringSubmatch(nClean)
		if m == nil {
			return ""
		}
		tail := strings.TrimSpace(m[1])
		if tail == "}" {
			return "empty Rust #[test] function has no assertions or behavior"
		}
		if tail == "" && hasOnlyCommentsUntilCloseBrace(lines, j, langRust, &sigLex) {
			return "empty Rust #[test] function has no assertions or behavior"
		}
		return ""
	}
	return ""
}

func matchEmptyPythonTest(lines []gitdiff.AddedLine, idx int, repoDir string, diskCache map[string][]string) string {
	cur := lines[idx]
	noComment := StripHashComments(cur.Text)
	if testEmptyPySingleRe.MatchString(noComment) {
		return "empty Python test function has no assertions or behavior"
	}
	if !testEmptyPyOpenRe.MatchString(noComment) {
		return ""
	}
	defIndent := pyIndentWidth(cur.Text)
	sawPass := false
	passLine := 0
	for j := idx + 1; j < len(lines) && j <= idx+6; j++ {
		next := lines[j]
		if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
			break
		}
		nClean := StripHashComments(next.Text)
		trimmed := strings.TrimSpace(nClean)
		if trimmed == "" {
			continue
		}
		indent := pyIndentWidth(next.Text)
		if indent <= defIndent {
			break
		}
		if !sawPass && (trimmed == "pass" || trimmed == "...") {
			sawPass = true
			passLine = next.Line
			continue
		}
		return ""
	}
	if !sawPass {
		return ""
	}
	if strings.TrimSpace(repoDir) != "" && hasFollowingIndentedPyLine(repoDir, cur.Path, passLine, defIndent, diskCache) {
		return ""
	}
	return "empty Python test function has no assertions or behavior"
}

func hasFollowingIndentedPyLine(repoDir, relPath string, afterLine, defIndent int, cache map[string][]string) bool {
	fileLines, ok := cache[relPath]
	if !ok {
		loaded, readOK := ReadRepoLines(repoDir, relPath)
		if !readOK {
			cache[relPath] = nil
			return false
		}
		fileLines = loaded
		cache[relPath] = fileLines
	}
	if len(fileLines) == 0 {
		return false
	}
	for ln := afterLine; ln < len(fileLines); ln++ {
		trimmed := strings.TrimSpace(StripHashComments(fileLines[ln]))
		if trimmed == "" {
			continue
		}
		return pyIndentWidth(fileLines[ln]) > defIndent
	}
	return false
}

func matchEmptyPHPTest(lines []gitdiff.AddedLine, idx int) string {
	var lex braceLexState
	clean := strings.TrimSpace(lex.scanBraceLine(lines[idx].Text, langPHP))
	m := testEmptyPHPSigRe.FindStringSubmatch(clean)
	if m == nil {
		return ""
	}
	tail := strings.TrimSpace(m[1])
	if tail == "}" {
		return "empty PHP test method has no assertions or behavior"
	}
	if tail == "" && hasOnlyCommentsUntilCloseBrace(lines, idx, langPHP, &lex) {
		return "empty PHP test method has no assertions or behavior"
	}
	return ""
}
