package cli

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"github.com/LendYourAI/slophound/internal/secrets"
	"github.com/LendYourAI/slophound/internal/slop"
	"io"
	"strings"
	"time"
)

func (a *App) printCheckUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound check [options]

Options:
  --repo-dir <dir>           Target repository directory (default '.')
  --staged                   Check staged index diff (--cached)
  --dirty                    Check staged, unstaged, and untracked files (alias: --worktree)
  --worktree                 Alias for --dirty
  --fast                     Fast hook mode (secrets, conflicts, stub/silence/debug, security path checks)
  --base <ref>               Base git ref for diff comparison
  --head <ref>               Head git ref for diff comparison
  --range <base..head>       Explicit git diff range
  --skip-paths               Skip scope and volume checks (security path/symlink/no-node checks always run)
  --skip-secrets             Skip secret and sensitive-file checks
  --skip-slop                Skip universal anti-slop checks
  --skip-packs               Skip language stack-pack checks
  --pack <name>              Enable language stack pack (repeatable)
  --allowed <glob>           Override allowed_paths globs (repeatable)
  --protected <glob>         Override protected_paths globs (repeatable)
  --held <glob>              Override held_paths globs (repeatable)
  --ignore-active-task       Ignore .slophound/active-task.json branch binding
  --max-files <N>            Override max_files limit
  --max-changed-lines <N>    Override max_changed_lines limit
  --format <text|json|github|sarif>
                             Output format (default 'text')
  --sarif-out <path>         Write SARIF 2.1.0 output to confined repo path
  --baseline <file>          Baseline ratchet file (default '.slophound-baseline.json' if present)
  --no-baseline              Ignore .slophound-baseline.json and report all findings
  -h, --help                 Show check usage
`)
}

func (a *App) runCheck(args []string) int {
	repoDir := "."
	staged := false
	dirty := false
	fast := false
	baseRef := ""
	headRef := ""
	rangeSpec := ""
	skipPaths := false
	skipSecrets := false
	skipSlop := false
	skipPacks := false
	ignoreActiveTask := false
	format := "text"
	sarifOut := ""
	baselinePath := ""
	noBaseline := false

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
		case "--dirty", "--worktree":
			dirty = true
		case "--fast":
			fast = true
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
		case "--ignore-active-task":
			ignoreActiveTask = true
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
		case "--sarif-out":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			if strings.TrimSpace(val) == "" {
				fmt.Fprintln(a.Stderr, "slophound check: --sarif-out requires a non-empty value")
				return 2
			}
			sarifOut = val
			i = next
		case "--baseline":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			baselinePath = val
			i = next
		case "--no-baseline":
			noBaseline = true
		default:
			fmt.Fprintf(a.Stderr, "slophound check: unknown option: %s\n", arg)
			return 2
		}
	}

	if dirty && (staged || baseRef != "" || headRef != "" || rangeSpec != "") {
		fmt.Fprintln(a.Stderr, "slophound check: --dirty/--worktree cannot be combined with --staged, --base, --head, or --range")
		return 2
	}
	if format != "text" && format != "json" && format != "github" && format != "sarif" {
		fmt.Fprintf(a.Stderr, "slophound check: invalid --format %q (expected text, json, github, or sarif)\n", format)
		return 2
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	if sarifOut != "" {
		if _, err := confineSARIFOutPath(repoDir, sarifOut); err != nil {
			fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
			return 2
		}
	}

	start := time.Now()
	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
		return 2
	}

	activeBinding, err := a.applyActiveTaskBinding(repoDir, ignoreActiveTask, allowedSet, &cfg)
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
		Dirty:     dirty,
		BaseRef:   baseRef,
		HeadRef:   headRef,
		RangeSpec: rangeSpec,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
		return 2
	}

	findings := make([]Finding, 0)
	if mvFinding := checkMinVersionFinding(Version, cfg); mvFinding != nil {
		findings = append(findings, *mvFinding)
	}
	for _, v := range gitdiff.EvaluateWithOptions(diffRes, cfg, gitdiff.EvaluateOptions{SkipScopeVolume: skipPaths || fast}) {
		findings = append(findings, Finding{
			RuleID:   v.RuleID,
			Severity: "error",
			Path:     v.Path,
			Line:     v.Line,
			Message:  v.Message,
		})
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
		var customRules []slop.CustomRuleSpec
		if !fast {
			customRules = make([]slop.CustomRuleSpec, 0, len(cfg.CustomRules))
			for _, cr := range cfg.CustomRules {
				customRules = append(customRules, slop.CustomRuleSpec{
					ID:       cr.ID,
					Message:  cr.Message,
					Glob:     cr.Glob,
					Pattern:  cr.Pattern,
					Severity: cr.Severity,
				})
			}
		}
		for _, sf := range slop.ScanWithOptions(diffRes, slop.Options{
			RepoDir:                     repoDir,
			CustomRules:                 customRules,
			GlobMatcher:                 gitdiff.MatchGlob,
			MaxFunctionLines:            cfg.MaxFunctionLines,
			DisableMaxFunctionLines:     cfg.MaxFunctionLines == 0,
			MaxJSXComponentLines:        cfg.MaxJSXComponentLines,
			DisableMaxJSXComponentLines: cfg.MaxJSXComponentLines == 0,
			Fast:                        fast,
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
	if !skipPacks && !fast {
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
	var bErr error
	if !fast {
		memFindings, memErr := validateMemoryFindings(repoDir, skipSecrets)
		if memErr != nil {
			fmt.Fprintf(a.Stderr, "slophound check: %v\n", memErr)
			return 2
		}
		findings = append(findings, memFindings...)
	}
	findings, bErr = applyCheckBaseline(repoDir, findings, diffRes, baselinePath, noBaseline)
	if bErr != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", bErr)
		return 2
	}
	ok := len(findings) == 0
	report := Report{
		OK:         ok,
		ActiveTask: activeBinding,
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

	if err := a.renderCheckReport(repoDir, report, format, sarifOut); err != nil {
		fmt.Fprintf(a.Stderr, "slophound check: %v\n", err)
		return 2
	}

	if !ok {
		return 1
	}
	return 0
}
