package syncer

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/board"
	"io"
	"os/exec"
	"sort"
	"strings"
)

const (
	agentsMarkerBegin = "<!-- slophound:begin -->"
	agentsMarkerStart = "<!-- slophound:start -->"
	agentsMarkerEnd   = "<!-- slophound:end -->"
)

// Options configures injectable dependencies for init and sync.
type Options struct {
	Runner           board.Runner
	Stdout           io.Writer
	Stderr           io.Writer
	SlophoundVersion string
	SelfRoot         string
}

func (o Options) withDefaults() Options {
	if o.Runner == nil {
		o.Runner = board.ExecRunner{}
	}
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	if o.SlophoundVersion == "" {
		o.SlophoundVersion = "0.6.1-alpha"
	}
	return o
}

var coreSkills = []string{
	"shape-plan",
	"create-tasks",
	"task-board-claim",
	"slice-spec-and-verify",
	"independent-pr-review",
	"token-efficient-context",
	"test-audit",
}

var corePersonas = []string{
	"spec-architect",
	"principal-craftsman",
	"ui-art-director",
	"adversarial-breaker",
	"reality-checker",
}

var coreClaudeAgents = []string{
	"spec-architect",
	"principal-craftsman",
	"ui-art-director",
	"adversarial-breaker",
	"reality-checker",
	"independent-pr-reviewer",
}

var githubLabels = []struct {
	name  string
	color string
	desc  string
}{
	{"status:ready", "0E8A16", "Unclaimed slice ready for pickup"},
	{"status:in-progress", "1D76DB", "Actively worked with 3h lease"},
	{"status:needs-review", "D93F0B", "Ready for independent second-AI PR review"},
	{"status:paused-quota", "FBCA04", "Paused on AI quota window with 6h hold"},
	{"status:blocked", "6E7781", "Waiting on prerequisite dependency issues"},
	{"status:changes-requested", "B60205", "Independent review requested fixes"},
	{"status:approved", "2EA44F", "Approved by independent AI review"},
	{"status:blocked-human", "D73A4A", "Escalated to human CODEOWNERS after 3 review rounds"},
	{"status:done", "5319E7", "Completed and merged to main"},
}

func seedGitHubLabels(runner board.Runner, targetDir string) {
	if _, isExec := runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			return
		}
	}
	if _, _, err := runner.Run(targetDir, nil, "git", "-C", targetDir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return
	}
	out, _, err := runner.Run(targetDir, nil, "git", "-C", targetDir, "remote", "get-url", "origin")
	if err != nil {
		return
	}
	if !strings.Contains(strings.ToLower(string(out)), "github.com") {
		return
	}

	for _, lbl := range githubLabels {
		_, _, _ = runner.Run(
			targetDir, nil, "gh",
			"label", "create", lbl.name,
			"--color", lbl.color,
			"--description", lbl.desc,
			"--force",
		)
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	cp := append([]string(nil), in...)
	sort.Strings(cp)
	return cp
}

func nonNilEntries(in []syncManifestEntry) []syncManifestEntry {
	if in == nil {
		return []syncManifestEntry{}
	}
	return in
}

func printInitUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound init [--agents auto|all|<list>] [--force] [--no-labels] [--pack <name>] [target-dir]

Options:
  --agents <mode> IDE adapters: auto, all, or comma list (claude,cursor,windsurf,copilot,gemini,cline,continue,jetbrains,aider,codex)
  --force         Overwrite existing managed files and .slophound.json
  --no-labels     Skip creating status:* GitHub labels via gh
  --pack <name>   Enable a stack pack in .slophound.json (repeatable)
  -h, --help      Show init usage
`)
}

func printDeinitUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound deinit [--dry-run] [--purge] [target-dir]

Alias: remove

Options:
  --dry-run       Report files and entries that would be removed without modifying disk
  --purge         Also remove .slophound.json, .slophound/board.json, and modified Slophound templates/skills
  -h, --help      Show deinit usage
`)
}

func printSyncUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound sync [--dry-run] [--pack <name>] [--force] [--] <target-repo>

Options:
  --dry-run       Report planned ADD/UPDATE/UNCHANGED/PRESERVE actions without writing files
  --pack <name>   Sync optional stack pack (repeatable; auto-detected if installed or configured)
  --force         Overwrite preserved custom files such as CODEOWNERS and pack skills
  -h, --help      Show sync usage
`)
}
