package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/syncer"
	"github.com/LendYourAI/slophound/internal/upgrade"
)

func (a *App) printUpdateUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound update [options]

Check for or install the latest slophound binary release, and sync repository
governance when .slophound.json or .agents/.slophound-manifest.json is present.

Options:
  --check                  Check if a binary update is available without modifying files
  --no-sync                Skip syncing repository skills, personas, and IDE rules
  --pre, --prerelease      Include pre-release versions when resolving 'latest'
  --repo-dir <dir>         Target repository directory for sync (default '.')
  --version <tag|latest>   Target release tag (default 'latest')
  -h, --help               Show update usage
`)
}

func (a *App) runUpdate(args []string) int {
	return a.runUpdateWithOptions(args, upgrade.Options{})
}

func (a *App) runUpdateWithOptions(args []string, opts upgrade.Options) int {
	targetVersion := "latest"
	includePrerelease := opts.IncludePrerelease
	checkOnly := false
	noSync := false
	repoDir := "."

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			a.printUpdateUsage(a.Stdout)
			return 0
		case arg == "--pre" || arg == "--prerelease":
			includePrerelease = true
		case arg == "--check":
			checkOnly = true
		case arg == "--no-sync":
			noSync = true
		case arg == "--version":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound update: --version requires a value")
				return 2
			}
			targetVersion = args[i+1]
			i++
		case strings.HasPrefix(arg, "--version="):
			targetVersion = strings.TrimPrefix(arg, "--version=")
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound update: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		default:
			fmt.Fprintf(a.Stderr, "slophound update: unknown option: %s\n", arg)
			return 2
		}
	}

	if err := upgrade.ValidateVersionSpec(targetVersion); err != nil {
		fmt.Fprintf(a.Stderr, "slophound update: %v\n", err)
		return 2
	}

	if strings.TrimSpace(opts.CurrentVersion) == "" {
		opts.CurrentVersion = Version
	}
	if opts.Stdout == nil {
		opts.Stdout = a.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = a.Stderr
	}

	resolvedRepo := resolveCLIRepoDir(a.WorkDir, repoDir)
	repoReady := repoHasSlophound(resolvedRepo)
	shouldSync := !checkOnly && !noSync && repoReady

	if strings.TrimSpace(opts.CurrentVersion) == "dev" {
		fmt.Fprintln(opts.Stdout, "slophound update: dev build; skipping binary download")
		if shouldSync {
			if rc := a.invokeSyncForUpdate(resolvedRepo, false, "", opts.RunSync); rc != 0 {
				return rc
			}
		} else if !checkOnly && !noSync {
			fmt.Fprintf(opts.Stdout, "slophound update: no .slophound.json or manifest in %s; skipping repo sync\n", resolvedRepo)
		}
		return 0
	}

	opts.TargetVersion = targetVersion
	opts.IncludePrerelease = includePrerelease
	opts.CheckOnly = checkOnly
	opts.Sync = shouldSync
	opts.RepoDir = resolvedRepo
	if opts.RunSync == nil {
		opts.RunSync = func(dir string, updated bool, execPath string) int {
			return a.invokeSyncForUpdate(dir, updated, execPath, nil)
		}
	}

	if _, err := upgrade.Run(opts); err != nil {
		fmt.Fprintf(a.Stderr, "slophound update: %v\n", err)
		return 1
	}
	if !checkOnly && !noSync && !repoReady {
		fmt.Fprintf(opts.Stdout, "slophound update: no .slophound.json or manifest in %s; skipping repo sync\n", resolvedRepo)
	}
	return 0
}

func (a *App) invokeSyncForUpdate(dir string, updated bool, execPath string, custom func(string, bool, string) int) int {
	if custom != nil {
		return custom(dir, updated, execPath)
	}
	if updated && strings.TrimSpace(execPath) != "" {
		cmd := exec.Command(execPath, "sync", "--", dir)
		cmd.Stdout = a.Stdout
		cmd.Stderr = a.Stderr
		if err := cmd.Run(); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				return exitErr.ExitCode()
			}
			fmt.Fprintf(a.Stderr, "slophound update: invoke upgraded sync: %v\n", err)
			return 2
		}
		return 0
	}
	return syncer.RunSync([]string{"--", dir}, a.syncOptions())
}

func repoHasSlophound(repoDir string) bool {
	if _, err := os.Lstat(filepath.Join(repoDir, ".slophound.json")); err == nil {
		return true
	}
	if _, err := os.Lstat(filepath.Join(repoDir, ".agents", ".slophound-manifest.json")); err == nil {
		return true
	}
	return false
}
