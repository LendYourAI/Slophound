package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
)

// ComputeNextHint inspects local repository and optional task-board state to return one plain-English next step.
func ComputeNextHint(repoDir string, runner board.Runner, status *board.StatusReport) string {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	if runner == nil {
		runner = board.ExecRunner{}
	}

	if !fileExists(filepath.Join(dir, ".slophound.json")) && !dirExists(filepath.Join(dir, ".agents", "skills")) {
		return "Run 'slophound init' to set up guardrails and agent skills."
	}

	if branch, ok := currentGitBranch(dir, runner); ok && !isDefaultBranch(branch) {
		if hasWorkingChanges(dir, runner) || hasAheadCommits(dir, runner) {
			return "Run 'slophound check' to verify your changes before opening a PR."
		}
	}

	planExists := fileExists(filepath.Join(dir, "PLAN.md"))
	if status != nil {
		for _, iss := range status.Issues {
			if iss.Status == "status:ready" && iss.Number > 0 {
				return fmt.Sprintf("Run 'slophound claim %d' to start the next ready task.", iss.Number)
			}
		}
		if len(status.Issues) == 0 {
			if planExists {
				return "Use the 'create-tasks' skill to slice PLAN.md into validated GitHub issues via 'slophound plan'."
			}
			return "Use the 'shape-plan' skill to turn your idea into a clean PLAN.md."
		}
		return "Run 'slophound status' to inspect active leases and PR review queues."
	}

	if planExists {
		return "Use the 'create-tasks' skill to slice PLAN.md into validated GitHub issues via 'slophound plan'."
	}
	return "Use the 'shape-plan' skill to plan new work in PLAN.md, or run 'slophound status' to inspect open tasks."
}

func currentGitBranch(dir string, runner board.Runner) (string, bool) {
	out, _, err := runner.Run(dir, nil, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", false
	}
	br := strings.TrimSpace(string(out))
	if br == "" || br == "HEAD" {
		return "", false
	}
	return br, true
}

func isDefaultBranch(branch string) bool {
	return branch == "main" || branch == "master"
}

func hasWorkingChanges(dir string, runner board.Runner) bool {
	out, _, err := runner.Run(dir, nil, "git", "-C", dir, "status", "--porcelain")
	return err == nil && len(strings.TrimSpace(string(out))) > 0
}

func hasAheadCommits(dir string, runner board.Runner) bool {
	for _, base := range []string{"main", "master"} {
		out, _, err := runner.Run(dir, nil, "git", "-C", dir, "rev-list", "--count", base+"..HEAD")
		if err == nil {
			n, convErr := strconv.Atoi(strings.TrimSpace(string(out)))
			if convErr == nil && n > 0 {
				return true
			}
		}
	}
	return false
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
