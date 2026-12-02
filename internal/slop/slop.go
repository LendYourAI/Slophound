package slop

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

// Finding represents a single universal anti-slop rule violation.
type Finding struct {
	RuleID   string
	Severity string
	Path     string
	Line     int
	Message  string
}

// Options configures ScanWithOptions behavior.
type Options struct {
	RepoDir string
}

var (
	// Construct conflict regexes without literal 7-char markers so self-scans stay clean.
	conflictStartRe = regexp.MustCompile("^<{7}(?:\\s|$)")
	conflictMidRe   = regexp.MustCompile("^={7}$")
	conflictEndRe   = regexp.MustCompile("^>{7}(?:\\s|$)")

	stubSlashOmitRe       = regexp.MustCompile(`(?i)(?:^|\s)//\s*\.{3,}\s*(?:existing|rest\s+of)\b`)
	stubHashOmitRe        = regexp.MustCompile(`(?i)(?:^|\s)#\s*\.{3,}\s*(?:existing|rest\s+of)\b`)
	stubBlockOmitRe       = regexp.MustCompile(`(?i)/\*\s*\.{3,}(?:\s+(?:existing|rest\s+of|omitted|unchanged|more|code|file|methods?|functions?)[^*]*)?\s*\*/`)
	stubTodoImplRe        = regexp.MustCompile(`(?i)(?://|#|/\*\*?|\*)\s*(?:TODO|FIXME)\s*:\s*implement\b`)
	stubPassPlaceholderRe = regexp.MustCompile(`(?i)^\s*pass\s+#.*\bplaceholder\b`)
	stubThrowNotImplRe    = regexp.MustCompile(`(?i)\bthrow\s+new\s+Error\s*\(\s*["'\x60]not\s+implemented[^"'\x60]*["'\x60]\s*\)`)
	stubPyNotImplRe       = regexp.MustCompile(`\braise\s+NotImplementedError(?:\s*\([^)]*\))?(?:\s|$|#)`)

	pyAbstractDecRe = regexp.MustCompile(`^\s*@(?:abc\.)?abstractmethod\b`)
	pyDefRe         = regexp.MustCompile(`^\s*(?:async\s+)?def\s+`)
	pyClassRe       = regexp.MustCompile(`^\s*class\s+([A-Za-z_]\w*)(?:\s*\(([^)]*)\))?\s*:`)

	silenceTSRe       = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*@(ts-ignore|ts-nocheck)\b(.*)$`)
	silenceESLintRe   = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*(eslint-disable(?:-next-line|-line)?)\b(.*)$`)
	silenceBiomeRe    = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*biome-ignore\b(.*)$`)
	silenceTypeIgnRe  = regexp.MustCompile(`(?i)(?:^|\s)#\s*type:\s*ignore\b(.*)$`)
	silenceNoqaRe     = regexp.MustCompile(`(?i)(?:^|\s)#\s*noqa\b(.*)$`)
	silenceNolintRe   = regexp.MustCompile(`(?i)(?:^|\s)//\s*nolint\b(.*)$`)
	silenceRustAllRe  = regexp.MustCompile(`#\[allow\(warnings\)\](.*)$`)
	silencePHPIgnRe   = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*@(phpstan-ignore(?:-next-line|-line)?|psalm-suppress)\b(.*)$`)
	silenceReasonWord = regexp.MustCompile(`[A-Za-z0-9]`)
	eslintReasonRe    = regexp.MustCompile(`--\s*\S+`)
	biomeReasonRe     = regexp.MustCompile(`(?::|--)\s*[A-Za-z0-9]`)
	typeIgnCodeRe     = regexp.MustCompile(`^\s*\[[^\]]*\S[^\]]*\]`)
	noqaCodeRe        = regexp.MustCompile(`^\s*(?::\s*)?[A-Za-z][A-Za-z0-9_,-]*`)
	nolintJustifyRe   = regexp.MustCompile(`(?://|--)\s*\S+|/\*.*\S.*\*/`)
	rustJustifyRe     = regexp.MustCompile(`(?://|--)\s*\S+|/\*.*\S.*\*/`)
	phpJustifyRe      = regexp.MustCompile(`(?:--|//)\s*\S+|\([^)]*\S[^)]*\)`)

	testSkipJSRe     = regexp.MustCompile(`\b(?:it|test|describe)\.skip\s*\(|\b(?:xit|xdescribe)\s*\(`)
	testSkipPyRe     = regexp.MustCompile(`@(?:pytest\.mark\.skip|unittest\.skip)(?:\b|\()`)
	testSkipGoRe     = regexp.MustCompile(`\bt\.Skip\s*\(`)
	testSkipRustRe   = regexp.MustCompile(`#\[ignore(?:\s*\]|\s*=)`)
	testSkipPHPRe    = regexp.MustCompile(`->markTestSkipped\s*\(`)

	swallowCatchSingleRe  = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\)\s*)?\{\s*\}`)
	swallowCatchOpenRe    = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\)\s*)?\{\s*(?://.*)?$`)
	swallowCloseBraceRe   = regexp.MustCompile(`^\s*\}\s*;?\s*(?://.*)?$`)
	swallowExceptSingleRe = regexp.MustCompile(`^\s*except(?:\s+[^:#\n]+)?\s*:\s*(?:pass|\.\.\.)\s*(?:#.*)?$`)
	swallowExceptOpenRe   = regexp.MustCompile(`^\s*except(?:\s+[^:#\n]+)?\s*:\s*(?:#.*)?$`)
	swallowPassOnlyRe     = regexp.MustCompile(`^\s*(?:pass|\.\.\.)\s*(?:#.*)?$`)

	debugDebuggerRe   = regexp.MustCompile(`\bdebugger\s*;|^\s*debugger\s*$`)
	debugBreakpointRe = regexp.MustCompile(`\bbreakpoint\s*\(`)
	debugPdbRe        = regexp.MustCompile(`\bpdb\.set_trace\s*\(`)
	debugPryRe        = regexp.MustCompile(`\bbinding\.pry\b`)
	debugVarDumpRe    = regexp.MustCompile(`\bvar_dump\s*\(`)
	debugDDRe         = regexp.MustCompile(`(?:^|[^.\w$])dd\s*\(`)

	narrationRe = regexp.MustCompile(`(?i)(?:^|\s)(?://|#|\*)\s*(?:added\s+(?:in\s+pr|for\s+(?:issue\s*)?#)|removed\s+(?:old|unused|legacy|in\s+pr)|updated\s+(?:for\s+(?:issue\s*)?#|in\s+pr)|fixed\s+(?:old\s+bug|bug\s*#|in\s+pr)|previously\s+(?:did|was|used|returned|had)|changed\s+(?:in\s+pr|from\s+old))\b`)
)

// Scan inspects newly added diff lines for universal anti-slop patterns.
func Scan(res *gitdiff.DiffResult) []Finding {
	return ScanWithOptions(res, Options{})
}

// ScanWithOptions inspects newly added diff lines with optional repository context.
func ScanWithOptions(res *gitdiff.DiffResult, opts Options) []Finding {
	if res == nil {
		return nil
	}
	return ScanLinesWithRepo(res.AddedLines, opts.RepoDir)
}

// ScanLines inspects a slice of AddedLine records without disk context.
func ScanLines(lines []gitdiff.AddedLine) []Finding {
	return ScanLinesWithRepo(lines, "")
}

// ScanLinesWithRepo inspects AddedLine records, consulting repoDir when needed
// for preceding-line ignore comments or abstract Python class context.
func ScanLinesWithRepo(lines []gitdiff.AddedLine, repoDir string) []Finding {
	var findings []Finding

	for i := 0; i < len(lines); i++ {
		al := lines[i]
		norm := normalizePath(al.Path)
		if isTestdataPath(norm) {
			continue
		}

		// 1. SLOP-CONFLICT (unsuppressible).
		trimmedCR := strings.TrimRight(al.Text, "\r")
		if conflictStartRe.MatchString(trimmedCR) || conflictMidRe.MatchString(trimmedCR) || conflictEndRe.MatchString(trimmedCR) {
			findings = append(findings, Finding{
				RuleID:   "SLOP-CONFLICT",
				Severity: "error",
				Path:     al.Path,
				Line:     al.Line,
				Message:  "leftover merge conflict marker",
			})
		}

		// 2. SLOP-STUB (production paths only).
		if !isNonProdPathForStub(norm) {
			if msg := matchStub(al.Text, repoDir, lines, i); msg != "" {
				if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-STUB") {
					findings = append(findings, Finding{
						RuleID:   "SLOP-STUB",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  msg,
					})
				}
			}
		}

		// Skip prose/docs for code-oriented rules below.
		if isDocsPath(norm) {
			continue
		}

		// 3. SLOP-SILENCE.
		if msg := matchSilence(al.Text); msg != "" {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-SILENCE") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-SILENCE",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  msg,
				})
			}
		}

		// 4. SLOP-TEST-SKIP.
		if msg := matchTestSkip(al.Text); msg != "" {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-TEST-SKIP") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-TEST-SKIP",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  msg,
				})
			}
		}

		// 5. SLOP-SWALLOW (single-line and adjacent added-line pairs).
		if msg := matchSwallow(lines, i); msg != "" {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-SWALLOW") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-SWALLOW",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  msg,
				})
			}
		}

		// 6. SLOP-DEBUG (excluding fixtures and docs).
		if !isFixturesPath(norm) {
			if msg := matchDebug(al.Text); msg != "" {
				if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-DEBUG") {
					findings = append(findings, Finding{
						RuleID:   "SLOP-DEBUG",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  msg,
					})
				}
			}
		}

		// 7. SLOP-NARRATION.
		if narrationRe.MatchString(al.Text) {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-NARRATION") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-NARRATION",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "commit-history narration comment; explain why in code instead",
				})
			}
		}
	}

	return findings
}

func matchStub(text, repoDir string, lines []gitdiff.AddedLine, idx int) string {
	if stubSlashOmitRe.MatchString(text) || stubHashOmitRe.MatchString(text) || stubBlockOmitRe.MatchString(text) {
		return "omission placeholder comment in production code"
	}
	if stubTodoImplRe.MatchString(text) {
		return "unfinished TODO/FIXME implement stub in production code"
	}
	if stubPassPlaceholderRe.MatchString(text) {
		return "placeholder pass statement in production code"
	}
	stripped := StripQuotedLiterals(text)
	if stubThrowNotImplRe.MatchString(text) {
		// Ensure throw new Error("Not implemented") is actual code, not inside a comment.
		noComment := StripLineComments(text)
		if stubThrowNotImplRe.MatchString(noComment) {
			return "unimplemented Error stub in production code"
		}
	}
	if stubPyNotImplRe.MatchString(stripped) {
		noComment := StripLineComments(text)
		if stubPyNotImplRe.MatchString(noComment) && !isPythonAbstractContext(repoDir, lines, idx) {
			return "raise NotImplementedError stub outside abstract base class or interface"
		}
	}
	return ""
}

func isPythonAbstractContext(repoDir string, lines []gitdiff.AddedLine, idx int) bool {
	cur := lines[idx]
	// Collect up to 40 preceding lines from disk if available, else from AddedLines.
	var prevLines []string
	if strings.TrimSpace(repoDir) != "" {
		if fileLines, ok := ReadRepoLines(repoDir, cur.Path); ok && cur.Line > 1 {
			start := cur.Line - 41
			if start < 0 {
				start = 0
			}
			end := cur.Line - 1
			if end > len(fileLines) {
				end = len(fileLines)
			}
			prevLines = fileLines[start:end]
		}
	}
	if len(prevLines) == 0 {
		for j := idx - 1; j >= 0 && cur.Line-lines[j].Line <= 40; j-- {
			if lines[j].Path != cur.Path {
				break
			}
			prevLines = append([]string{lines[j].Text}, prevLines...)
		}
	}

	foundEnclosingDef := pyDefRe.MatchString(cur.Text)
	curIndent := leadingIndent(cur.Text)
	defIndent := curIndent
	checkingDecorators := foundEnclosingDef

	for j := len(prevLines) - 1; j >= 0; j-- {
		ln := prevLines[j]
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingIndent(ln)

		if checkingDecorators {
			if strings.HasPrefix(trimmed, "@") && indent == defIndent {
				if pyAbstractDecRe.MatchString(ln) {
					return true
				}
				continue
			}
			checkingDecorators = false
		}

		if m := pyClassRe.FindStringSubmatch(ln); m != nil && indent < curIndent {
			className := m[1]
			bases := m[2]
			if strings.Contains(bases, "ABC") ||
				strings.Contains(bases, "Protocol") ||
				strings.Contains(bases, "Interface") ||
				strings.Contains(bases, "ABCMeta") ||
				strings.Contains(strings.ToLower(className), "abstract") ||
				strings.Contains(strings.ToLower(className), "interface") {
				return true
			}
			return false
		}

		if pyDefRe.MatchString(ln) {
			if !foundEnclosingDef && indent < curIndent {
				foundEnclosingDef = true
				defIndent = indent
				checkingDecorators = true
				continue
			}
			// Reached an earlier sibling or outer function; stop decorator checks
			// and narrow curIndent to find any enclosing class header.
			if indent < curIndent {
				curIndent = indent
			}
		}
	}
	return false
}

func matchSilence(text string) string {
	if m := silenceTSRe.FindStringSubmatch(text); m != nil {
		if !hasCommentReason(m[2]) {
			return fmt.Sprintf("unjustified @%s suppression; add an explicit reason", m[1])
		}
		return ""
	}
	if m := silenceESLintRe.FindStringSubmatch(text); m != nil {
		rest := trimBlockCommentEnd(m[2])
		if !eslintReasonRe.MatchString(rest) {
			return fmt.Sprintf("unjustified %s suppression; add '-- <reason>'", m[1])
		}
		return ""
	}
	if m := silenceBiomeRe.FindStringSubmatch(text); m != nil {
		rest := trimBlockCommentEnd(m[1])
		if !biomeReasonRe.MatchString(rest) {
			return "unjustified biome-ignore suppression; add ': <reason>' or '-- <reason>'"
		}
		return ""
	}
	if m := silenceTypeIgnRe.FindStringSubmatch(text); m != nil {
		if !typeIgnCodeRe.MatchString(m[1]) {
			return "bare '# type: ignore' without [error-code]"
		}
		return ""
	}
	if m := silenceNoqaRe.FindStringSubmatch(text); m != nil {
		if !noqaCodeRe.MatchString(m[1]) {
			return "bare '# noqa' without rule code"
		}
		return ""
	}
	if m := silenceNolintRe.FindStringSubmatch(text); m != nil {
		if !nolintJustifyRe.MatchString(m[1]) {
			return "bare '//nolint' without '// <reason>' justification"
		}
		return ""
	}
	if m := silenceRustAllRe.FindStringSubmatch(text); m != nil {
		noQuotes := StripQuotedLiterals(text)
		if silenceRustAllRe.MatchString(noQuotes) && !rustJustifyRe.MatchString(m[1]) {
			return "unjustified #[allow(warnings)] without inline '// <reason>'"
		}
		return ""
	}
	if m := silencePHPIgnRe.FindStringSubmatch(text); m != nil {
		rest := trimBlockCommentEnd(m[2])
		if !phpJustifyRe.MatchString(rest) {
			return fmt.Sprintf("unjustified @%s suppression without reason", m[1])
		}
		return ""
	}
	return ""
}

func matchTestSkip(text string) string {
	// Strip quoted strings so regex/string literals do not self-trigger,
	// and strip // comments while keeping Rust #[ignore] intact.
	noStr := StripQuotedLiterals(text)
	noComment := StripSlashSlashComments(noStr)
	if testSkipJSRe.MatchString(noComment) {
		return "skipped JS/TS test marker"
	}
	if testSkipGoRe.MatchString(noComment) {
		return "skipped Go test (t.Skip)"
	}
	if testSkipRustRe.MatchString(noComment) {
		return "skipped Rust test (#[ignore])"
	}
	if testSkipPHPRe.MatchString(noComment) {
		return "skipped PHP test (->markTestSkipped)"
	}
	noPyComment := StripHashComments(noStr)
	if testSkipPyRe.MatchString(noPyComment) {
		return "skipped Python test decorator"
	}
	return ""
}

func matchSwallow(lines []gitdiff.AddedLine, idx int) string {
	cur := lines[idx]
	noStr := StripQuotedLiterals(cur.Text)
	noComment := StripSlashSlashComments(noStr)

	if swallowCatchSingleRe.MatchString(noComment) {
		return "empty catch block swallows errors"
	}
	if swallowExceptSingleRe.MatchString(noStr) {
		return "empty except block swallows errors"
	}

	if idx+1 < len(lines) {
		next := lines[idx+1]
		if next.Path == cur.Path && next.Line == cur.Line+1 {
			nextNoStr := StripQuotedLiterals(next.Text)
			nextNoComment := StripSlashSlashComments(nextNoStr)
			if swallowCatchOpenRe.MatchString(noComment) && swallowCloseBraceRe.MatchString(nextNoComment) {
				return "empty catch block swallows errors"
			}
			if swallowExceptOpenRe.MatchString(noStr) && swallowPassOnlyRe.MatchString(nextNoStr) {
				return "empty except block swallows errors"
			}
		}
	}
	return ""
}

func matchDebug(text string) string {
	noStr := StripQuotedLiterals(text)
	noComment := StripLineComments(noStr)

	switch {
	case debugDebuggerRe.MatchString(noComment):
		return "leftover debugger statement"
	case debugBreakpointRe.MatchString(noComment):
		return "leftover breakpoint() call"
	case debugPdbRe.MatchString(noComment):
		return "leftover pdb.set_trace() call"
	case debugPryRe.MatchString(noComment):
		return "leftover binding.pry call"
	case debugVarDumpRe.MatchString(noComment):
		return "leftover var_dump() call"
	case debugDDRe.MatchString(noComment):
		return "leftover dd() debug call"
	default:
		return ""
	}
}

func hasCommentReason(raw string) bool {
	s := trimBlockCommentEnd(raw)
	s = strings.TrimLeft(s, ":-#/")
	s = strings.TrimSpace(s)
	return silenceReasonWord.MatchString(s)
}

func trimBlockCommentEnd(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, "*/")
	return strings.TrimSpace(s)
}

func leadingIndent(s string) int {
	n := 0
	for n < len(s) && (s[n] == ' ' || s[n] == '\t') {
		n++
	}
	return n
}

func normalizePath(p string) string {
	return strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "./")
}

func hasPathSegment(norm, target string) bool {
	for _, seg := range strings.Split(norm, "/") {
		if seg == target {
			return true
		}
	}
	return false
}

func isTestdataPath(norm string) bool {
	return hasPathSegment(norm, "testdata")
}

func isFixturesPath(norm string) bool {
	return hasPathSegment(norm, "fixtures") || hasPathSegment(norm, "fixture")
}

func isDocsPath(norm string) bool {
	low := strings.ToLower(norm)
	if strings.HasSuffix(low, ".md") || strings.HasSuffix(low, ".mdx") {
		return true
	}
	return hasPathSegment(low, "docs") || hasPathSegment(low, "doc")
}

func isNonProdPathForStub(norm string) bool {
	low := strings.ToLower(norm)
	if isDocsPath(low) {
		return true
	}
	for _, seg := range []string{"tests", "test", "__tests__", "testdata", "examples", "example"} {
		if hasPathSegment(low, seg) {
			return true
		}
	}
	base := path.Base(low)
	if strings.HasSuffix(base, "_test.go") ||
		strings.HasSuffix(base, ".test.ts") ||
		strings.HasSuffix(base, ".spec.ts") ||
		strings.HasSuffix(base, ".test.tsx") ||
		strings.HasSuffix(base, ".spec.tsx") ||
		strings.HasSuffix(base, ".test.js") ||
		strings.HasSuffix(base, ".spec.js") ||
		strings.HasSuffix(base, ".test.jsx") ||
		strings.HasSuffix(base, ".spec.jsx") ||
		strings.HasSuffix(base, "_test.py") ||
		strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") {
		return true
	}
	return false
}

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
