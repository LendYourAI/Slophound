package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/LendYourAI/slophound/internal/cmdrun"
)

func (a *App) runCmdRun(args []string) int {
	repoDir := "."
	maxTokens := cmdrun.DefaultMaxTokens
	proofOut := ""
	hasProofOut := false
	scrubEnv := false
	var cmdArgs []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			cmdArgs = append(cmdArgs, args[i+1:]...)
			break
		}
		switch {
		case arg == "-h" || arg == "--help":
			printRunUsage(a.Stdout)
			return 0
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound run: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--max-tokens":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound run: --max-tokens requires a value")
				return 2
			}
			n, err := parsePositiveInt(args[i+1])
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound run: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
			i++
		case strings.HasPrefix(arg, "--max-tokens="):
			n, err := parsePositiveInt(strings.TrimPrefix(arg, "--max-tokens="))
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound run: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
		case arg == "--proof-out":
			if i+1 >= len(args) {
				fmt.Fprintln(a.Stderr, "slophound run: --proof-out requires a value")
				return 2
			}
			proofOut = args[i+1]
			hasProofOut = true
			i++
		case strings.HasPrefix(arg, "--proof-out="):
			proofOut = strings.TrimPrefix(arg, "--proof-out=")
			hasProofOut = true
		case arg == "--scrub-env":
			scrubEnv = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(a.Stderr, "slophound run: unknown option %s\n", arg)
			return 2
		default:
			cmdArgs = append(cmdArgs, args[i:]...)
			i = len(args)
		}
	}

	if hasProofOut && strings.TrimSpace(proofOut) == "" {
		fmt.Fprintln(a.Stderr, "slophound run: --proof-out requires a non-empty path")
		return 2
	}

	if len(cmdArgs) == 0 {
		fmt.Fprintln(a.Stderr, "slophound run: command is required after '--'")
		printRunUsage(a.Stderr)
		return 2
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	res, err := cmdrun.Run(cmdrun.Options{
		RepoDir:   repoDir,
		Command:   cmdArgs,
		MaxTokens: maxTokens,
		ProofOut:  proofOut,
		ScrubEnv:  scrubEnv,
		Now:       a.Now,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound run: %v\n", err)
		return 2
	}

	fmt.Fprintln(a.Stdout, res.Digest)
	return res.ExitCode
}

func printRunUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound run [options] -- <command...>

Executes a build/test command, writes the full redacted log to .slophound/logs/,
and emits a token-bounded compressed summary or failure digest.

Options:
  --repo-dir <dir>    Target repository directory (default '.')
  --max-tokens <N>    Maximum digest token budget (default 1200)
  --proof-out <path>  Write ProofOfExecution JSON digest to confined path
  --scrub-env         Strip sensitive environment variables before execution
  -h, --help          Show run usage
`)
}
