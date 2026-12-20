package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/LendYourAI/slophound/internal/audit"
)

func (a *App) printAuditUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound audit [options]

Scan all tracked non-binary repository files and compute a 0-100 health score.

Options:
  --repo-dir <dir>              Target repository directory (default '.')
  --pack <name>                 Enable language stack pack (repeatable)
  --baseline <file>             Baseline ratchet file (default '.slophound-baseline.json' if present)
  --no-baseline                 Ignore .slophound-baseline.json and report all findings
  --skip-secrets                Skip secret and sensitive-file checks
  --skip-slop                   Skip universal anti-slop checks
  --skip-packs                  Skip language stack-pack checks
  --format <text|json|github|sarif>
                                Output format (default 'text')
  --sarif-out <path>            Write SARIF 2.1.0 output to confined repo path
  -h, --help                    Show audit usage
`)
}

func (a *App) runAudit(args []string) int {
	repoDir := "."
	format := "text"
	sarifOut := ""
	baselinePath := ""
	noBaseline := false
	skipSecrets := false
	skipSlop := false
	skipPacks := false
	var cliPacks []string

	requireVal := func(i int, flag string) (string, int, bool) {
		if i+1 >= len(args) {
			fmt.Fprintf(a.Stderr, "slophound audit: %s requires a value\n", flag)
			return "", i, false
		}
		return args[i+1], i + 1, true
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			a.printAuditUsage(a.Stdout)
			return 0
		case arg == "--repo-dir":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			repoDir = val
			i = next
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--pack":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			if strings.TrimSpace(val) == "" {
				fmt.Fprintln(a.Stderr, "slophound audit: --pack requires a non-empty value")
				return 2
			}
			cliPacks = append(cliPacks, val)
			i = next
		case strings.HasPrefix(arg, "--pack="):
			val := strings.TrimPrefix(arg, "--pack=")
			if strings.TrimSpace(val) == "" {
				fmt.Fprintln(a.Stderr, "slophound audit: --pack requires a non-empty value")
				return 2
			}
			cliPacks = append(cliPacks, val)
		case arg == "--baseline":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			baselinePath = val
			i = next
		case strings.HasPrefix(arg, "--baseline="):
			baselinePath = strings.TrimPrefix(arg, "--baseline=")
		case arg == "--no-baseline":
			noBaseline = true
		case arg == "--skip-secrets":
			skipSecrets = true
		case arg == "--skip-slop":
			skipSlop = true
		case arg == "--skip-packs":
			skipPacks = true
		case arg == "--format":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			format = val
			i = next
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case arg == "--sarif-out":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			if strings.TrimSpace(val) == "" {
				fmt.Fprintln(a.Stderr, "slophound audit: --sarif-out requires a non-empty value")
				return 2
			}
			sarifOut = val
			i = next
		case strings.HasPrefix(arg, "--sarif-out="):
			val := strings.TrimPrefix(arg, "--sarif-out=")
			if strings.TrimSpace(val) == "" {
				fmt.Fprintln(a.Stderr, "slophound audit: --sarif-out requires a non-empty value")
				return 2
			}
			sarifOut = val
		default:
			fmt.Fprintf(a.Stderr, "slophound audit: unknown option: %s\n", arg)
			return 2
		}
	}

	if format != "text" && format != "json" && format != "github" && format != "sarif" {
		fmt.Fprintf(a.Stderr, "slophound audit: invalid --format %q (expected text, json, github, or sarif)\n", format)
		return 2
	}

	resolvedDir := resolveCLIRepoDir(a.WorkDir, repoDir)
	if sarifOut != "" {
		if _, err := confineSARIFOutPath(resolvedDir, sarifOut); err != nil {
			fmt.Fprintf(a.Stderr, "slophound audit: %v\n", err)
			return 2
		}
	}

	rep, err := audit.Run(audit.Options{
		RepoDir:      resolvedDir,
		Packs:        cliPacks,
		BaselinePath: baselinePath,
		NoBaseline:   noBaseline,
		SkipSecrets:  skipSecrets,
		SkipSlop:     skipSlop,
		SkipPacks:    skipPacks,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound audit: %v\n", err)
		return 2
	}

	if err := a.renderAuditReport(resolvedDir, rep, format, sarifOut); err != nil {
		fmt.Fprintf(a.Stderr, "slophound audit: %v\n", err)
		return 2
	}

	if !rep.OK {
		return 1
	}
	return 0
}

func (a *App) renderAuditReport(repoDir string, rep audit.Report, format, sarifOut string) error {
	cliRep := auditToCLIReport(rep)
	if sarifOut != "" {
		if err := writeSARIFFile(repoDir, sarifOut, cliRep); err != nil {
			return err
		}
	}

	switch format {
	case "text":
		a.renderAuditText(rep)
		return nil
	case "json":
		return writeIndentedJSON(a.Stdout, rep)
	case "github":
		return a.renderGitHub(cliRep)
	case "sarif":
		return a.renderSARIF(cliRep, repoDir)
	default:
		return fmt.Errorf("unsupported format %q", format)
	}
}

func (a *App) renderAuditText(rep audit.Report) {
	for _, f := range rep.Findings {
		loc := formatLocation(f.Path, f.Line)
		if loc != "" {
			fmt.Fprintf(a.Stdout, "[%s] %s — %s\n", f.RuleID, loc, f.Message)
		} else {
			fmt.Fprintf(a.Stdout, "[%s] %s\n", f.RuleID, f.Message)
		}
	}

	statusLabel := "PASS"
	if !rep.OK {
		statusLabel = "FAIL"
	}
	if a.ColorEnabled {
		if rep.OK {
			statusLabel = "\x1b[32mPASS\x1b[0m"
		} else {
			statusLabel = "\x1b[31mFAIL\x1b[0m"
		}
	}
	stackStr := "none"
	if len(rep.Summary.Stacks) > 0 {
		stackStr = strings.Join(rep.Summary.Stacks, ",")
	}
	fmt.Fprintf(
		a.Stdout,
		"slophound audit: %s | score=%d/100 | files=%d | lines=%d | stacks=%s | findings=%d | baselined=%d | %dms\n",
		statusLabel,
		rep.Score,
		rep.Summary.FilesScanned,
		rep.Summary.LinesScanned,
		stackStr,
		rep.Summary.FindingCount,
		rep.Summary.BaselinedCount,
		rep.Summary.DurationMS,
	)
	if th := rep.Summary.TestHealth; th != nil && th.TestFiles > 0 {
		fmt.Fprintf(
			a.Stdout,
			"slophound audit: tests=%d files (%d lines) | source=%d files (%d lines) | ratio=%.2fx | regression-files=%d\n",
			th.TestFiles,
			th.TestLines,
			th.SourceFiles,
			th.SourceLines,
			th.TestToSourceRatio,
			len(th.RegressionTestFiles),
		)
		for _, adv := range th.Advisories {
			fmt.Fprintf(a.Stdout, "[ADVISORY] %s\n", adv)
		}
	}
}

func auditToCLIReport(rep audit.Report) Report {
	findings := make([]Finding, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		findings = append(findings, Finding{
			RuleID:   f.RuleID,
			Severity: f.Severity,
			Path:     f.Path,
			Line:     f.Line,
			Message:  f.Message,
		})
	}
	return Report{
		OK: rep.OK,
		Summary: Summary{
			OK:           rep.OK,
			FilesChanged: rep.Summary.FilesScanned,
			LinesAdded:   rep.Summary.LinesScanned,
			FindingCount: rep.Summary.FindingCount,
			Stacks:       rep.Summary.Stacks,
			DurationMS:   rep.Summary.DurationMS,
		},
		Findings: findings,
	}
}
