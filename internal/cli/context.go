package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
)

func resolveCLIRepoDir(workDir, repoDir string) string {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	if wd := strings.TrimSpace(workDir); wd != "" && !filepath.IsAbs(dir) {
		dir = filepath.Join(wd, dir)
	}
	return dir
}

// ContextActiveTask summarizes the active task bound to the workspace for session resume.
type ContextActiveTask struct {
	Issue        int      `json:"issue"`
	Title        string   `json:"title,omitempty"`
	Branch       string   `json:"branch"`
	AllowedPaths []string `json:"allowed_paths"`
}

// ContextGitState summarizes local working-tree and index counts.
type ContextGitState struct {
	Available bool `json:"available"`
	Staged    int  `json:"staged"`
	Dirty     int  `json:"dirty"`
	Untracked int  `json:"untracked"`
}

// ContextReport is the structured payload emitted by `slophound context --format json`.
type ContextReport struct {
	Branch           string             `json:"branch"`
	TaskStatus       string             `json:"task_status"`
	ActiveTask       *ContextActiveTask `json:"active_task,omitempty"`
	TaskNote         string             `json:"task_note,omitempty"`
	Git              ContextGitState    `json:"git"`
	LastCheckStatus  string             `json:"last_check_status"`
	LastReviewStatus string             `json:"last_review_status"`
	NextAction       string             `json:"next_action"`
}

var contextBranchIssueRe = regexp.MustCompile(`^[^/]+/([0-9]+)-`)

func (a *App) runContext(args []string) int {
	repoDir := "."
	format := ""
	taskRef := ""
	maxTokens := 0
	compileMode := false
	var targetPaths []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printContextUsage(a.Stdout)
			return 0
		case arg == "--compile":
			compileMode = true
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound context: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound context: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case arg == "--paths":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound context: --paths requires a value")
				return 2
			}
			compileMode = true
			targetPaths = append(targetPaths, splitCSVFlags(args[i+1])...)
			i++
		case strings.HasPrefix(arg, "--paths="):
			compileMode = true
			targetPaths = append(targetPaths, splitCSVFlags(strings.TrimPrefix(arg, "--paths="))...)
		case arg == "--task":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound context: --task requires a value")
				return 2
			}
			compileMode = true
			taskRef = args[i+1]
			i++
		case strings.HasPrefix(arg, "--task="):
			compileMode = true
			taskRef = strings.TrimPrefix(arg, "--task=")
		case arg == "--max-tokens":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound context: --max-tokens requires a value")
				return 2
			}
			n, err := parsePositiveInt(args[i+1])
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound context: --max-tokens must be a positive integer\n")
				return 2
			}
			compileMode = true
			maxTokens = n
			i++
		case strings.HasPrefix(arg, "--max-tokens="):
			n, err := parsePositiveInt(strings.TrimPrefix(arg, "--max-tokens="))
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound context: --max-tokens must be a positive integer\n")
				return 2
			}
			compileMode = true
			maxTokens = n
		default:
			fmt.Fprintf(a.Stderr, "slophound context: unknown option: %s\n", arg)
			return 2
		}
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	if compileMode {
		return a.runContextCompile(repoDir, taskRef, format, targetPaths, maxTokens)
	}
	if format == "" {
		format = "text"
	}

	if format != "text" && format != "json" && format != "markdown" {
		fmt.Fprintf(a.Stderr, "slophound context: invalid --format %q (expected text, json, or markdown)\n", format)
		return 2
	}

	rep, err := a.buildContextReport(repoDir)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound context: %v\n", err)
		return 2
	}

	switch format {
	case "json":
		enc := json.NewEncoder(a.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(a.Stderr, "slophound context: %v\n", err)
			return 2
		}
	case "markdown":
		renderContextMarkdown(a.Stdout, rep)
	default:
		renderContextText(a.Stdout, rep)
	}
	return 0
}

func (a *App) buildContextReport(repoDir string) (ContextReport, error) {
	runner := a.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}

	branch, branchOK := currentGitBranch(repoDir, runner)
	if !branchOK {
		if out, _, err := runner.Run(repoDir, nil, "git", "rev-parse", "--is-inside-work-tree"); err == nil && strings.TrimSpace(string(out)) == "true" {
			branch = "HEAD (detached)"
		} else {
			branch = "none"
		}
	}

	gitState := inspectGitCounts(repoDir, runner)
	task, found, err := board.LoadActiveTask(repoDir)
	if err != nil {
		return ContextReport{}, err
	}

	rep := ContextReport{
		Branch:           sanitizeOneLine(branch),
		TaskStatus:       "none",
		Git:              gitState,
		LastCheckStatus:  observeLocalCheckStatus(repoDir),
		LastReviewStatus: "unknown",
	}

	if found {
		if branchOK && task.Branch == branch {
			rep.TaskStatus = "active"
			allowed := task.AllowedPaths
			if allowed == nil {
				allowed = []string{}
			}
			rep.ActiveTask = &ContextActiveTask{
				Issue:        task.Issue,
				Title:        sanitizeOneLine(task.Title),
				Branch:       sanitizeOneLine(task.Branch),
				AllowedPaths: allowed,
			}
		} else {
			rep.TaskStatus = "branch-mismatch"
			rep.TaskNote = fmt.Sprintf("active-task.json is bound to %s", sanitizeOneLine(task.Branch))
		}
	} else if branchOK {
		if m := contextBranchIssueRe.FindStringSubmatch(branch); m != nil {
			if n, convErr := strconv.Atoi(m[1]); convErr == nil && n > 0 {
				rep.TaskNote = fmt.Sprintf("branch suggests #%d (no active-task.json)", n)
			}
		}
	}

	if rep.TaskStatus == "active" && rep.ActiveTask != nil && gitState.Staged == 0 && gitState.Dirty == 0 && !hasAheadCommits(repoDir, runner) {
		rep.NextAction = fmt.Sprintf("Implement #%d within allowed_paths, then run 'slophound check'.", rep.ActiveTask.Issue)
	} else {
		rep.NextAction = ComputeNextHint(repoDir, runner, nil)
	}
	return rep, nil
}

func inspectGitCounts(repoDir string, runner board.Runner) ContextGitState {
	out, _, err := runner.Run(repoDir, nil, "git", "status", "--porcelain=v1", "-z")
	if err != nil {
		return ContextGitState{Available: false}
	}
	state := ContextGitState{Available: true}
	parts := strings.Split(string(out), "\x00")
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if len(rec) < 3 {
			continue
		}
		x := rec[0]
		y := rec[1]
		if x == '?' && y == '?' {
			state.Untracked++
			state.Dirty++
			continue
		}
		if x != ' ' && x != '?' {
			state.Staged++
		}
		if y != ' ' && y != '?' {
			state.Dirty++
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
	}
	return state
}

func observeLocalCheckStatus(repoDir string) string {
	ledgerPath := filepath.Join(repoDir, ".slophound-ledger.json")
	info, err := os.Lstat(ledgerPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return "unknown"
	}
	raw, err := os.ReadFile(ledgerPath)
	if err != nil {
		return "unknown"
	}
	var payload struct {
		Blocks map[string]json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "unknown"
	}
	return fmt.Sprintf("ledger(%d blocks)", len(payload.Blocks))
}

func renderContextText(w io.Writer, rep ContextReport) {
	fmt.Fprintf(w, "Branch: %s\n", rep.Branch)
	fmt.Fprintf(w, "Task: %s\n", formatTaskSummary(rep))
	if rep.ActiveTask != nil {
		fmt.Fprintf(w, "Allowed: %s\n", formatAllowedSummary(rep.ActiveTask.AllowedPaths))
	}
	fmt.Fprintf(w, "Git: %s\n", formatGitSummary(rep.Git))
	fmt.Fprintf(w, "Status: check=%s, review=%s\n", rep.LastCheckStatus, rep.LastReviewStatus)
	fmt.Fprintf(w, "Next: %s\n", sanitizeOneLine(rep.NextAction))
}

func renderContextMarkdown(w io.Writer, rep ContextReport) {
	fmt.Fprintln(w, "## Slophound Context")
	fmt.Fprintf(w, "- **Branch:** `%s`\n", rep.Branch)
	fmt.Fprintf(w, "- **Task:** %s\n", formatTaskSummary(rep))
	if rep.ActiveTask != nil {
		fmt.Fprintf(w, "- **Allowed paths:** %s\n", formatAllowedSummary(rep.ActiveTask.AllowedPaths))
	}
	fmt.Fprintf(w, "- **Git:** %s\n", formatGitSummary(rep.Git))
	fmt.Fprintf(w, "- **Status:** check=%s, review=%s\n", rep.LastCheckStatus, rep.LastReviewStatus)
	fmt.Fprintf(w, "- **Next:** %s\n", sanitizeOneLine(rep.NextAction))
}

func formatTaskSummary(rep ContextReport) string {
	if rep.ActiveTask != nil {
		title := truncateRunes(rep.ActiveTask.Title, 84)
		if title != "" {
			return fmt.Sprintf("#%d — %s", rep.ActiveTask.Issue, title)
		}
		return fmt.Sprintf("#%d", rep.ActiveTask.Issue)
	}
	if rep.TaskNote != "" {
		return fmt.Sprintf("none (%s)", truncateRunes(rep.TaskNote, 72))
	}
	return "none"
}

func formatAllowedSummary(paths []string) string {
	if len(paths) == 0 {
		return "default (.slophound.json)"
	}
	const maxItems = 6
	limit := len(paths)
	if limit > maxItems {
		limit = maxItems
	}
	items := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		items = append(items, truncateRunes(sanitizeOneLine(paths[i]), 48))
	}
	out := strings.Join(items, ", ")
	if len(paths) > maxItems {
		out += fmt.Sprintf(" (+%d more)", len(paths)-maxItems)
	}
	return out
}

func formatGitSummary(g ContextGitState) string {
	if !g.Available {
		return "unavailable"
	}
	if g.Staged == 0 && g.Dirty == 0 {
		return "clean"
	}
	return fmt.Sprintf("%d staged, %d dirty (%d untracked)", g.Staged, g.Dirty, g.Untracked)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}

func printContextUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound context [options]

Prints a concise (<350-token) session-resume briefing for the current workspace.

Options:
  --repo-dir <dir>              Target repository directory (default '.')
  --paths <glob,...>            Compile prompt-cache-ordered repo_map + memory for paths
  --task <file>                 Load task contract JSON/Markdown for compiler mode
  --max-tokens <N>              Token budget for compiler mode (default 3000)
  --compile                     Force deterministic context compiler mode
  --format <text|json|markdown> Output format (default 'text', or 'markdown' in compiler mode)
  -h, --help                    Show context usage
`)
}
