package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/hooks"
	"github.com/LendYourAI/slophound/internal/ledger"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"github.com/LendYourAI/slophound/internal/prmeta"
	"github.com/LendYourAI/slophound/internal/secrets"
	"github.com/LendYourAI/slophound/internal/slop"
	"github.com/LendYourAI/slophound/internal/syncer"
)

// Version is the Go CLI version reported by `slophound version` (overridable via -ldflags -X).
var Version = "0.3.0"

// Finding represents a normalized check result across all guardrail engines.
type Finding struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

// Summary captures aggregate check metrics and execution metadata.
type Summary struct {
	OK           bool     `json:"ok"`
	FilesChanged int      `json:"files_changed"`
	LinesAdded   int      `json:"lines_added"`
	LinesDeleted int      `json:"lines_deleted"`
	FindingCount int      `json:"finding_count"`
	Stacks       []string `json:"stacks,omitempty"`
	DurationMS   int64    `json:"duration_ms"`
}

// Report is the top-level structured output emitted by `slophound check`.
type Report struct {
	OK       bool      `json:"ok"`
	Summary  Summary   `json:"summary"`
	Findings []Finding `json:"findings"`
}

// App executes CLI commands against configurable streams and environment hooks.
type App struct {
	Stdin           io.Reader
	Stdout          io.Writer
	Stderr          io.Writer
	Runner          board.Runner
	Now             func() time.Time
	StepSummaryPath string
	ColorEnabled    bool
	SelfRoot        string
	WorkDir         string
}

// NewApp creates an App wired to stdout/stderr and standard environment variables.
func NewApp(stdout, stderr io.Writer) *App {
	return &App{
		Stdin:           os.Stdin,
		Stdout:          stdout,
		Stderr:          stderr,
		Runner:          board.ExecRunner{},
		StepSummaryPath: os.Getenv("GITHUB_STEP_SUMMARY"),
		ColorEnabled:    shouldUseColor(stdout),
		SelfRoot:        os.Getenv("SLOPHOUND_ROOT"),
	}
}

func (a *App) boardDeps() board.Deps {
	runner := a.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}
	wd := strings.TrimSpace(a.WorkDir)
	if wd == "" {
		wd = "."
	}
	return board.Deps{
		Runner:  runner,
		Stdout:  a.Stdout,
		Stderr:  a.Stderr,
		WorkDir: wd,
		Now:     a.Now,
	}
}

func (a *App) syncOptions() syncer.Options {
	runner := a.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}
	return syncer.Options{
		Runner:           runner,
		Stdout:           a.Stdout,
		Stderr:           a.Stderr,
		SlophoundVersion: Version,
		SelfRoot:         a.SelfRoot,
	}
}

// Run dispatches a CLI invocation and returns exit code 0, 1, or 2.
func (a *App) Run(args []string) int {
	if len(args) == 0 {
		a.printUsage(a.Stderr)
		return 2
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "-h", "--help", "help":
		a.printUsage(a.Stdout)
		return 0
	case "-V", "--version", "version":
		fmt.Fprintf(a.Stdout, "slophound %s\n", Version)
		return 0
	case "init":
		return syncer.RunInit(rest, a.syncOptions())
	case "sweep":
		return board.RunSweep(rest, a.boardDeps())
	case "claim":
		return board.RunClaim(rest, a.boardDeps())
	case "ping":
		return board.RunPing(rest, a.boardDeps())
	case "pause":
		return board.RunPause(rest, a.boardDeps())
	case "status":
		return board.RunStatus(rest, a.boardDeps())
	case "check":
		return a.runCheck(rest)
	case "pr-meta":
		return prmeta.RunPRMeta(rest, a.Stdin, a.Stdout, a.Stderr)
	case "review-pack":
		return prmeta.RunReviewPack(rest, a.boardDeps())
	case "review-gate":
		return prmeta.RunReviewGate(rest, a.boardDeps())
	case "mcp":
		return a.runMCP(rest)
	case "contract":
		return contract.RunCLI(rest, a.Stdin, a.Stdout, a.Stderr)
	case "verify":
		return ledger.RunCLI(rest, a.Stdout, a.Stderr)
	case "sync":
		return syncer.RunSync(rest, a.syncOptions())
	case "hook":
		return hooks.RunCLI(rest, a.Stdout, a.Stderr)
	case "doctor":
		return a.runDoctor(rest)
	default:
		if strings.HasPrefix(cmd, "-") {
			fmt.Fprintf(a.Stderr, "slophound: unknown option: %s\n", cmd)
		} else {
			fmt.Fprintf(a.Stderr, "slophound: unknown command: %s\n", cmd)
		}
		a.printUsage(a.Stderr)
		return 2
	}
}

func (a *App) printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound <command> [options]

Commands:
  init         Install canonical skills, personas, IDE rules, templates, and .slophound.json
  sweep        Sweep expired status:in-progress (3h) and status:paused-quota (6h) claims
  claim        Sweep stale claims, verify status:ready + unassigned, and claim issue <N>
  ping         Post a /ping heartbeat comment to extend the active lease on issue <N>
  pause        Transition issue <N> to status:paused-quota (6h hold) with handoff notes
  status       Display open task-board issues, remaining TTLs, and PRs awaiting review
  check        Run diff, path/symlink/rename, no-node, secret, anti-slop, and stack-pack guardrails
  pr-meta      Validate PR branch, conventional title, issue link, summary, verification, and CODEOWNERS
  review-pack  Generate a prompt-injection-fenced blind PR review dossier (reviewer != author)
  review-gate  Enforce bounded 3-round AI review convergence and head SHA approval gate
  mcp          Start zero-dependency stdio JSON-RPC 2.0 MCP server for AI tools
  contract     Parse and validate JSON or Issue Form task contracts, path overlaps, and DAG cycles
  verify       Initialize, record, and verify block specification invariants in a ledger
  sync         Sync canonical skills, personas, templates, and stack packs into a target repo
  hook         Install, uninstall, or inspect managed git, Claude, and Cursor hooks
  doctor       Verify git, gh auth, .slophound.json, stack packs, hooks, and MCP config
  version      Show slophound version
  help         Show this help message

Options:
  -h, --help      Show help
  -V, --version   Show version

Exit codes:
  0  Pass
  1  Check, guardrail, or validation failure
  2  Usage, configuration, or runtime error
`)
}

func (a *App) printCheckUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound check [options]

Options:
  --repo-dir <dir>           Target repository directory (default '.')
  --staged                   Check staged index diff (--cached)
  --base <ref>               Base git ref for diff comparison
  --head <ref>               Head git ref for diff comparison
  --range <base..head>       Explicit git diff range
  --skip-paths               Skip path, symlink, size, and no-node checks
  --skip-secrets             Skip secret and sensitive-file checks
  --skip-slop                Skip universal anti-slop checks
  --skip-packs               Skip language stack-pack checks
  --pack <name>              Enable language stack pack (repeatable)
  --allowed <glob>           Override allowed_paths globs (repeatable)
  --protected <glob>         Override protected_paths globs (repeatable)
  --held <glob>              Override held_paths globs (repeatable)
  --max-files <N>            Override max_files limit
  --max-changed-lines <N>    Override max_changed_lines limit
  --format <text|json|github>
                             Output format (default 'text')
  -h, --help                 Show check usage
`)
}

func (a *App) runCheck(args []string) int {
	repoDir := "."
	staged := false
	baseRef := ""
	headRef := ""
	rangeSpec := ""
	skipPaths := false
	skipSecrets := false
	skipSlop := false
	skipPacks := false
	format := "text"

	var allowedSet, protectedSet, heldSet bool
	var cliAllowed, cliProtected, cliHeld, cliPacks []string
	var maxFiles, maxChangedLines int
	var hasMaxFiles, hasMaxChangedLines bool

	requireVal := func(i int, flag string) (string, int, bool) {
		if i+1 >= len(args) {
			fmt.Fprintf(a.Stderr, "slophound check: %s requires a value\n", flag)
			return "", i, false
		}
		return args[i+1], i + 1, true
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			a.printCheckUsage(a.Stdout)
			return 0
		case "--repo-dir":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			repoDir = val
			i = next
		case "--staged":
			staged = true
		case "--base":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			baseRef = val
			i = next
		case "--head":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			headRef = val
			i = next
		case "--range":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			rangeSpec = val
			i = next
		case "--skip-paths":
			skipPaths = true
		case "--skip-secrets":
			skipSecrets = true
		case "--skip-slop":
			skipSlop = true
		case "--skip-packs":
			skipPacks = true
		case "--pack":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			if strings.TrimSpace(val) == "" {
				fmt.Fprintf(a.Stderr, "slophound check: --pack requires a non-empty value\n")
				return 2
			}
			cliPacks = append(cliPacks, val)
			i = next
		case "--allowed":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			allowedSet = true
			if val != "" {
				cliAllowed = append(cliAllowed, val)
			}
			i = next
		case "--protected":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			protectedSet = true
			if val != "" {
				cliProtected = append(cliProtected, val)
			}
			i = next
		case "--held":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			heldSet = true
			if val != "" {
				cliHeld = append(cliHeld, val)
			}
			i = next
		case "--max-files":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			n, err := parsePositiveInt(val)
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound check: --max-files must be a positive integer\n")
				return 2
			}
			maxFiles = n
			hasMaxFiles = true
			i = next
		case "--max-changed-lines":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			n, err := parsePositiveInt(val)
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound check: --max-changed-lines must be a positive integer\n")
				return 2
			}
			maxChangedLines = n
			hasMaxChangedLines = true
			i = next
		case "--format":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			format = val
			i = next
		default:
			fmt.Fprintf(a.Stderr, "slophound check: unknown option: %s\n", arg)
			return 2
		}
	}

	if format != "text" && format != "json" && format != "github" {
		fmt.Fprintf(a.Stderr, "slophound check: invalid --format %q (expected text, json, or github)\n", format)
		return 2
	}

	start := time.Now()
	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
		return 2
	}

	if allowedSet {
		if err := config.ValidateGlobList(cliAllowed, "allowed_paths"); err != nil {
			fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
			return 2
		}
		cfg.AllowedPaths = cliAllowed
	}
	if protectedSet {
		if err := config.ValidateGlobList(cliProtected, "protected_paths"); err != nil {
			fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
			return 2
		}
		cfg.ProtectedPaths = cliProtected
	}
	if heldSet {
		if err := config.ValidateGlobList(cliHeld, "held_paths"); err != nil {
			fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
			return 2
		}
		cfg.HeldPaths = cliHeld
	}
	if hasMaxFiles {
		cfg.MaxFiles = maxFiles
	}
	if hasMaxChangedLines {
		cfg.MaxChangedLines = maxChangedLines
	}

	diffRes, err := gitdiff.Inspect(gitdiff.Options{
		RepoDir:   repoDir,
		Staged:    staged,
		BaseRef:   baseRef,
		HeadRef:   headRef,
		RangeSpec: rangeSpec,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
		return 2
	}

	findings := make([]Finding, 0)
	if !skipPaths {
		for _, v := range gitdiff.Evaluate(diffRes, cfg) {
			findings = append(findings, Finding{
				RuleID:   v.RuleID,
				Severity: "error",
				Path:     v.Path,
				Line:     v.Line,
				Message:  v.Message,
			})
		}
	}
	if !skipSecrets {
		for _, sf := range secrets.Scan(diffRes) {
			findings = append(findings, Finding{
				RuleID:   sf.RuleID,
				Severity: "error",
				Path:     sf.Path,
				Line:     sf.Line,
				Message:  sf.Message,
			})
		}
	}
	if !skipSlop {
		customRules := make([]slop.CustomRuleSpec, 0, len(cfg.CustomRules))
		for _, cr := range cfg.CustomRules {
			customRules = append(customRules, slop.CustomRuleSpec{
				ID:       cr.ID,
				Message:  cr.Message,
				Glob:     cr.Glob,
				Pattern:  cr.Pattern,
				Severity: cr.Severity,
			})
		}
		for _, sf := range slop.ScanWithOptions(diffRes, slop.Options{
			RepoDir:     repoDir,
			CustomRules: customRules,
			GlobMatcher: gitdiff.MatchGlob,
		}) {
			findings = append(findings, Finding{
				RuleID:   sf.RuleID,
				Severity: sf.Severity,
				Path:     sf.Path,
				Line:     sf.Line,
				Message:  sf.Message,
			})
		}
	}

	stacks := config.DetectStacks(repoDir)
	if !skipPacks {
		reg := all.DefaultRegistry()
		for _, name := range cliPacks {
			if _, ok := reg.Lookup(name); !ok {
				fmt.Fprintf(a.Stderr, "slophound check: unknown pack %q\n", name)
				return 2
			}
		}

		var requested []string
		if cfg.Packs != nil {
			requested = append(requested, cfg.Packs...)
		} else {
			requested = append(requested, stacks...)
			if cfg.PHPVanilla != nil && cfg.PHPVanilla.Enabled != nil {
				if *cfg.PHPVanilla.Enabled {
					requested = append(requested, "php-vanilla")
				} else {
					filtered := requested[:0]
					for _, s := range requested {
						if !strings.EqualFold(s, "php-vanilla") {
							filtered = append(filtered, s)
						}
					}
					requested = filtered
				}
			}
		}
		requested = append(requested, cliPacks...)

		seenPacks := make(map[string]bool)
		checkInput := packs.CheckInput{
			RepoDir:        repoDir,
			Diff:           diffRes,
			RequireSHAPins: cfg.RequireSHAPins,
		}
		for _, name := range requested {
			p, ok := reg.Lookup(name)
			if !ok {
				continue
			}
			canonical := p.Name()
			if seenPacks[canonical] {
				continue
			}
			seenPacks[canonical] = true
			var packFindings []packs.Finding
			if ep, hasErr := p.(packs.ErrorPack); hasErr {
				var packErr error
				packFindings, packErr = ep.CheckWithError(checkInput)
				if packErr != nil {
					fmt.Fprintf(a.Stderr, "slophound check: %v\n", packErr)
					return 2
				}
			} else {
				packFindings = p.Check(checkInput)
			}
			for _, pf := range packFindings {
				findings = append(findings, Finding{
					RuleID:   pf.RuleID,
					Severity: pf.Severity,
					Path:     pf.Path,
					Line:     pf.Line,
					Message:  pf.Message,
				})
			}
		}
	}
	ok := len(findings) == 0
	report := Report{
		OK: ok,
		Summary: Summary{
			OK:           ok,
			FilesChanged: len(diffRes.Entries),
			LinesAdded:   diffRes.TotalAdded,
			LinesDeleted: diffRes.TotalDeleted,
			FindingCount: len(findings),
			Stacks:       stacks,
			DurationMS:   time.Since(start).Milliseconds(),
		},
		Findings: findings,
	}

	if err := a.renderReport(report, format); err != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
		return 2
	}

	if !ok {
		return 1
	}
	return 0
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
