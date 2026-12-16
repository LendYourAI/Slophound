package cli

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/hooks"
	"github.com/LendYourAI/slophound/internal/ledger"
	"github.com/LendYourAI/slophound/internal/plan"
	"github.com/LendYourAI/slophound/internal/prmeta"
	"github.com/LendYourAI/slophound/internal/secrets"
	"github.com/LendYourAI/slophound/internal/syncer"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

var Version = "0.5.1-alpha"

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

// ActiveTaskBinding records an active issue task contract bound to the current branch.
type ActiveTaskBinding struct {
	Issue          int      `json:"issue"`
	Title          string   `json:"title,omitempty"`
	Branch         string   `json:"branch"`
	AllowedPaths   []string `json:"allowed_paths,omitempty"`
	ProtectedPaths []string `json:"protected_paths,omitempty"`
}

// Report is the top-level structured output emitted by `slophound check`.
type Report struct {
	OK         bool               `json:"ok"`
	ActiveTask *ActiveTaskBinding `json:"active_task,omitempty"`
	Summary    Summary            `json:"summary"`
	Findings   []Finding          `json:"findings"`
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
		Stdin:   a.Stdin,
		Stdout:  a.Stdout,
		Stderr:  a.Stderr,
		WorkDir: wd,
		Now:     a.Now,
		NextHint: func(rep board.StatusReport) string {
			return ComputeNextHint(wd, runner, &rep)
		},
	}
}

func (a *App) planDeps() plan.Deps {
	bd := a.boardDeps()
	return plan.Deps{
		Stdin:   a.Stdin,
		Stdout:  bd.Stdout,
		Stderr:  bd.Stderr,
		Runner:  bd.Runner,
		WorkDir: bd.WorkDir,
		Now:     bd.Now,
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
		wd := strings.TrimSpace(a.WorkDir)
		if wd == "" {
			wd = "."
		}
		fmt.Fprintf(a.Stderr, "\nNext: %s\n", ComputeNextHint(wd, a.Runner, nil))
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
	case "quick":
		return board.RunQuick(rest, a.boardDeps())
	case "ping":
		return board.RunPing(rest, a.boardDeps())
	case "pause":
		return board.RunPause(rest, a.boardDeps())
	case "status":
		return board.RunStatus(rest, a.boardDeps())
	case "board":
		return board.RunCLI(rest, a.boardDeps())
	case "check":
		return a.runCheck(rest)
	case "audit":
		return a.runAudit(rest)
	case "baseline":
		return a.runBaseline(rest)
	case "ui":
		return a.runUI(rest)
	case "rules":
		return a.runRules(rest)
	case "explain":
		return a.runExplain(rest)
	case "context":
		return a.runContext(rest)
	case "memory":
		return a.runMemory(rest)
	case "run":
		return a.runCmdRun(rest)
	case "work":
		return a.runWork(rest)
	case "pr":
		return a.runPR(rest)
	case "pr-meta":
		return prmeta.RunPRMeta(rest, a.Stdin, a.Stdout, a.Stderr)
	case "pre-pr":
		return a.runPrePR(rest)
	case "review":
		return prmeta.RunReviewCLI(rest, a.boardDeps())
	case "review-pack":
		return prmeta.RunReviewPack(rest, a.boardDeps())
	case "review-gate":
		return prmeta.RunReviewGate(rest, a.boardDeps())
	case "mcp":
		return a.runMCP(rest)
	case "contract":
		return contract.RunCLI(rest, a.Stdin, a.Stdout, a.Stderr)
	case "plan":
		return plan.RunCLI(rest, a.planDeps())
	case "verify":
		return ledger.RunCLI(rest, a.Stdout, a.Stderr)
	case "sync":
		return syncer.RunSync(rest, a.syncOptions())
	case "deinit", "remove":
		return syncer.RunDeinit(rest, a.syncOptions())
	case "hook":
		return hooks.RunCLI(rest, a.Stdout, a.Stderr)
	case "doctor":
		return a.runDoctor(rest)
	case "update":
		return a.runUpdate(rest)
	case "upgrade", "self-update":
		return a.runUpgrade(rest)
	case "uninstall", "self-uninstall":
		return a.runUninstall(rest)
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
  quick        Create and claim a GitHub or local task, check out its branch, and bind active-task.json
  ping         Post a /ping heartbeat comment to extend the active lease on issue <N>
  pause        Transition issue <N> to status:paused-quota (6h hold) with handoff notes
  status       Display open task-board issues, remaining TTLs, and PRs awaiting review
  board        Manage local board items (done, export-github)
  check        Run diff, path/symlink/rename, no-node, secret, anti-slop, and stack-pack guardrails
  audit        Scan all tracked non-binary files and output a deterministic 0-100 health score
  baseline     Freeze legacy findings via SHA256 fingerprints (<create|check|status>)
  ui           Start the read-only local web dashboard bound strictly to 127.0.0.1
  rules        List built-in guardrail rules from the central catalog (--pack, --category, --format)
  explain      Show rationale and Bad-vs-Good examples for a rule ID
  context      Print session-resume briefing or compile prompt-cache context (--paths/--task)
  memory       Manage path-scoped git-verified project memory cards (.slophound/memory/)
  run          Execute command, save full log, and emit token-bounded failure digest
  work         Prepare context or run verification for lendyour.ai UntrustedWorkEnvelope
  pr           Open, sync verification body, mark ready, and merge PRs atomically
  pr-meta      Validate PR branch, conventional title, issue link, summary, verification, and CODEOWNERS
  pre-pr       Run shift-left pre-PR gate: check guardrails, pr-meta, and diff-line coverage
  review       Run blind PR review workflows: pack, submit (review + labels + gate), and gate
  review-pack  Generate a prompt-injection-fenced blind PR review dossier (reviewer != author)
  review-gate  Enforce bounded 3-round AI review convergence and head SHA approval gate
  mcp          Start zero-dependency stdio JSON-RPC 2.0 MCP server for AI tools
  contract     Parse and validate JSON or Issue Form task contracts, path overlaps, and DAG cycles
  plan         Check, preview, apply, and auto-unblock topological task DAG waves
  verify       Initialize, record, and verify block specification invariants in a ledger
  sync         Sync canonical skills, personas, templates, and stack packs into a target repo
  deinit       Remove Slophound files, hooks, and IDE entries cleanly (alias: remove)
  hook         Install, uninstall, or inspect managed git, Claude, Cursor, VS Code, and Gemini hooks
  doctor       Verify git, gh auth, .slophound.json, stack packs, hooks, and MCP config
  update       Upgrade the slophound binary (if needed) and sync repository governance
  upgrade      Download, SHA256-verify, and atomically self-update the slophound binary (alias: self-update)
  uninstall    Remove the installed slophound binary and clean PATH (alias: self-uninstall)
  version      Show slophound version
  help         Show this help message

Options:
  -h, --help      Show help
  -V, --version   Show version

Exit codes:
  0  Pass
  1  Check, guardrail, or validation failure
  2  Usage, configuration, or runtime error
  3  Circuit-breaker or status:blocked-human stop
`)
}

func (a *App) emitPRResult(format string, payload any, renderText func()) int {
	if format == "json" {
		if err := writeIndentedJSON(a.Stdout, payload); err != nil {
			fmt.Fprintf(a.Stderr, "slophound pr: %v\n", err)
			return 2
		}
		return 0
	}
	renderText()
	return 0
}

func renderPROpenText(w io.Writer, res PROpenResult) {
	for _, n := range res.MetaNotices {
		fmt.Fprintln(w, n)
	}
	verb := strings.ToUpper(res.Action)
	if res.DryRun {
		fmt.Fprintf(w, "slophound pr open: DRY-RUN | repo=%s | branch=%s -> %s | draft=%t", res.Repo, res.Branch, res.Base, res.Draft)
	} else {
		fmt.Fprintf(w, "slophound pr open: %s | pr=#%d | url=%s | branch=%s -> %s", verb, res.PRNumber, res.PRURL, res.Branch, res.Base)
	}
	if res.TargetLabel != "" {
		fmt.Fprintf(w, " | label=%s", res.TargetLabel)
	}
	fmt.Fprintln(w)
}

func renderPRReadyText(w io.Writer, res PRReadyResult) {
	for _, n := range res.MetaNotices {
		fmt.Fprintln(w, n)
	}
	if res.DryRun {
		fmt.Fprintf(w, "slophound pr ready: DRY-RUN | pr=#%d | was_draft=%t | body_synced=%t | label=status:needs-review\n", res.PRNumber, res.WasDraft, res.BodySynced)
		return
	}
	fmt.Fprintf(w, "slophound pr ready: READY | pr=#%d | label=status:needs-review | synced_issues=%d\n", res.PRNumber, len(res.SyncedIssues))
}

func renderPRSyncBodyText(w io.Writer, res PRSyncBodyResult) {
	if res.DryRun {
		fmt.Fprintf(w, "slophound pr sync-body: DRY-RUN | pr=#%d\n%s", res.PRNumber, res.Verification)
		return
	}
	fmt.Fprintf(w, "slophound pr sync-body: SYNCED | pr=#%d | url=%s\n", res.PRNumber, res.PRURL)
}

func renderPRMergeText(w io.Writer, res PRMergeResult) {
	gateStatus := ""
	if res.ReviewGate != nil {
		gateStatus = res.ReviewGate.Status
	}
	if res.DryRun && res.OK {
		fmt.Fprintf(w, "slophound pr merge: DRY-RUN READY | pr=#%d | ci=%d passed | review-gate=%s | delete_branch=%t\n", res.PRNumber, res.CIChecksTotal, gateStatus, res.DeleteBranch)
		return
	}
	if res.OK {
		fmt.Fprintf(w, "slophound pr merge: MERGED | pr=#%d | review-gate=%s | unblocked=%d | local_branch_deleted=%t\n", res.PRNumber, gateStatus, len(res.UnblockedIssues), res.LocalBranchDeleted)
		return
	}
	for _, e := range res.Errors {
		fmt.Fprintf(w, "slophound pr merge: %s\n", e)
	}
}

func printPRUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound pr <open|ready|sync-body|merge> [options]\n\nSubcommands:\n  open       Populate verification, run pre-pr, secret-scan, open/update PR, sync labels\n  ready      Refresh verification if --proof given, verify pre-pr, mark ready, sync labels\n  sync-body  Deterministically replace or append ## Verification on an existing PR\n  merge      Verify CI checks + review-gate PASS, squash-merge, unblock DAG tasks, clean branch\n")
}

func printPROpenUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound pr open --title <title> [--body-file <file> | --body <text>] [options]\nFlags: --title, --body-file, --body, --proof, --base, --head, --repo (-R), --repo-dir, --draft, --skip-paths, --dry-run, --format <text|json>, -h/--help\n")
}

func printPRReadyUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound pr ready <pr-ref> [options]\nFlags: --proof, --base, --head, --repo (-R), --repo-dir, --skip-paths, --dry-run, --format <text|json>, -h/--help\n")
}

func printPRSyncBodyUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound pr sync-body <pr-ref> [options]\nFlags: --proof, --ran, --result, --tests, --seeds, --not-run, --repo (-R), --repo-dir, --dry-run, --format <text|json>, -h/--help\n")
}

func printPRMergeUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound pr merge <pr-ref> [options]\nFlags: --repo (-R), --repo-dir, --auto-track-nits, --delete-branch, --no-delete-branch, --dry-run, --format <text|json>, -h/--help\n")
}

func scanPRPayloadForSecrets(texts ...string) error {
	for _, text := range texts {
		for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			if ruleID, ok := secrets.MatchLine(line); ok {
				return fmt.Errorf("refusing GitHub mutation: potential secret detected (%s)", ruleID)
			}
		}
	}
	return nil
}

func evaluateStatusCheckRollup(checks []prStatusItem) (failing, pending []string) {
	for _, c := range checks {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			name = strings.TrimSpace(c.Context)
		}
		if name == "" {
			name = "(unnamed check)"
		}
		st, conc, state := strings.ToUpper(strings.TrimSpace(c.Status)), strings.ToUpper(strings.TrimSpace(c.Conclusion)), strings.ToUpper(strings.TrimSpace(c.State))
		if st != "" || conc != "" || strings.EqualFold(c.Typename, "CheckRun") {
			if st != "" && st != "COMPLETED" {
				pending = append(pending, fmt.Sprintf("%s (%s)", name, st))
			} else if conc == "" {
				pending = append(pending, fmt.Sprintf("%s (UNKNOWN)", name))
			} else if conc != "SUCCESS" && conc != "NEUTRAL" && conc != "SKIPPED" {
				failing = append(failing, fmt.Sprintf("%s (%s)", name, conc))
			}
			continue
		}
		if state == "FAILURE" || state == "ERROR" {
			failing = append(failing, fmt.Sprintf("%s (%s)", name, state))
		} else if state != "SUCCESS" {
			if state == "" {
				state = "PENDING"
			}
			pending = append(pending, fmt.Sprintf("%s (%s)", name, state))
		}
	}
	return failing, pending
}

func hasLabelCLI(labels []board.Label, name string) bool {
	for _, l := range labels {
		if l.Name == name {
			return true
		}
	}
	return false
}

func isSafeGitRefCLI(ref string) bool {
	r := strings.TrimSpace(ref)
	return r != "" && !strings.HasPrefix(r, "-") && !strings.ContainsAny(r, " \t\r\n\x00")
}

func firstNonEmptyErrCLI(errOut []byte, err error) string {
	if msg := strings.TrimSpace(string(errOut)); msg != "" {
		return msg
	}
	return err.Error()
}

var (
	prVerifHeadingRe = regexp.MustCompile(`^##\s+Verification\s*$`)
	prNextH2Re       = regexp.MustCompile(`^##\s+`)
)

func parseExistingVerification(body string) map[string]string {
	out := make(map[string]string, 5)
	keys := []string{"RAN", "RESULT", "TESTS", "SEEDS", "NOT RUN"}
	inVerif := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		ln := strings.TrimSpace(raw)
		if !inVerif {
			inVerif = prVerifHeadingRe.MatchString(ln)
			continue
		}
		if prNextH2Re.MatchString(ln) {
			break
		}
		for _, k := range keys {
			if strings.HasPrefix(ln, k+":") {
				out[k] = strings.TrimSpace(strings.TrimPrefix(ln, k+":"))
			}
		}
	}
	return out
}

func upsertVerificationSection(body, sec string) string {
	norm := strings.ReplaceAll(strings.TrimPrefix(body, "\xef\xbb\xbf"), "\r\n", "\n")
	secTrim := strings.TrimRight(sec, "\n")
	if strings.TrimSpace(norm) == "" {
		return secTrim + "\n"
	}
	lines := strings.Split(norm, "\n")
	start, end := -1, len(lines)
	for i, ln := range lines {
		if start < 0 && prVerifHeadingRe.MatchString(strings.TrimSpace(ln)) {
			start = i
		} else if start >= 0 && prNextH2Re.MatchString(strings.TrimSpace(ln)) {
			end = i
			break
		}
	}
	if start < 0 {
		return strings.TrimRight(norm, "\n") + "\n\n" + secTrim + "\n"
	}
	out := append(append([]string{}, lines[:start]...), strings.Split(secTrim, "\n")...)
	if end < len(lines) {
		out = append(append(out, ""), lines[end:]...)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
}
