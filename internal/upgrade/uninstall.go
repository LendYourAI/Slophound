package upgrade

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// UninstallOptions configures `slophound uninstall` behavior and testable hooks.
type UninstallOptions struct {
	Yes            bool
	DryRun         bool
	GOOS           string
	ExecPath       string
	Stdin          io.Reader
	Stdout         io.Writer
	Stderr         io.Writer
	IsInteractive  func() bool
	GetUserPath    func() (string, error)
	SetUserPath    func(string) error
	ScheduleWinDel func(exePath string) error
}

// UninstallResult summarizes the outcome of Uninstall.
type UninstallResult struct {
	ExecPath           string `json:"exec_path"`
	DirRemovedFromPath bool   `json:"dir_removed_from_path"`
	Deleted            bool   `json:"deleted"`
	Scheduled          bool   `json:"scheduled"`
	Aborted            bool   `json:"aborted,omitempty"`
}

// Uninstall removes the current slophound binary (and cleans Windows User PATH when applicable).
func Uninstall(opts UninstallOptions) (UninstallResult, error) {
	opts = withUninstallDefaults(opts)
	exePath, err := resolveExactExecPath(opts.ExecPath)
	if err != nil {
		return UninstallResult{}, err
	}

	res := UninstallResult{ExecPath: exePath}
	fmt.Fprintf(opts.Stdout, "slophound binary: %s\n", exePath)

	if !opts.DryRun && !opts.Yes {
		if !opts.IsInteractive() {
			return res, fmt.Errorf("confirmation required in non-interactive mode; re-run with --yes")
		}
		fmt.Fprintf(opts.Stdout, "Uninstall slophound at %s? [y/N]: ", exePath)
		reader := bufio.NewReader(opts.Stdin)
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			res.Aborted = true
			fmt.Fprintln(opts.Stdout, "slophound uninstall: aborted")
			return res, nil
		}
	}

	exeDir := dirForOS(exePath, opts.GOOS)
	if opts.GOOS == "windows" {
		userPath, pErr := opts.GetUserPath()
		if pErr != nil {
			fmt.Fprintf(opts.Stderr, "slophound uninstall: warning: unable to read User PATH: %v\n", pErr)
		} else {
			updated, changed := CleanWindowsUserPath(userPath, exeDir)
			if changed {
				if opts.DryRun {
					fmt.Fprintf(opts.Stdout, "DRY-RUN: would remove %s from Windows User PATH\n", exeDir)
				} else if sErr := opts.SetUserPath(updated); sErr != nil {
					fmt.Fprintf(opts.Stderr, "slophound uninstall: warning: unable to update User PATH: %v\n", sErr)
				} else {
					res.DirRemovedFromPath = true
					fmt.Fprintf(opts.Stdout, "Removed %s from Windows User PATH\n", exeDir)
				}
			}
		}
	}

	if opts.DryRun {
		if opts.GOOS == "windows" {
			fmt.Fprintf(opts.Stdout, "DRY-RUN: would schedule removal of %s\n", exePath)
		} else {
			fmt.Fprintf(opts.Stdout, "DRY-RUN: would remove %s\n", exePath)
		}
		return res, nil
	}

	if opts.GOOS == "windows" {
		if err := opts.ScheduleWinDel(exePath); err != nil {
			return res, err
		}
		res.Scheduled = true
		fmt.Fprintf(opts.Stdout, "Scheduled removal of %s\n", exePath)
		return res, nil
	}

	CleanupOldBinary(exePath)
	if err := os.Remove(exePath); err != nil && !os.IsNotExist(err) {
		return res, fmt.Errorf("remove %s: %w", exePath, err)
	}
	res.Deleted = true
	fmt.Fprintf(opts.Stdout, "Removed %s\n", exePath)
	return res, nil
}

// CleanWindowsUserPath removes removeDir from a semicolon-delimited Windows PATH
// case-insensitively without disturbing unrelated entries or ordering.
func CleanWindowsUserPath(userPath, removeDir string) (string, bool) {
	normTarget := normalizeWinDir(removeDir)
	if normTarget == "" {
		return userPath, false
	}
	parts := strings.Split(userPath, ";")
	var kept []string
	changed := false
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if strings.EqualFold(normalizeWinDir(trimmed), normTarget) {
			changed = true
			continue
		}
		kept = append(kept, trimmed)
	}
	if !changed {
		return userPath, false
	}
	return strings.Join(kept, ";"), true
}

func dirForOS(p, goos string) string {
	if goos == "windows" {
		norm := strings.ReplaceAll(strings.TrimSpace(p), "/", `\`)
		idx := strings.LastIndexByte(norm, '\\')
		if idx < 0 {
			return "."
		}
		if idx == 2 && len(norm) >= 3 && norm[1] == ':' {
			return norm[:3]
		}
		if idx == 0 {
			return norm[:1]
		}
		return norm[:idx]
	}
	return filepath.Dir(p)
}

func normalizeWinDir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return ""
	}
	trimmed = strings.ReplaceAll(trimmed, "/", `\`)
	for len(trimmed) > 3 && strings.HasSuffix(trimmed, `\`) {
		trimmed = strings.TrimSuffix(trimmed, `\`)
	}
	return trimmed
}

// BuildWindowsSelfDeleteArgs builds validated cmd.exe arguments to delete exePath after exit.
func BuildWindowsSelfDeleteArgs(exePath string) ([]string, error) {
	p := strings.TrimSpace(exePath)
	if p == "" {
		return nil, fmt.Errorf("empty executable path")
	}
	for _, bad := range []string{`"`, "&", "|", "<", ">", "^", "%", "\r", "\n"} {
		if strings.Contains(p, bad) {
			return nil, fmt.Errorf("unsafe character %q in executable path %q", bad, p)
		}
	}
	cmdStr := fmt.Sprintf(`ping 127.0.0.1 -n 2 > nul & del /f /q "%s"`, p)
	return []string{"/C", cmdStr}, nil
}

func withUninstallDefaults(opts UninstallOptions) UninstallOptions {
	if strings.TrimSpace(opts.GOOS) == "" {
		opts.GOOS = runtime.GOOS
	}
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.IsInteractive == nil {
		opts.IsInteractive = defaultIsInteractive
	}
	if opts.GetUserPath == nil {
		opts.GetUserPath = defaultGetWindowsUserPath
	}
	if opts.SetUserPath == nil {
		opts.SetUserPath = defaultSetWindowsUserPath
	}
	if opts.ScheduleWinDel == nil {
		opts.ScheduleWinDel = defaultScheduleWindowsSelfDelete
	}
	return opts
}

func resolveExactExecPath(explicit string) (string, error) {
	p := strings.TrimSpace(explicit)
	if p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current executable: %w", err)
	}
	return exe, nil
}

func defaultIsInteractive() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func defaultGetWindowsUserPath() (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"[Environment]::GetEnvironmentVariable('Path', 'User')")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func defaultSetWindowsUserPath(newPath string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"[Environment]::SetEnvironmentVariable('Path', $env:SLOPHOUND_USER_PATH, 'User')")
	cmd.Env = append(os.Environ(), "SLOPHOUND_USER_PATH="+newPath)
	return cmd.Run()
}
