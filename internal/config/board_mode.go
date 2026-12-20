package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// BoardModeAuto selects local board mode when .slophound/board.json exists and gh is unavailable.
	BoardModeAuto = "auto"
	// BoardModeGitHub forces GitHub issue/PR task-board commands.
	BoardModeGitHub = "github"
	// BoardModeLocal forces local .slophound/board.json task-board commands.
	BoardModeLocal = "local"

	// LocalBoardRelPath is the repository-relative path to the local task board file.
	LocalBoardRelPath = ".slophound/board.json"
)

// Validate checks cross-cutting Config invariants including board_mode, volume caps, review, and min_version.
func (c Config) Validate() error {
	if _, err := NormalizeBoardMode(c.BoardMode); err != nil {
		return err
	}
	for _, chk := range []struct {
		val   int
		field string
	}{
		{c.MaxFunctionLines, "max_function_lines"},
		{c.UIMaxChangedLines, "ui_max_changed_lines"},
		{c.MaxTotalChangedLines, "max_total_changed_lines"},
		{c.MaxJSXComponentLines, "max_jsx_component_lines"},
	} {
		if chk.val < 0 {
			return fmt.Errorf("config: %s must be a non-negative integer", chk.field)
		}
	}
	if c.Review != nil && c.Review.MaxRounds < 0 {
		return fmt.Errorf("config: review.max_rounds must be a non-negative integer")
	}
	if err := validateTestHygiene(c.TestHygiene); err != nil {
		return err
	}
	if strings.TrimSpace(c.MinVersion) != "" {
		if _, err := ParseSemver(c.MinVersion); err != nil {
			return fmt.Errorf("config: min_version %w", err)
		}
	}
	return nil
}

// NormalizeBoardMode validates and normalizes a board_mode value ("auto", "github", or "local").
func NormalizeBoardMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return BoardModeAuto, nil
	}
	switch mode {
	case BoardModeAuto, BoardModeGitHub, BoardModeLocal:
		return mode, nil
	default:
		return "", fmt.Errorf("config: board_mode must be 'auto', 'github', or 'local', got %q", raw)
	}
}

// HasLocalBoard reports whether <workDir>/.slophound/board.json exists as a regular non-symlink file.
func HasLocalBoard(workDir string) bool {
	dir := strings.TrimSpace(workDir)
	if dir == "" {
		dir = "."
	}
	boardPath := filepath.Join(dir, ".slophound", "board.json")
	info, err := os.Lstat(boardPath)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink == 0 && !info.IsDir()
}

// ResolveBoardMode resolves the effective task-board backend ("local" or "github").
// Precedence: forceLocal (--local) > cfg.board_mode ("local"|"github") > "auto".
// In "auto" mode, local is selected only when .slophound/board.json exists and gh is absent/offline.
func ResolveBoardMode(workDir string, cfg Config, forceLocal bool, ghOnline func() bool) string {
	if forceLocal {
		return BoardModeLocal
	}
	mode, err := NormalizeBoardMode(cfg.BoardMode)
	if err != nil {
		mode = BoardModeAuto
	}
	switch mode {
	case BoardModeLocal:
		return BoardModeLocal
	case BoardModeGitHub:
		return BoardModeGitHub
	default:
		if HasLocalBoard(workDir) {
			if ghOnline == nil {
				ghOnline = func() bool { return DefaultGHOnline(workDir) }
			}
			if !ghOnline() {
				return BoardModeLocal
			}
		}
		return BoardModeGitHub
	}
}

// DefaultGHOnline reports whether `gh` is on PATH and authenticated (`gh auth status`).
func DefaultGHOnline(workDir string) bool {
	if _, err := exec.LookPath("gh"); err != nil {
		return false
	}
	cmd := exec.Command("gh", "auth", "status")
	if strings.TrimSpace(workDir) != "" {
		cmd.Dir = workDir
	}
	return cmd.Run() == nil
}
