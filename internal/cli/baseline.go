package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/audit"
	"github.com/LendYourAI/slophound/internal/gitdiff"
)

type baselineCLIOpts struct {
	repoDir  string
	filePath string
	format   string
	packs    []string
}

func (a *App) printBaselineUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound baseline <create|check|status> [options]

Freeze legacy repository findings via SHA256 fingerprints without storing raw secrets.

Subcommands:
  create   Scan tracked files and atomically write .slophound-baseline.json
  check    Verify zero unbaselined findings exist (exit 1 on new slop/secrets)
  status   Show baseline entry counts, matched findings, and stale entries

Options:
  --file <path>         Baseline file path (default '.slophound-baseline.json')
  --repo-dir <dir>      Target repository directory (default '.')
  --pack <name>         Enable language stack pack (repeatable)
  --format <text|json>  Output format (default 'text')
  -h, --help            Show baseline usage
`)
}

func (a *App) runBaseline(args []string) int {
	if len(args) == 0 {
		a.printBaselineUsage(a.Stderr)
		return 2
	}
	sub := args[0]
	if sub == "-h" || sub == "--help" || sub == "help" {
		a.printBaselineUsage(a.Stdout)
		return 0
	}
	if sub != "create" && sub != "check" && sub != "status" {
		fmt.Fprintf(a.Stderr, "slophound baseline: unknown subcommand %q (expected create, check, or status)\n", sub)
		a.printBaselineUsage(a.Stderr)
		return 2
	}

	parsed, code := a.parseBaselineFlags(sub, args[1:])
	if code >= 0 {
		return code
	}

	resolvedDir := resolveCLIRepoDir(a.WorkDir, parsed.repoDir)
	nowFn := a.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	opts := audit.Options{
		RepoDir:      resolvedDir,
		Packs:        parsed.packs,
		BaselinePath: parsed.filePath,
	}

	switch sub {
	case "create":
		return a.execBaselineCreate(opts, parsed.format, nowFn())
	case "check":
		return a.execBaselineCheck(opts, parsed.format)
	case "status":
		return a.execBaselineStatus(opts, parsed.format)
	default:
		return 2
	}
}

func (a *App) parseBaselineFlags(sub string, rest []string) (baselineCLIOpts, int) {
	out := baselineCLIOpts{
		repoDir:  ".",
		filePath: audit.DefaultBaselineFile,
		format:   "text",
	}
	requireVal := func(i int, flag string) (string, int, bool) {
		if i+1 >= len(rest) {
			fmt.Fprintf(a.Stderr, "slophound baseline %s: %s requires a value\n", sub, flag)
			return "", i, false
		}
		return rest[i+1], i + 1, true
	}

	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		switch {
		case arg == "-h" || arg == "--help":
			a.printBaselineUsage(a.Stdout)
			return out, 0
		case arg == "--file":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return out, 2
			}
			out.filePath = val
			i = next
		case strings.HasPrefix(arg, "--file="):
			out.filePath = strings.TrimPrefix(arg, "--file=")
		case arg == "--repo-dir":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return out, 2
			}
			out.repoDir = val
			i = next
		case strings.HasPrefix(arg, "--repo-dir="):
			out.repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--pack":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return out, 2
			}
			if strings.TrimSpace(val) == "" {
				fmt.Fprintf(a.Stderr, "slophound baseline %s: --pack requires a non-empty value\n", sub)
				return out, 2
			}
			out.packs = append(out.packs, val)
			i = next
		case strings.HasPrefix(arg, "--pack="):
			val := strings.TrimPrefix(arg, "--pack=")
			if strings.TrimSpace(val) == "" {
				fmt.Fprintf(a.Stderr, "slophound baseline %s: --pack requires a non-empty value\n", sub)
				return out, 2
			}
			out.packs = append(out.packs, val)
		case arg == "--format":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return out, 2
			}
			out.format = val
			i = next
		case strings.HasPrefix(arg, "--format="):
			out.format = strings.TrimPrefix(arg, "--format=")
		default:
			fmt.Fprintf(a.Stderr, "slophound baseline %s: unknown option: %s\n", sub, arg)
			return out, 2
		}
	}

	if out.format != "text" && out.format != "json" {
		fmt.Fprintf(a.Stderr, "slophound baseline %s: invalid --format %q (expected text or json)\n", sub, out.format)
		return out, 2
	}
	return out, -1
}

func (a *App) execBaselineCreate(opts audit.Options, format string, now time.Time) int {
	b, target, err := audit.CreateBaseline(opts, now)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound baseline create: %v\n", err)
		return 2
	}
	if format == "json" {
		if err := writeIndentedJSON(a.Stdout, b); err != nil {
			fmt.Fprintf(a.Stderr, "slophound baseline create: %v\n", err)
			return 2
		}
		return 0
	}
	fmt.Fprintf(a.Stdout, "slophound baseline create: wrote %d fingerprint entries to %s\n", len(b.Entries), target)
	return 0
}

func (a *App) execBaselineCheck(opts audit.Options, format string) int {
	st, err := audit.EvaluateBaseline(opts)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound baseline check: %v\n", err)
		return 2
	}
	if format == "json" {
		if err := writeIndentedJSON(a.Stdout, st); err != nil {
			fmt.Fprintf(a.Stderr, "slophound baseline check: %v\n", err)
			return 2
		}
	} else if !st.Exists {
		fmt.Fprintf(a.Stderr, "slophound baseline check: baseline file not found: %s\n", st.File)
	} else {
		for _, f := range st.Unbaselined {
			loc := formatLocation(f.Path, f.Line)
			if loc != "" {
				fmt.Fprintf(a.Stdout, "[%s] %s — %s\n", f.RuleID, loc, f.Message)
			} else {
				fmt.Fprintf(a.Stdout, "[%s] %s\n", f.RuleID, f.Message)
			}
		}
		label := "PASS"
		if st.ActiveFindings > 0 {
			label = "FAIL"
		}
		fmt.Fprintf(
			a.Stdout,
			"slophound baseline check: %s | score=%d/100 | active=%d | baselined=%d | stale=%d\n",
			label, st.Score, st.ActiveFindings, st.BaselinedMatched, st.StaleEntries,
		)
	}
	if !st.Exists || st.ActiveFindings > 0 {
		return 1
	}
	return 0
}

func (a *App) execBaselineStatus(opts audit.Options, format string) int {
	st, err := audit.EvaluateBaseline(opts)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound baseline status: %v\n", err)
		return 2
	}
	if format == "json" {
		if err := writeIndentedJSON(a.Stdout, st); err != nil {
			fmt.Fprintf(a.Stderr, "slophound baseline status: %v\n", err)
			return 2
		}
		return 0
	}
	if !st.Exists {
		fmt.Fprintf(a.Stdout, "slophound baseline status: none (no file at %s)\n", st.File)
		return 0
	}
	fmt.Fprintf(
		a.Stdout,
		"slophound baseline status: file=%s | entries=%d (budget=%d) | matched=%d | stale=%d | active=%d | score=%d/100 (raw=%d/100)\n",
		st.File, st.EntryCount, st.TotalBudget, st.BaselinedMatched, st.StaleEntries, st.ActiveFindings, st.Score, st.RawScore,
	)
	return 0
}

func applyCheckBaseline(repoDir string, findings []Finding, diffRes *gitdiff.DiffResult, baselinePath string, noBaseline bool) ([]Finding, error) {
	if noBaseline || len(findings) == 0 {
		if noBaseline {
			return findings, nil
		}
		if strings.TrimSpace(baselinePath) != "" {
			if _, found, err := audit.LoadBaseline(repoDir, baselinePath); err != nil {
				return nil, err
			} else if !found {
				return nil, fmt.Errorf("baseline file not found: %s", baselinePath)
			}
		}
		return findings, nil
	}

	explicit := strings.TrimSpace(baselinePath) != ""
	rel := strings.TrimSpace(baselinePath)
	if rel == "" {
		rel = audit.DefaultBaselineFile
	}
	b, found, err := audit.LoadBaseline(repoDir, rel)
	if err != nil {
		return nil, err
	}
	if explicit && !found {
		return nil, fmt.Errorf("baseline file not found: %s", baselinePath)
	}
	if !found {
		return findings, nil
	}

	in := make([]audit.Finding, 0, len(findings))
	for _, f := range findings {
		in = append(in, audit.Finding{
			RuleID:   f.RuleID,
			Severity: f.Severity,
			Path:     f.Path,
			Line:     f.Line,
			Message:  f.Message,
		})
	}
	filtered, _, _ := audit.FilterFindings(in, b, audit.LineLookupFromDiff(diffRes), repoDir)
	out := make([]Finding, 0, len(filtered))
	for _, f := range filtered {
		out = append(out, Finding{
			RuleID:   f.RuleID,
			Severity: f.Severity,
			Path:     f.Path,
			Line:     f.Line,
			Message:  f.Message,
		})
	}
	return out, nil
}
