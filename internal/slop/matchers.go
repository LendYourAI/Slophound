package slop

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"path"
	"strings"
)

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

func matchSilence(normPath, text string) string {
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
	if silenceRustAllRe.MatchString(text) {
		isRust := strings.HasSuffix(strings.ToLower(normPath), ".rs")
		var candidate, noComments string
		if isRust {
			candidate = StripRustLiterals(text)
			noComments = StripRustSlashComments(candidate)
		} else {
			candidate = StripQuotedLiterals(text)
			noComments = StripLineComments(candidate)
		}
		if silenceRustAllRe.MatchString(noComments) {
			if m := silenceRustAllRe.FindStringSubmatch(candidate); m != nil && !rustJustifyRe.MatchString(m[1]) {
				return "unjustified #[allow(warnings)] without inline '// <reason>'"
			}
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

func matchTestSkip(normPath, text string) string {
	// Strip quoted strings so regex/string literals do not self-trigger,
	// and strip // comments while keeping Rust #[ignore] and lifetimes intact.
	if strings.HasSuffix(strings.ToLower(normPath), ".rs") {
		noComment := StripRustSlashComments(text)
		noStr := StripRustLiterals(noComment)
		if testSkipRustRe.MatchString(noStr) {
			return "skipped Rust test (#[ignore])"
		}
		return ""
	}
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

	if swallowCatchOpenRe.MatchString(noComment) {
		for j := idx + 1; j < len(lines) && j <= idx+6; j++ {
			next := lines[j]
			if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
				break
			}
			nextClean := stripJSONCComments(next.Text)
			nextNoComment := StripSlashSlashComments(StripQuotedLiterals(nextClean))
			if swallowCloseBraceRe.MatchString(nextNoComment) {
				return "empty catch block swallows errors"
			}
			if strings.TrimSpace(nextClean) != "" {
				break
			}
		}
	}

	if swallowExceptOpenRe.MatchString(noStr) {
		for j := idx + 1; j < len(lines) && j <= idx+6; j++ {
			next := lines[j]
			if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
				break
			}
			nextNoHash := StripHashComments(StripQuotedLiterals(next.Text))
			if swallowPassOnlyRe.MatchString(nextNoHash) {
				return "empty except block swallows errors"
			}
			if strings.TrimSpace(nextNoHash) != "" {
				break
			}
		}
	}
	return ""
}

func matchDebug(normPath, text string) string {
	var noComment string
	if strings.HasSuffix(strings.ToLower(normPath), ".rs") {
		noComment = StripRustLiterals(StripRustSlashComments(text))
	} else {
		noStr := StripQuotedLiterals(text)
		noComment = StripLineComments(noStr)
	}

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
