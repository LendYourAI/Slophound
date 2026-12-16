package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/LendYourAI/slophound/internal/memory"
)

func (a *App) runMemoryVerify(args []string) int {
	repoDir := "."
	var id string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMemoryUsage(a.Stdout)
			return 0
		case arg == "--repo-dir" && i+1 < len(args):
			repoDir = args[i+1]
			i++
		case arg == "--":
			if i+1 < len(args) {
				id = args[i+1]
			}
			i = len(args)
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(a.Stderr, "slophound memory verify: unknown option %s\n", arg)
			return 2
		default:
			id = arg
		}
	}
	if strings.TrimSpace(id) == "" {
		fmt.Fprintln(a.Stderr, "slophound memory verify: <id> is required")
		return 2
	}
	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	card, err := memory.Verify(repoDir, a.Runner, a.Now, id)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory verify: %v\n", err)
		return 1
	}
	fmt.Fprintf(a.Stdout, "Verified %s at commit %s\n", card.ID, card.VerifiedCommit)
	return 0
}

func (a *App) runMemoryPrune(args []string) int {
	repoDir := "."
	staleFlag := false
	dryRun := false
	yes := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMemoryUsage(a.Stdout)
			return 0
		case arg == "--stale":
			staleFlag = true
		case arg == "--dry-run":
			dryRun = true
		case arg == "--yes" || arg == "-y":
			yes = true
		case arg == "--repo-dir" && i+1 < len(args):
			repoDir = args[i+1]
			i++
		default:
			fmt.Fprintf(a.Stderr, "slophound memory prune: unknown option %s\n", arg)
			return 2
		}
	}
	if !staleFlag {
		fmt.Fprintln(a.Stderr, "slophound memory prune: --stale is required")
		return 2
	}
	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	staleCards, err := memory.PruneStale(repoDir, a.Runner, true)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory prune: %v\n", err)
		return 2
	}
	if len(staleCards) == 0 {
		fmt.Fprintln(a.Stdout, "No stale memory cards found.")
		return 0
	}
	for _, c := range staleCards {
		fmt.Fprintf(a.Stdout, "STALE %s (%s): changed=%s\n", c.ID, c.RelPath, strings.Join(c.StaleFiles, ", "))
	}
	if dryRun {
		return 0
	}
	if !yes {
		fmt.Fprintf(a.Stdout, "Prune %d stale card(s)? [y/N]: ", len(staleCards))
		reader := bufio.NewReader(a.Stdin)
		ans, _ := reader.ReadString('\n')
		low := strings.ToLower(strings.TrimSpace(ans))
		if low != "y" && low != "yes" {
			fmt.Fprintln(a.Stdout, "Aborted.")
			return 0
		}
	}
	pruned, err := memory.PruneStale(repoDir, a.Runner, false)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory prune: %v\n", err)
		return 2
	}
	fmt.Fprintf(a.Stdout, "Pruned %d stale memory card(s).\n", len(pruned))
	return 0
}

func (a *App) runMemorySync(args []string) int {
	repoDir := "."
	maxTokens := memory.DefaultSyncMaxTokens
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMemoryUsage(a.Stdout)
			return 0
		case arg == "--repo-dir" && i+1 < len(args):
			repoDir = args[i+1]
			i++
		case arg == "--max-tokens" && i+1 < len(args):
			n, err := parsePositiveInt(args[i+1])
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound memory sync: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
			i++
		default:
			fmt.Fprintf(a.Stderr, "slophound memory sync: unknown option %s\n", arg)
			return 2
		}
	}
	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	res, err := memory.SyncAgentDocs(repoDir, a.Runner, maxTokens)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory sync: %v\n", err)
		return 2
	}
	fmt.Fprintf(a.Stdout, "Synced memory block (%d tokens, %d cards) -> %s\n",
		res.EstimatedTokens, res.TotalCards, strings.Join(res.UpdatedFiles, ", "))
	return 0
}

func validateMemoryFindings(repoDir string, skipSecrets bool) ([]Finding, error) {
	issues, err := memory.ValidateRepo(repoDir)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, iss := range issues {
		if skipSecrets && iss.RuleID == "memory-secret" {
			continue
		}
		out = append(out, Finding{
			RuleID:   iss.RuleID,
			Severity: "error",
			Path:     iss.Path,
			Line:     iss.Line,
			Message:  iss.Message,
		})
	}
	return out, nil
}

func readBodyInput(path string, stdin io.Reader) (string, error) {
	if path == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(stdin)
		return string(b), err
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

func printMemoryUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound memory <subcommand> [options]

Subcommands:
  list       List memory cards with optional --stale, --kind, --format text|json
  for-paths  Select path-matched cards within --max-tokens (default 1500)
  propose    Create and validate a new memory card pinned to git HEAD
  verify     Refresh verified_commit to HEAD on an existing card
  prune      List (--dry-run) or remove stale memory cards (--stale)
  sync       Update managed <!-- slophound:memory:begin --> block in AGENTS.md / CLAUDE.md
`)
}
