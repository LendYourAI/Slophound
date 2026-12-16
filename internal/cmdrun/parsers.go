package cmdrun

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	goPkgOkRe       = regexp.MustCompile(`^ok\s+\S+`)
	goTestFileLine  = regexp.MustCompile(`[^\s:]+\.go:\d+(?::\d+)?:`)
	cargoStatRe     = regexp.MustCompile(`test result:\s+\w+\.\s+(\d+)\s+passed;\s+(\d+)\s+failed;\s+(\d+)\s+ignored`)
	cargoFileLineRe = regexp.MustCompile(`^\s*-->\s+[^\s:]+:\d+:\d+`)
	cargoErrRe      = regexp.MustCompile(`^(?:error(?:\[E\d+\])?|warning(?:\[[^\]]+\])?):`)
	pytestSumRe     = regexp.MustCompile(`(\d+)\s+passed`)
	pytestFailCntRe = regexp.MustCompile(`(\d+)\s+failed`)
	pytestFileRe    = regexp.MustCompile(`[^\s:]+\.py:\d+:`)
	jsTestFilesRe   = regexp.MustCompile(`Test Files\s+(.+)`)
	jsTestsRe       = regexp.MustCompile(`Tests\s+(.+)`)
	jsFileLineRe    = regexp.MustCompile(`[^\s:()]+\.(?:ts|tsx|js|jsx|svelte):\d+(?::\d+)?`)
	genericErrRe    = regexp.MustCompile(`(?i)\b(error|failed|failure|panic|exception|fatal|assertion)\b`)
	genericFileRe   = regexp.MustCompile(`[^\s:()]+:\d+(?::\d+)?`)
	stackFrameRe    = regexp.MustCompile(`^\s*(?:at\s+|/\S+\.(?:go|rs|py|ts|js):\d+|goroutine\s+\d+|\[[0-9a-f]+\]|0x[0-9a-f]+)`)
)

// Compress produces a deterministic pass summary or compressed failure digest within maxTokens.
func Compress(cmd []string, raw string, exitCode int, durationMS int64, logPath string, maxTokens int) (digest string, summary string) {
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	clean := RedactSecrets(StripANSI(raw))
	cmdLabel := formatCmdLabel(cmd)
	toolKind := detectToolKind(cmd, clean)

	if exitCode == 0 {
		counts := extractPassCounts(toolKind, clean)
		if counts != "" {
			summary = fmt.Sprintf("PASS: %s (exit 0, %dms, %s)", cmdLabel, durationMS, counts)
		} else {
			summary = fmt.Sprintf("PASS: %s (exit 0, %dms)", cmdLabel, durationMS)
		}
		return summary, summary
	}

	var kept []string
	switch toolKind {
	case "go":
		kept = compressGoTest(clean)
	case "cargo":
		kept = compressCargo(clean)
	case "js":
		kept = compressJS(clean)
	case "pytest":
		kept = compressPytest(clean)
	default:
		kept = compressFallback(clean)
	}

	kept = deduplicateFrames(kept)
	if len(kept) == 0 {
		kept = compressFallback(clean)
	}

	header := fmt.Sprintf("FAIL: %s (exit %d, %dms)", cmdLabel, exitCode, durationMS)
	footer := ""
	if logPath != "" {
		footer = fmt.Sprintf("Full log: %s", logPath)
	}

	body := fitLinesToTokenBudget(kept, header, footer, maxTokens)
	var b strings.Builder
	b.WriteString(header)
	if body != "" {
		b.WriteByte('\n')
		b.WriteString(body)
	}
	if footer != "" {
		b.WriteByte('\n')
		b.WriteString(footer)
	}
	digest = b.String()
	summary = fmt.Sprintf("%s | %s", header, firstMeaningfulLine(kept))
	if len(summary) > 220 {
		summary = summary[:217] + "..."
	}
	return digest, summary
}

func detectToolKind(cmd []string, clean string) string {
	if len(cmd) > 0 {
		base := strings.ToLower(filepath.Base(cmd[0]))
		for _, ext := range []string{".exe", ".cmd", ".bat"} {
			base = strings.TrimSuffix(base, ext)
		}
		joined := " " + strings.ToLower(strings.Join(cmd, " ")) + " "
		switch {
		case base == "cargo" || strings.Contains(joined, " cargo "):
			return "cargo"
		case base == "go" || strings.Contains(joined, " go test ") || strings.Contains(joined, " go build ") || strings.Contains(joined, " go vet "):
			return "go"
		case base == "pytest" || base == "py.test" || strings.Contains(joined, " pytest "):
			return "pytest"
		case base == "vitest" || base == "jest" || base == "npm" || base == "pnpm" || base == "npx":
			return "js"
		}
	}
	switch {
	case strings.Contains(clean, "--- FAIL:") || strings.Contains(clean, "=== RUN"):
		return "go"
	case strings.Contains(clean, "test result:") || strings.Contains(clean, "error[E"):
		return "cargo"
	case strings.Contains(clean, "short test summary info") || strings.Contains(clean, "=== FAILURES ==="):
		return "pytest"
	case strings.Contains(clean, "Test Files") || strings.Contains(clean, "FAIL "):
		return "js"
	default:
		return "generic"
	}
}

func extractPassCounts(kind, clean string) string {
	lines := strings.Split(clean, "\n")
	switch kind {
	case "go":
		pkgs := 0
		passedTests := 0
		for _, ln := range lines {
			tr := strings.TrimSpace(ln)
			if goPkgOkRe.MatchString(tr) {
				pkgs++
			}
			if strings.HasPrefix(tr, "--- PASS:") {
				passedTests++
			}
		}
		if pkgs > 0 && passedTests > 0 {
			return fmt.Sprintf("%d packages, %d tests passed", pkgs, passedTests)
		}
		if pkgs > 0 {
			return fmt.Sprintf("%d packages passed", pkgs)
		}
	case "cargo":
		passed, ignored := 0, 0
		matched := false
		for _, ln := range lines {
			if m := cargoStatRe.FindStringSubmatch(ln); m != nil {
				p, _ := strconv.Atoi(m[1])
				ig, _ := strconv.Atoi(m[3])
				passed += p
				ignored += ig
				matched = true
			}
		}
		if matched {
			return fmt.Sprintf("%d passed, %d ignored", passed, ignored)
		}
	case "pytest":
		for i := len(lines) - 1; i >= 0; i-- {
			if m := pytestSumRe.FindStringSubmatch(lines[i]); m != nil {
				return m[1] + " passed"
			}
		}
	case "js":
		for _, ln := range lines {
			if m := jsTestsRe.FindStringSubmatch(ln); m != nil {
				return strings.TrimSpace(m[1])
			}
			if m := jsTestFilesRe.FindStringSubmatch(ln); m != nil {
				return strings.TrimSpace(m[1])
			}
		}
	}
	return ""
}

func compressGoTest(clean string) []string {
	lines := strings.Split(clean, "\n")
	var out []string
	inFailBlock := false
	for _, raw := range lines {
		tr := strings.TrimSpace(raw)
		if tr == "" {
			continue
		}
		if strings.HasPrefix(tr, "=== RUN") || strings.HasPrefix(tr, "=== PAUSE") || strings.HasPrefix(tr, "=== CONT") ||
			strings.HasPrefix(tr, "--- PASS:") || strings.HasPrefix(tr, "--- SKIP:") || goPkgOkRe.MatchString(tr) ||
			strings.HasPrefix(tr, "?   \t") {
			inFailBlock = false
			continue
		}
		if strings.HasPrefix(tr, "--- FAIL:") || strings.HasPrefix(tr, "FAIL\t") || strings.HasPrefix(tr, "FAIL ") || strings.HasPrefix(tr, "panic:") {
			inFailBlock = true
			out = append(out, raw)
			continue
		}
		if strings.HasPrefix(tr, "# ") || goTestFileLine.MatchString(tr) || (inFailBlock && !strings.HasPrefix(tr, "PASS")) {
			if !strings.HasPrefix(tr, "FAIL") || strings.Contains(tr, "\t") {
				out = append(out, raw)
			}
		} else if genericErrRe.MatchString(tr) {
			out = append(out, raw)
		}
	}
	return out
}

func compressCargo(clean string) []string {
	lines := strings.Split(clean, "\n")
	var out []string
	inFailureSection := false
	for _, raw := range lines {
		tr := strings.TrimSpace(raw)
		if tr == "" {
			continue
		}
		if strings.HasPrefix(tr, "Compiling ") || strings.HasPrefix(tr, "Downloading ") ||
			strings.HasPrefix(tr, "Downloaded ") || strings.HasPrefix(tr, "Fresh ") ||
			strings.HasPrefix(tr, "Checking ") || strings.HasPrefix(tr, "Finished ") ||
			strings.HasPrefix(tr, "Running ") || strings.HasPrefix(tr, "Locking ") ||
			(strings.HasPrefix(tr, "test ") && strings.HasSuffix(tr, "... ok")) ||
			(strings.HasPrefix(tr, "test ") && strings.HasSuffix(tr, "... ignored")) {
			continue
		}
		if tr == "failures:" {
			inFailureSection = true
			out = append(out, raw)
			continue
		}
		if strings.HasPrefix(tr, "test result: FAILED") || cargoErrRe.MatchString(tr) || cargoFileLineRe.MatchString(raw) ||
			strings.HasPrefix(tr, "panicked at") || strings.HasPrefix(tr, "assertion ") || strings.HasPrefix(tr, "left:") ||
			strings.HasPrefix(tr, "right:") || (strings.HasPrefix(tr, "test ") && strings.Contains(tr, "FAILED")) {
			out = append(out, raw)
			continue
		}
		if inFailureSection {
			out = append(out, raw)
		}
	}
	return out
}

func compressJS(clean string) []string {
	lines := strings.Split(clean, "\n")
	var out []string
	inFail := false
	for _, raw := range lines {
		tr := strings.TrimSpace(raw)
		if tr == "" {
			continue
		}
		if strings.HasPrefix(tr, "✓") || strings.HasPrefix(tr, "PASS ") || strings.HasPrefix(tr, "RUN  v") {
			inFail = false
			continue
		}
		if strings.HasPrefix(tr, "FAIL ") || strings.HasPrefix(tr, "FAIL\t") || strings.HasPrefix(tr, "● ") ||
			strings.HasPrefix(tr, "AssertionError") || strings.HasPrefix(tr, "Expected:") || strings.HasPrefix(tr, "Received:") ||
			strings.HasPrefix(tr, "Error:") || jsFileLineRe.MatchString(tr) || jsTestsRe.MatchString(tr) || jsTestFilesRe.MatchString(tr) {
			inFail = true
			out = append(out, raw)
			continue
		}
		if inFail && (strings.HasPrefix(tr, "at ") || strings.HasPrefix(tr, ">") || strings.HasPrefix(tr, "- ") || strings.HasPrefix(tr, "+ ")) {
			out = append(out, raw)
		}
	}
	return out
}

func compressPytest(clean string) []string {
	lines := strings.Split(clean, "\n")
	var out []string
	inFailures := false
	for _, raw := range lines {
		tr := strings.TrimSpace(raw)
		if tr == "" {
			continue
		}
		if strings.HasPrefix(tr, "=== FAILURES ===") || strings.HasPrefix(tr, "=== short test summary info ===") ||
			strings.HasPrefix(tr, "=== ERRORS ===") {
			inFailures = true
			out = append(out, raw)
			continue
		}
		if strings.HasPrefix(tr, "FAILED ") || strings.HasPrefix(tr, "ERROR ") || strings.HasPrefix(tr, "E   ") ||
			pytestFileRe.MatchString(tr) || pytestFailCntRe.MatchString(tr) {
			out = append(out, raw)
			continue
		}
		if inFailures && !strings.HasPrefix(tr, "=== ") {
			out = append(out, raw)
		}
	}
	return out
}

func compressFallback(clean string) []string {
	lines := strings.Split(clean, "\n")
	var nonEmpty []string
	for _, raw := range lines {
		if strings.TrimSpace(raw) != "" {
			nonEmpty = append(nonEmpty, raw)
		}
	}
	if len(nonEmpty) <= 24 {
		return nonEmpty
	}

	var priority []string
	seen := make(map[string]bool)
	for _, raw := range nonEmpty {
		tr := strings.TrimSpace(raw)
		if genericErrRe.MatchString(tr) || genericFileRe.MatchString(tr) {
			if !seen[tr] {
				seen[tr] = true
				priority = append(priority, raw)
			}
		}
	}
	if len(priority) > 0 {
		return priority
	}

	out := make([]string, 0, 22)
	out = append(out, nonEmpty[:10]...)
	out = append(out, fmt.Sprintf("... [%d lines omitted] ...", len(nonEmpty)-20))
	out = append(out, nonEmpty[len(nonEmpty)-10:]...)
	return out
}

func deduplicateFrames(lines []string) []string {
	out := make([]string, 0, len(lines))
	seenFrames := make(map[string]int)
	lastLine := ""
	repeatCount := 0

	flushRepeat := func() {
		if repeatCount > 0 {
			out = append(out, fmt.Sprintf("  ... [previous line repeated %d more time(s)]", repeatCount))
			repeatCount = 0
		}
	}

	for _, ln := range lines {
		tr := strings.TrimSpace(ln)
		if tr == "" {
			continue
		}
		if tr == lastLine {
			repeatCount++
			continue
		}
		flushRepeat()
		lastLine = tr

		if stackFrameRe.MatchString(ln) {
			seenFrames[tr]++
			if seenFrames[tr] > 1 {
				if seenFrames[tr] == 2 {
					out = append(out, "  ... [duplicate stack frame omitted]")
				}
				continue
			}
		}
		out = append(out, ln)
	}
	flushRepeat()
	return out
}

func fitLinesToTokenBudget(lines []string, header, footer string, maxTokens int) string {
	overhead := len(header) + 2
	if footer != "" {
		overhead += len(footer) + 1
	}
	budgetChars := maxTokens*4 - overhead
	if budgetChars <= 0 {
		return ""
	}

	joined := strings.Join(lines, "\n")
	if len(joined) <= budgetChars {
		return joined
	}

	var b strings.Builder
	omitted := 0
	for i, ln := range lines {
		addition := ln
		if b.Len() > 0 {
			addition = "\n" + ln
		}
		// Reserve space for truncation suffix when remaining lines exist.
		reserve := 0
		if i < len(lines)-1 {
			reserve = 40
		}
		if b.Len()+len(addition)+reserve > budgetChars {
			if b.Len() == 0 {
				avail := budgetChars - 40
				if avail < 12 {
					avail = budgetChars
				}
				b.WriteString(truncateUTF8Line(ln, avail))
				omitted = len(lines) - (i + 1)
			} else {
				omitted = len(lines) - i
			}
			break
		}
		b.WriteString(addition)
	}
	if omitted > 0 {
		notice := fmt.Sprintf("... [%d more line(s) truncated]", omitted)
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(notice)
	}
	return b.String()
}

func truncateUTF8Line(s string, maxBytes int) string {
	if maxBytes <= 3 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	limit := maxBytes - 3
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + "..."
}

func formatCmdLabel(cmd []string) string {
	if len(cmd) == 0 {
		return ""
	}
	s := strings.Join(cmd, " ")
	if len(s) > 80 {
		return s[:77] + "..."
	}
	return s
}

func firstMeaningfulLine(lines []string) string {
	for _, ln := range lines {
		if t := strings.TrimSpace(ln); t != "" {
			return t
		}
	}
	return "command failed"
}
