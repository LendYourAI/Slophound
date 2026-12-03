package plan

import (
	"fmt"
	"io"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
)

// RunCLI dispatches `slophound plan <init|check|preview|apply|unblock>` commands.
func RunCLI(args []string, deps Deps) int {
	if deps.Stdout == nil {
		deps.Stdout = io.Discard
	}
	if deps.Stderr == nil {
		deps.Stderr = io.Discard
	}
	if strings.TrimSpace(deps.WorkDir) == "" {
		deps.WorkDir = "."
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage(deps.Stdout)
		if len(args) == 0 {
			return 2
		}
		return 0
	}

	sub := args[0]
	rest := args[1:]
	switch sub {
	case "init":
		return runInit(rest, deps)
	case "check":
		return runCheck(rest, deps)
	case "preview":
		return runPreview(rest, deps)
	case "apply":
		return runApply(rest, deps)
	case "unblock":
		return board.RunUnblock(rest, toBoardDeps(deps))
	default:
		fmt.Fprintf(deps.Stderr, "slophound plan: unknown subcommand %q\n", sub)
		printUsage(deps.Stderr)
		return 2
	}
}

func runCheck(args []string, deps Deps) int {
	manifestPath, repoDir, format, allowCollisions, helpShown, code := parseManifestFlags("check", args, deps)
	if helpShown {
		printCheckUsage(deps.Stdout)
		return 0
	}
	if code != 0 {
		return code
	}
	if format != "text" && format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound plan check: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	m, err := LoadManifest(manifestPath, deps.Stdin)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan check: %v\n", err)
		return 2
	}
	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan check: %v\n", err)
		return 2
	}
	rep := Check(m, cfg, allowCollisions)

	if format == "json" {
		if err := RenderJSON(deps.Stdout, rep); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound plan check: %v\n", err)
			return 2
		}
	} else {
		RenderCheckText(deps.Stdout, rep)
	}
	if !rep.OK {
		return 1
	}
	return 0
}

func runPreview(args []string, deps Deps) int {
	manifestPath, repoDir, format, allowCollisions, helpShown, code := parseManifestFlags("preview", args, deps)
	if helpShown {
		printPreviewUsage(deps.Stdout)
		return 0
	}
	if code != 0 {
		return code
	}
	if format != "text" && format != "markdown" && format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound plan preview: invalid --format %q (expected text, markdown, or json)\n", format)
		return 2
	}

	m, err := LoadManifest(manifestPath, deps.Stdin)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan preview: %v\n", err)
		return 2
	}
	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan preview: %v\n", err)
		return 2
	}
	rep := Check(m, cfg, allowCollisions)
	if !rep.OK {
		RenderCheckText(deps.Stderr, rep)
		return 1
	}

	switch format {
	case "json":
		if err := RenderJSON(deps.Stdout, rep); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound plan preview: %v\n", err)
			return 2
		}
	case "markdown":
		RenderPreviewMarkdown(deps.Stdout, m, rep)
	default:
		RenderPreviewText(deps.Stdout, m, rep)
	}
	return 0
}

func runApply(args []string, deps Deps) int {
	var manifestPath, explicitRepo, outMap string
	repoDir := deps.WorkDir
	dryRun := false
	localMode := false
	allowCollisions := false
	format := "text"

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printApplyUsage(deps.Stdout)
			return 0
		case arg == "--dry-run":
			dryRun = true
		case arg == "--local":
			localMode = true
		case arg == "--allow-collisions":
			allowCollisions = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound plan apply: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound plan apply: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--out-map":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound plan apply: --out-map requires a value")
				return 2
			}
			outMap = args[i+1]
			i++
		case strings.HasPrefix(arg, "--out-map="):
			outMap = strings.TrimPrefix(arg, "--out-map=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound plan apply: --format requires a value")
				return 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case strings.HasPrefix(arg, "-") && arg != "-":
			fmt.Fprintf(deps.Stderr, "slophound plan apply: unknown option %s\n", arg)
			return 2
		default:
			if manifestPath == "" {
				manifestPath = arg
			} else {
				fmt.Fprintf(deps.Stderr, "slophound plan apply: unexpected argument %s\n", arg)
				return 2
			}
		}
	}

	if manifestPath == "" {
		fmt.Fprintln(deps.Stderr, "slophound plan apply: manifest path is required")
		return 2
	}
	if format != "text" && format != "json" {
		fmt.Fprintf(deps.Stderr, "slophound plan apply: invalid --format %q (expected text or json)\n", format)
		return 2
	}

	m, err := LoadManifest(manifestPath, deps.Stdin)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan apply: %v\n", err)
		return 2
	}
	cfg, err := config.Load(repoDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan apply: %v\n", err)
		return 2
	}
	rep := Check(m, cfg, allowCollisions)
	if !rep.OK {
		RenderCheckText(deps.Stderr, rep)
		return 1
	}

	bDeps := toBoardDeps(deps)
	bDeps.WorkDir = repoDir
	res, err := Apply(m, rep, ApplyOptions{
		Deps:    bDeps,
		Repo:    explicitRepo,
		RepoDir: repoDir,
		DryRun:  dryRun,
		Local:   localMode,
		OutMap:  outMap,
	})
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan apply: %v\n", err)
		return 1
	}

	if format == "json" {
		if err := RenderJSON(deps.Stdout, res); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound plan apply: %v\n", err)
			return 2
		}
		return 0
	}

	mode := "created"
	if res.DryRun {
		mode = "dry-run"
	}
	fmt.Fprintf(deps.Stdout, "slophound plan apply (%s, repo=%s): %d slice(s)\n", mode, res.Repo, len(res.Items))
	for _, it := range res.Items {
		fmt.Fprintf(deps.Stdout, "  Wave %d | %-6s -> #%d [%s] %s\n", it.Wave, it.SliceID, it.IssueNumber, it.Label, it.Title)
	}
	return 0
}

func parseManifestFlags(sub string, args []string, deps Deps) (manifestPath, repoDir, format string, allowCollisions, helpShown bool, exitCode int) {
	repoDir = deps.WorkDir
	format = "text"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			return "", "", "", false, true, 0
		case arg == "--allow-collisions":
			allowCollisions = true
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound plan %s: --repo-dir requires a value\n", sub)
				return "", "", "", false, false, 2
			}
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--format":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound plan %s: --format requires a value\n", sub)
				return "", "", "", false, false, 2
			}
			format = args[i+1]
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case strings.HasPrefix(arg, "-") && arg != "-":
			fmt.Fprintf(deps.Stderr, "slophound plan %s: unknown option %s\n", sub, arg)
			return "", "", "", false, false, 2
		default:
			if manifestPath == "" {
				manifestPath = arg
			} else {
				fmt.Fprintf(deps.Stderr, "slophound plan %s: unexpected argument %s\n", sub, arg)
				return "", "", "", false, false, 2
			}
		}
	}
	if manifestPath == "" {
		fmt.Fprintf(deps.Stderr, "slophound plan %s: manifest path is required\n", sub)
		return "", "", "", false, false, 2
	}
	return manifestPath, repoDir, format, allowCollisions, false, 0
}

func toBoardDeps(deps Deps) board.Deps {
	return board.Deps{
		Stdout:  deps.Stdout,
		Stderr:  deps.Stderr,
		Runner:  deps.Runner,
		WorkDir: deps.WorkDir,
		Now:     deps.Now,
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound plan <init|check|preview|apply|unblock> [options]

Subcommands:
  init                   Write a starter slices.json manifest matching plan-manifest.v1.json
  check <slices.json>    Validate DAG contracts, Goldilocks bounds, and parallel path overlaps
  preview <slices.json>  Render wave schedule table and Mermaid flowchart LR diagram
  apply <slices.json>    Create topological GitHub issues (status:ready / status:blocked)
  unblock                Promote open status:blocked issues once all #N dependencies close
`)
}

func printCheckUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound plan check <slices.json> [--repo-dir <dir>] [--allow-collisions] [--format text|json]\n")
}

func printPreviewUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound plan preview <slices.json> [--repo-dir <dir>] [--allow-collisions] [--format text|markdown|json]\n")
}

func printApplyUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound plan apply <slices.json> [--local] [--dry-run] [--allow-collisions] [--repo <owner/repo>] [--repo-dir <dir>] [--out-map <file>] [--format text|json]\n")
}
