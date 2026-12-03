package cli

import (
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
)

func (a *App) applyActiveTaskBinding(repoDir string, ignoreActiveTask, allowedSet bool, cfg *config.Config) (*ActiveTaskBinding, error) {
	if ignoreActiveTask || allowedSet {
		return nil, nil
	}
	task, found, err := board.LoadActiveTask(repoDir)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}

	runner := a.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}
	branch, ok := currentGitBranch(repoDir, runner)
	if !ok || strings.TrimSpace(task.Branch) == "" || task.Branch != branch {
		return nil, nil
	}

	if err := config.ValidateGlobList(task.AllowedPaths, "allowed_paths"); err != nil {
		return nil, err
	}
	if err := config.ValidateGlobList(task.ProtectedPaths, "protected_paths"); err != nil {
		return nil, err
	}

	if len(task.AllowedPaths) > 0 {
		cfg.AllowedPaths = append([]string(nil), task.AllowedPaths...)
	}
	if len(task.ProtectedPaths) > 0 {
		cfg.ProtectedPaths = mergeUniqueGlobs(cfg.ProtectedPaths, task.ProtectedPaths)
	}

	return &ActiveTaskBinding{
		Issue:          task.Issue,
		Title:          task.Title,
		Branch:         task.Branch,
		AllowedPaths:   append([]string(nil), task.AllowedPaths...),
		ProtectedPaths: append([]string(nil), task.ProtectedPaths...),
	}, nil
}

func mergeUniqueGlobs(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]bool, len(base)+len(extra))
	for _, g := range base {
		if g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	for _, g := range extra {
		if g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

func sanitizeOneLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if r == ' ' {
			if !lastSpace {
				b.WriteRune(r)
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}
