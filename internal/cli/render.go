package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (a *App) renderCheckReport(repoDir string, report Report, format, sarifOut string) error {
	if sarifOut != "" {
		if err := writeSARIFFile(repoDir, sarifOut, report); err != nil {
			return err
		}
	}
	if format == "sarif" {
		return a.renderSARIF(report, repoDir)
	}
	return a.renderReport(report, format)
}

func (a *App) renderReport(report Report, format string) error {
	switch format {
	case "text":
		a.renderText(report)
		return nil
	case "json":
		return a.renderJSON(report)
	case "github":
		return a.renderGitHub(report)
	case "sarif":
		return a.renderSARIF(report, a.WorkDir)
	default:
		return fmt.Errorf("unsupported format %q", format)
	}
}

func (a *App) renderText(report Report) {
	for _, f := range report.Findings {
		loc := formatLocation(f.Path, f.Line)
		if loc != "" {
			fmt.Fprintf(a.Stdout, "[%s] %s — %s\n", f.RuleID, loc, f.Message)
		} else {
			fmt.Fprintf(a.Stdout, "[%s] %s\n", f.RuleID, f.Message)
		}
	}

	if report.ActiveTask != nil {
		allowed := "default"
		if len(report.ActiveTask.AllowedPaths) > 0 {
			allowed = strings.Join(report.ActiveTask.AllowedPaths, ",")
		}
		fmt.Fprintf(
			a.Stdout,
			"slophound check: active-task=#%d branch=%s allowed=%s\n",
			report.ActiveTask.Issue,
			sanitizeOneLine(report.ActiveTask.Branch),
			sanitizeOneLine(allowed),
		)
	}

	statusLabel := "PASS"
	if !report.OK {
		statusLabel = "FAIL"
	}
	if a.ColorEnabled {
		if report.OK {
			statusLabel = "\x1b[32mPASS\x1b[0m"
		} else {
			statusLabel = "\x1b[31mFAIL\x1b[0m"
		}
	}

	stackStr := "none"
	if len(report.Summary.Stacks) > 0 {
		stackStr = strings.Join(report.Summary.Stacks, ",")
	}
	fmt.Fprintf(
		a.Stdout,
		"slophound check: %s | files=%d (+%d/-%d) | stacks=%s | findings=%d | %dms\n",
		statusLabel,
		report.Summary.FilesChanged,
		report.Summary.LinesAdded,
		report.Summary.LinesDeleted,
		stackStr,
		report.Summary.FindingCount,
		report.Summary.DurationMS,
	)
}

func (a *App) renderJSON(report Report) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func (a *App) renderGitHub(report Report) error {
	for _, f := range report.Findings {
		var props []string
		if f.Path != "" {
			props = append(props, "file="+escapeGitHubProperty(f.Path))
		}
		if f.Line > 0 {
			props = append(props, "line="+strconv.Itoa(f.Line))
		}
		props = append(props, "title="+escapeGitHubProperty("["+f.RuleID+"]"))
		fmt.Fprintf(a.Stdout, "::error %s::%s\n", strings.Join(props, ","), escapeGitHubData(f.Message))
	}

	if summaryPath := strings.TrimSpace(a.StepSummaryPath); summaryPath != "" {
		if err := appendStepSummary(summaryPath, report); err != nil {
			return fmt.Errorf("write GITHUB_STEP_SUMMARY: %w", err)
		}
	}
	return nil
}

func appendStepSummary(summaryPath string, report Report) error {
	if err := os.MkdirAll(filepath.Dir(summaryPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(summaryPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	status := "PASS"
	if !report.OK {
		status = "FAIL"
	}
	stacks := "none"
	if len(report.Summary.Stacks) > 0 {
		stacks = strings.Join(report.Summary.Stacks, ", ")
	}

	var b strings.Builder
	b.WriteString("### Slophound Check Summary\n\n")
	b.WriteString("| Metric | Value |\n")
	b.WriteString("|---|---|\n")
	fmt.Fprintf(&b, "| Status | %s |\n", status)
	fmt.Fprintf(&b, "| Files changed | %d |\n", report.Summary.FilesChanged)
	fmt.Fprintf(&b, "| Lines changed | +%d / -%d |\n", report.Summary.LinesAdded, report.Summary.LinesDeleted)
	fmt.Fprintf(&b, "| Detected stacks | %s |\n", escapeMarkdownCell(stacks))
	if report.ActiveTask != nil {
		fmt.Fprintf(&b, "| Active task | #%d (`%s`) |\n", report.ActiveTask.Issue, escapeMarkdownCell(report.ActiveTask.Branch))
	}
	fmt.Fprintf(&b, "| Findings | %d |\n", report.Summary.FindingCount)
	fmt.Fprintf(&b, "| Duration | %dms |\n", report.Summary.DurationMS)

	if len(report.Findings) > 0 {
		b.WriteString("\n| Rule | Location | Message |\n")
		b.WriteString("|---|---|---|\n")
		for _, finding := range report.Findings {
			loc := formatLocation(finding.Path, finding.Line)
			if loc == "" {
				loc = "-"
			}
			fmt.Fprintf(
				&b,
				"| `%s` | `%s` | %s |\n",
				escapeMarkdownCell(finding.RuleID),
				escapeMarkdownCell(loc),
				escapeMarkdownCell(finding.Message),
			)
		}
	}
	b.WriteString("\n")

	_, err = io.WriteString(f, b.String())
	return err
}

func formatLocation(path string, line int) string {
	if path == "" {
		return ""
	}
	if line > 0 {
		return fmt.Sprintf("%s:%d", path, line)
	}
	return path
}

func escapeGitHubData(s string) string {
	s = strings.ReplaceAll(s, "%", "%25")
	s = strings.ReplaceAll(s, "\r", "%0D")
	s = strings.ReplaceAll(s, "\n", "%0A")
	return s
}

func escapeGitHubProperty(s string) string {
	s = escapeGitHubData(s)
	s = strings.ReplaceAll(s, ":", "%3A")
	s = strings.ReplaceAll(s, ",", "%2C")
	return s
}

func escapeMarkdownCell(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}

func parsePositiveInt(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid positive integer %q", raw)
	}
	return n, nil
}

func shouldUseColor(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
