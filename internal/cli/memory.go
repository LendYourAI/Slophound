package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LendYourAI/slophound/internal/memory"
)

func (a *App) runMemory(args []string) int {
	if len(args) == 0 {
		printMemoryUsage(a.Stderr)
		return 2
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "-h", "--help", "help":
		printMemoryUsage(a.Stdout)
		return 0
	case "list":
		return a.runMemoryList(rest)
	case "for-paths":
		return a.runMemoryForPaths(rest)
	case "propose":
		return a.runMemoryPropose(rest)
	case "verify":
		return a.runMemoryVerify(rest)
	case "prune":
		return a.runMemoryPrune(rest)
	case "sync":
		return a.runMemorySync(rest)
	default:
		fmt.Fprintf(a.Stderr, "slophound memory: unknown subcommand %q\n", sub)
		printMemoryUsage(a.Stderr)
		return 2
	}
}

func (a *App) runMemoryList(args []string) int {
	repoDir := "."
	staleOnly := false
	kindFilter := ""
	format := "text"

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMemoryUsage(a.Stdout)
			return 0
		case arg == "--stale":
			staleOnly = true
		case arg == "--repo-dir" && i+1 < len(args):
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--kind" && i+1 < len(args):
			kindFilter = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--kind="):
			kindFilter = strings.TrimSpace(strings.TrimPrefix(arg, "--kind="))
		case strings.HasPrefix(arg, "--kind="):
			kindFilter = strings.TrimSpace(strings.TrimPrefix(arg, "--kind="))
		case arg == "--format" && i+1 < len(args):
			format = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimSpace(strings.TrimPrefix(arg, "--format="))
		default:
			fmt.Fprintf(a.Stderr, "slophound memory list: unknown option %s\n", arg)
			return 2
		}
	}
	if format != "text" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound memory list: invalid --format %q (expected text or json)\n", format)
		return 2
	}
	if kindFilter != "" && !memory.IsValidKind(kindFilter) {
		fmt.Fprintf(a.Stderr, "slophound memory list: invalid --kind %q\n", kindFilter)
		return 2
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	cards, err := memory.LoadAll(repoDir)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory list: %v\n", err)
		return 2
	}
	cards, err = memory.DetectStaleness(repoDir, a.Runner, cards)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory list: %v\n", err)
		return 2
	}

	filtered := make([]memory.Card, 0, len(cards))
	for _, c := range cards {
		if staleOnly && !c.Stale {
			continue
		}
		if kindFilter != "" && c.Kind != kindFilter {
			continue
		}
		filtered = append(filtered, c)
	}

	if format == "json" {
		return a.encodeJSONOut(filtered, "slophound memory list")
	}
	if len(filtered) == 0 {
		fmt.Fprintln(a.Stdout, "No matching memory cards.")
		return 0
	}
	for _, c := range filtered {
		status := "fresh"
		if c.Stale {
			status = fmt.Sprintf("STALE (%s)", strings.Join(c.StaleFiles, ", "))
		}
		fmt.Fprintf(a.Stdout, "[%s] %s | %s | paths=%s | %s\n", c.Kind, c.ID, c.Title, strings.Join(c.Paths, ","), status)
	}
	return 0
}

func (a *App) runMemoryForPaths(args []string) int {
	repoDir := "."
	maxTokens := memory.DefaultForPathsMaxTokens
	kindFilter := ""
	format := "markdown"
	var targets []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMemoryUsage(a.Stdout)
			return 0
		case arg == "--":
			targets = append(targets, args[i+1:]...)
			i = len(args)
		case arg == "--repo-dir" && i+1 < len(args):
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--max-tokens" && i+1 < len(args):
			n, err := parsePositiveInt(args[i+1])
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound memory for-paths: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
			i++
		case strings.HasPrefix(arg, "--max-tokens="):
			n, err := parsePositiveInt(strings.TrimPrefix(arg, "--max-tokens="))
			if err != nil {
				fmt.Fprintf(a.Stderr, "slophound memory for-paths: invalid --max-tokens: %v\n", err)
				return 2
			}
			maxTokens = n
		case arg == "--kind" && i+1 < len(args):
			kindFilter = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--kind="):
			kindFilter = strings.TrimSpace(strings.TrimPrefix(arg, "--kind="))
		case arg == "--format" && i+1 < len(args):
			format = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimSpace(strings.TrimPrefix(arg, "--format="))
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(a.Stderr, "slophound memory for-paths: unknown option %s\n", arg)
			return 2
		default:
			targets = append(targets, arg)
		}
	}

	if format != "markdown" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound memory for-paths: invalid --format %q (expected markdown or json)\n", format)
		return 2
	}
	if kindFilter != "" && !memory.IsValidKind(kindFilter) {
		fmt.Fprintf(a.Stderr, "slophound memory for-paths: invalid --kind %q\n", kindFilter)
		return 2
	}
	if len(targets) == 0 {
		fmt.Fprintln(a.Stderr, "slophound memory for-paths: at least one path or glob is required")
		return 2
	}

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	cards, err := memory.LoadAll(repoDir)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory for-paths: %v\n", err)
		return 2
	}
	cards, err = memory.DetectStaleness(repoDir, a.Runner, cards)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory for-paths: %v\n", err)
		return 2
	}

	res, err := memory.ForPaths(cards, targets, kindFilter, maxTokens)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory for-paths: %v\n", err)
		return 2
	}
	if format == "json" {
		return a.encodeJSONOut(res, "slophound memory for-paths")
	}

	if len(res.Cards) == 0 {
		fmt.Fprintf(a.Stdout, "No matching memory cards (omitted=%d).\n", res.OmittedCount)
		return 0
	}
	for _, c := range res.Cards {
		staleNote := ""
		if c.Stale {
			staleNote = fmt.Sprintf(" [STALE: %s]", strings.Join(c.StaleFiles, ", "))
		}
		fmt.Fprintf(a.Stdout, "### [%s] `%s` — %s%s\n", c.Kind, c.ID, c.Title, staleNote)
		fmt.Fprintf(a.Stdout, "_Paths: %s_\n\n%s\n\n", strings.Join(c.Paths, ", "), c.Body)
	}
	if res.OmittedCount > 0 {
		fmt.Fprintf(a.Stdout, "_Omitted %d matching card(s) due to max_tokens=%d._\n", res.OmittedCount, res.MaxTokens)
	}
	return 0
}

func (a *App) runMemoryPropose(args []string) int {
	repoDir := "."
	var req memory.ProposeRequest
	var pathsRaw []string
	bodyFile := ""

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMemoryUsage(a.Stdout)
			return 0
		case arg == "--repo-dir" && i+1 < len(args):
			repoDir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		case arg == "--id" && i+1 < len(args):
			req.ID = args[i+1]
			i++
		case arg == "--title" && i+1 < len(args):
			req.Title = args[i+1]
			i++
		case arg == "--kind" && i+1 < len(args):
			req.Kind = args[i+1]
			i++
		case arg == "--paths" && i+1 < len(args):
			for _, p := range strings.Split(args[i+1], ",") {
				if t := strings.TrimSpace(p); t != "" {
					pathsRaw = append(pathsRaw, t)
				}
			}
			i++
		case arg == "--evidence" && i+1 < len(args):
			req.Evidence = args[i+1]
			i++
		case arg == "--body" && i+1 < len(args):
			req.Body = args[i+1]
			i++
		case arg == "--body-file" && i+1 < len(args):
			bodyFile = args[i+1]
			i++
		case arg == "--force":
			req.Force = true
		default:
			fmt.Fprintf(a.Stderr, "slophound memory propose: unknown option %s\n", arg)
			return 2
		}
	}

	if bodyFile != "" {
		rawBody, err := readBodyInput(bodyFile, a.Stdin)
		if err != nil {
			fmt.Fprintf(a.Stderr, "slophound memory propose: %v\n", err)
			return 2
		}
		req.Body = rawBody
	}
	req.Paths = pathsRaw

	repoDir = resolveCLIRepoDir(a.WorkDir, repoDir)
	card, err := memory.Propose(repoDir, a.Runner, a.Now, req)
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound memory propose: %v\n", err)
		return 1
	}
	fmt.Fprintf(a.Stdout, "Wrote %s (id=%s, kind=%s, commit=%s)\n", card.RelPath, card.ID, card.Kind, card.VerifiedCommit)
	return 0
}

func (a *App) encodeJSONOut(v any, prefix string) int {
	enc := json.NewEncoder(a.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(a.Stderr, "%s: %v\n", prefix, err)
		return 2
	}
	return 0
}
