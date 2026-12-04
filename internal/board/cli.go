package board

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// RunCLI dispatches `slophound board <done|export-github|...>` subcommands.
func RunCLI(args []string, deps Deps) int {
	deps = deps.withDefaults()
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printBoardCLIUsage(deps.Stdout)
		if len(args) == 0 {
			return 2
		}
		return 0
	}

	sub := args[0]
	rest := args[1:]
	switch sub {
	case "done":
		return RunLocalDone(rest, deps)
	case "export-github":
		return RunExportGitHub(rest, deps)
	case "status":
		return RunStatus(rest, deps)
	case "claim":
		return RunClaim(rest, deps)
	case "ping":
		return RunPing(rest, deps)
	case "pause":
		return RunPause(rest, deps)
	case "sweep":
		return RunSweep(rest, deps)
	case "cleanup-worktrees":
		return RunCleanupWorktrees(rest, deps)
	default:
		fmt.Fprintf(deps.Stderr, "slophound board: unknown subcommand %q\n", sub)
		printBoardCLIUsage(deps.Stderr)
		return 2
	}
}

// RunLocalDone marks local board item <N> as done in .slophound/board.json.
func RunLocalDone(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var issueArg string
	dryRun := false
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printDoneUsage(deps.Stdout)
				return 0
			case arg == "--local":
				continue
			case arg == "--dry-run":
				dryRun = true
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(deps.Stderr, "slophound board done: unknown option: %s\n", arg)
				return 2
			}
		}

		if issueArg == "" {
			issueArg = arg
		} else {
			fmt.Fprintf(deps.Stderr, "slophound board done: unexpected argument: %s\n", arg)
			return 2
		}
	}

	issueNum, _, err := ParseRef(issueArg, "")
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board done: %v\n", err)
		return 2
	}

	lb, found, err := LoadLocalBoard(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board done: %v\n", err)
		return 2
	}
	if !found {
		fmt.Fprintf(deps.Stderr, "slophound board done: no local board found at %s\n", LocalBoardRelPath)
		return 1
	}

	_, it := lb.FindItem(issueNum)
	if it == nil {
		fmt.Fprintf(deps.Stderr, "slophound board done: local issue #%d not found\n", issueNum)
		return 1
	}

	if it.Status == LocalStatusDone {
		fmt.Fprintf(deps.Stdout, "slophound board done: #%d is already done\n", issueNum)
		return 0
	}
	if dryRun {
		fmt.Fprintf(deps.Stdout, "[dry-run] would mark #%d as done\n", issueNum)
		return 0
	}

	ts := deps.Now().UTC().Format(time.RFC3339)
	it.Status = LocalStatusDone
	it.Labels = SetStatusLabel(it.Labels, LocalStatusDone)
	it.LeaseExpiresAt = ""
	it.PausedUntil = ""
	it.UpdatedAt = ts
	it.Comments = append(it.Comments, Comment{
		CreatedAt: ts,
		Body:      "Marked status:done locally.",
	})
	lb.UpdatedAt = ts

	if err := SaveLocalBoard(deps.WorkDir, lb); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board done: %v\n", err)
		return 1
	}

	fmt.Fprintf(deps.Stdout, "slophound board done: marked #%d as done\n", issueNum)
	return 0
}

func printBoardCLIUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound board <done|export-github|cleanup-worktrees> [options]

Subcommands:
  done <N>           Mark local board item <N> as done in .slophound/board.json
  export-github      Promote unexported local board items to GitHub Issues
  cleanup-worktrees  Prune git worktrees whose linked issue is closed/done
`)
}

func printDoneUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound board done <N> [--local] [--dry-run]

Options:
  --local     Operate on local .slophound/board.json (default for board done)
  --dry-run   Preview status change without modifying .slophound/board.json
  -h, --help  Show board done usage
`)
}
