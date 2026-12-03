package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/LendYourAI/slophound/internal/upgrade"
)

func (a *App) printUninstallUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound uninstall [--yes] [--dry-run]

Alias: self-uninstall

Remove the installed slophound binary (and its directory from Windows User PATH).

Options:
  -y, --yes     Confirm binary removal without interactive prompt
  --dry-run     Report executable path and planned cleanup without deleting
  -h, --help    Show uninstall usage
`)
}

func (a *App) runUninstall(args []string) int {
	return a.runUninstallWithOptions(args, upgrade.UninstallOptions{})
}

func (a *App) runUninstallWithOptions(args []string, opts upgrade.UninstallOptions) int {
	yes := false
	dryRun := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			a.printUninstallUsage(a.Stdout)
			return 0
		case "-y", "--yes":
			yes = true
		case "--dry-run":
			dryRun = true
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(a.Stderr, "slophound uninstall: unknown option: %s\n", arg)
			} else {
				fmt.Fprintf(a.Stderr, "slophound uninstall: unexpected argument: %s\n", arg)
			}
			return 2
		}
	}

	opts.Yes = opts.Yes || yes
	opts.DryRun = opts.DryRun || dryRun
	if opts.Stdin == nil {
		opts.Stdin = a.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = a.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = a.Stderr
	}

	if _, err := upgrade.Uninstall(opts); err != nil {
		fmt.Fprintf(a.Stderr, "slophound uninstall: %v\n", err)
		return 2
	}
	return 0
}
