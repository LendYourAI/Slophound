package cli

import (
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/LendYourAI/slophound/internal/syncer"
	"github.com/LendYourAI/slophound/internal/upgrade"
)

func (a *App) printUpgradeUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound upgrade [options]

Alias: self-update

Options:
  --version <tag|latest>   Target release tag (default 'latest')
  --pre, --prerelease      Include pre-release versions when resolving 'latest'
  --check                  Check if an update is available without modifying the binary
  --sync                   Run slophound sync after upgrading or confirming up-to-date
  --repo-dir <dir>         Target repository directory for --sync (default '.')
  -h, --help               Show upgrade usage
`)
}

func (a *App) runUpgrade(args []string) int {
	return a.runUpgradeWithOptions(args, upgrade.Options{})
}

func (a *App) runUpgradeWithOptions(args []string, opts upgrade.Options) int {
	targetVersion := "latest"
	includePrerelease := opts.IncludePrerelease
	checkOnly := false
	doSync := false
	repoDir := "."

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			a.printUpgradeUsage(a.Stdout)
			return 0
		case arg == "--pre" || arg == "--prerelease":
			includePrerelease = true
		case arg == "--check":
			checkOnly = true
		case arg == "--sync":
			doSync = true
		case arg == "--version":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound upgrade: --version requires a value")
				return 2
			}
			targetVersion = args[i+1]
			i++
		case strings.HasPrefix(arg, "--version="):
			targetVersion = strings.TrimPrefix(arg, "--version=")
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound upgrade: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		default:
			fmt.Fprintf(a.Stderr, "slophound upgrade: unknown option: %s\n", arg)
			return 2
		}
	}

	if err := upgrade.ValidateVersionSpec(targetVersion); err != nil {
		fmt.Fprintf(a.Stderr, "slophound upgrade: %v\n", err)
		return 2
	}

	resolvedRepo := resolveCLIRepoDir(a.WorkDir, repoDir)
	if opts.CurrentVersion == "" {
		opts.CurrentVersion = Version
	}
	opts.TargetVersion = targetVersion
	opts.IncludePrerelease = includePrerelease
	opts.CheckOnly = checkOnly
	opts.Sync = doSync
	opts.RepoDir = resolvedRepo
	if opts.Stdout == nil {
		opts.Stdout = a.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = a.Stderr
	}
	if opts.RunSync == nil {
		opts.RunSync = func(dir string, updated bool, execPath string) int {
			if updated && strings.TrimSpace(execPath) != "" {
				cmd := exec.Command(execPath, "sync", "--", dir)
				cmd.Stdout = a.Stdout
				cmd.Stderr = a.Stderr
				if err := cmd.Run(); err != nil {
					if exitErr, ok := err.(*exec.ExitError); ok {
						return exitErr.ExitCode()
					}
					fmt.Fprintf(a.Stderr, "slophound upgrade: invoke upgraded sync: %v\n", err)
					return 2
				}
				return 0
			}
			return syncer.RunSync([]string{dir}, a.syncOptions())
		}
	}

	if _, err := upgrade.Run(opts); err != nil {
		fmt.Fprintf(a.Stderr, "slophound upgrade: %v\n", err)
		return 1
	}
	return 0
}
