package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/LendYourAI/slophound/internal/cmdrun"
	"github.com/LendYourAI/slophound/internal/ctxcompile"
	"github.com/LendYourAI/slophound/internal/mcp"
	"github.com/LendYourAI/slophound/internal/work"
)

func (a *App) runWork(args []string) int {
	if len(args) == 0 {
		printWorkUsage(a.Stderr)
		return 2
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "-h", "--help", "help":
		printWorkUsage(a.Stdout)
		return 0
	case "prepare":
		return a.runWorkPrepare(rest)
	case "verify":
		return a.runWorkVerify(rest)
	default:
		fmt.Fprintf(a.Stderr, "slophound work: unknown subcommand %q\n", sub)
		printWorkUsage(a.Stderr)
		return 2
	}
}

func (a *App) runWorkPrepare(args []string) int {
	repoDir := "."
	envFile := "-"
	maxTokens := ctxcompile.DefaultMaxTokens
	format := "markdown"

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printWorkUsage(a.Stdout)
			return 0
		case arg == "--repo-dir":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "prepare", arg)
			if !ok {
				return 2
			}
			repoDir = val
			i = next
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--envelope":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "prepare", arg)
			if !ok {
				return 2
			}
			envFile = val
			i = next
		case strings.HasPrefix(arg, "--envelope="):
			envFile = strings.TrimPrefix(arg, "--envelope=")
		case arg == "--max-tokens":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "prepare", arg)
			if !ok {
				return 2
			}
			n, err := parsePositiveInt(val)
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound work prepare: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
			i = next
		case strings.HasPrefix(arg, "--max-tokens="):
			n, err := parsePositiveInt(strings.TrimPrefix(arg, "--max-tokens="))
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound work prepare: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
		case arg == "--format":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "prepare", arg)
			if !ok {
				return 2
			}
			format = strings.TrimSpace(val)
			i = next
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimSpace(strings.TrimPrefix(arg, "--format="))
		default:
			fmt.Fprintf(a.Stderr, "slophound work prepare: unknown option %s\n", arg)
			return 2
		}
	}
	if format != "markdown" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound work prepare: invalid --format %q (expected markdown or json)\n", format)
		return 2
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	raw, err := readWorkEnvelopeBytes(repoDir, envFile, a.Stdin)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound work prepare: %v\n", err)
		return 2
	}
	env, err := work.ParseEnvelope(raw)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound work prepare: %v\n", err)
		return 1
	}

	compiled, err := work.PrepareContext(repoDir, env, maxTokens, a.Runner)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound work prepare: %v\n", err)
		return 2
	}

	if format == "json" {
		data, jErr := ctxcompile.RenderJSON(compiled)
		if jErr != nil {
			fmt.Fprintf(a.Stderr, "slophound work prepare: %v\n", jErr)
			return 2
		}
		_, _ = a.Stdout.Write(data)
		return 0
	}
	fmt.Fprint(a.Stdout, ctxcompile.RenderMarkdown(compiled))
	return 0
}

func (a *App) runWorkVerify(args []string) int {
	repoDir := "."
	envFile := "-"
	maxTokens := cmdrun.DefaultMaxTokens
	proofOut := ""
	hasProofOut := false
	scrubEnv := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printWorkUsage(a.Stdout)
			return 0
		case arg == "--repo-dir":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "verify", arg)
			if !ok {
				return 2
			}
			repoDir = val
			i = next
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--envelope":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "verify", arg)
			if !ok {
				return 2
			}
			envFile = val
			i = next
		case strings.HasPrefix(arg, "--envelope="):
			envFile = strings.TrimPrefix(arg, "--envelope=")
		case arg == "--max-tokens":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "verify", arg)
			if !ok {
				return 2
			}
			n, err := parsePositiveInt(val)
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound work verify: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
			i = next
		case strings.HasPrefix(arg, "--max-tokens="):
			n, err := parsePositiveInt(strings.TrimPrefix(arg, "--max-tokens="))
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound work verify: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
		case arg == "--proof-out":
			val, next, ok := requireWorkVal(a.Stderr, args, i, "verify", arg)
			if !ok {
				return 2
			}
			proofOut = val
			hasProofOut = true
			i = next
		case strings.HasPrefix(arg, "--proof-out="):
			proofOut = strings.TrimPrefix(arg, "--proof-out=")
			hasProofOut = true
		case arg == "--scrub-env":
			scrubEnv = true
		default:
			fmt.Fprintf(a.Stderr, "slophound work verify: unknown option %s\n", arg)
			return 2
		}
	}
	if hasProofOut && strings.TrimSpace(proofOut) == "" {
		fmt.Fprintln(a.Stderr, "slophound work verify: --proof-out requires a non-empty path")
		return 2
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	raw, err := readWorkEnvelopeBytes(repoDir, envFile, a.Stdin)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound work verify: %v\n", err)
		return 2
	}
	env, err := work.ParseEnvelope(raw)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound work verify: %v\n", err)
		return 1
	}

	res, err := work.RunVerification(repoDir, env, maxTokens, scrubEnv, proofOut, a.Now)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound work verify: %v\n", err)
		return 2
	}
	fmt.Fprintln(a.Stdout, res.Digest)
	return res.ExitCode
}

func requireWorkVal(stderr io.Writer, args []string, idx int, sub, flag string) (string, int, bool) {
	if idx+1 >= len(args) {
		fmt.Fprintf(stderr, "slophound work %s: %s requires a value\n", sub, flag)
		return "", idx, false
	}
	return args[idx+1], idx + 1, true
}

func readWorkEnvelopeBytes(repoDir, path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		return io.ReadAll(stdin)
	}
	confined, err := mcp.ConfineFile(repoDir, path)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(confined)
}

func printWorkUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound work <prepare|verify> [options]

Interoperates with lendyour.ai /v1/work/claims UntrustedWorkEnvelope payloads.

Subcommands:
  prepare  Compile canonical cache-ordered context from an envelope JSON (--envelope <file|->)
  verify   Execute the envelope's verification_command via compressed runner and emit proof
`)
}
