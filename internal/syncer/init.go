package syncer

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/assets"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"os"
	"path/filepath"
	"strings"
)

// RunInit parses `slophound init` arguments and installs Slophound governance + multi-IDE rules.
func RunInit(args []string, opts Options) int {
	opts = opts.withDefaults()
	force := false
	noLabels := false
	agentsSpec := "auto"
	var cliPacks []string
	var targetDir string
	endOfOpts := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printInitUsage(opts.Stdout)
				return 0
			case arg == "--force":
				force = true
				continue
			case arg == "--no-labels":
				noLabels = true
				continue
			case arg == "--agents":
				if i+1 >= len(args) {
					fmt.Fprintln(opts.Stderr, "slophound init: --agents requires a value")
					return 2
				}
				agentsSpec = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--agents="):
				agentsSpec = strings.TrimPrefix(arg, "--agents=")
				continue
			case arg == "--pack":
				if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
					fmt.Fprintln(opts.Stderr, "slophound init: --pack requires a value")
					return 2
				}
				cliPacks = append(cliPacks, args[i+1])
				i++
				continue
			case strings.HasPrefix(arg, "--pack="):
				val := strings.TrimPrefix(arg, "--pack=")
				if strings.TrimSpace(val) == "" {
					fmt.Fprintln(opts.Stderr, "slophound init: --pack requires a value")
					return 2
				}
				cliPacks = append(cliPacks, val)
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(opts.Stderr, "slophound init: unknown option: %s\n", arg)
				return 2
			}
		}

		if targetDir != "" {
			fmt.Fprintf(opts.Stderr, "slophound init: unexpected argument: %s\n", arg)
			return 2
		}
		targetDir = arg
	}

	if targetDir == "" {
		targetDir = "."
	}

	ideSet, err := parseAgentsSelection(agentsSpec, targetDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
		return 2
	}

	if hasTraversal(targetDir) {
		fmt.Fprintf(opts.Stderr, "slophound init: target path must not contain .. traversal: %s\n", targetDir)
		return 2
	}

	if info, statErr := os.Lstat(targetDir); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			fmt.Fprintf(opts.Stderr, "slophound init: refusing symlink target directory: %s\n", targetDir)
			return 2
		}
		if !info.IsDir() {
			fmt.Fprintf(opts.Stderr, "slophound init: target path is not a directory: %s\n", targetDir)
			return 2
		}
	} else if !os.IsNotExist(statErr) {
		fmt.Fprintf(opts.Stderr, "slophound init: stat %s: %v\n", targetDir, statErr)
		return 2
	} else {
		if mkErr := os.MkdirAll(targetDir, 0o755); mkErr != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: create %s: %v\n", targetDir, mkErr)
			return 2
		}
	}

	rootReal, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "slophound init: resolve %s: %v\n", targetDir, err)
		return 2
	}

	reg := all.DefaultRegistry()
	selectedPacks := make([]string, 0)
	if len(cliPacks) > 0 {
		seen := make(map[string]bool)
		for _, raw := range cliPacks {
			p, ok := reg.Lookup(raw)
			if !ok {
				fmt.Fprintf(opts.Stderr, "slophound init: unknown pack: %s\n", raw)
				return 2
			}
			canon := p.Name()
			if !seen[canon] {
				seen[canon] = true
				selectedPacks = append(selectedPacks, canon)
			}
		}
	} else {
		selectedPacks = config.DetectStacks(targetDir)
	}

	// Install canonical skills into .agents/skills/.
	for _, skill := range coreSkills {
		data, err := assets.ReadFile(".agents/skills/" + skill + "/SKILL.md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := writeManagedFile(targetDir, rootReal, ".agents/skills/"+skill+"/SKILL.md", data, force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	// Install selected or auto-detected stack-pack skills into .agents/skills/.
	for _, packName := range selectedPacks {
		packSkills, err := assets.ListPackSkills(packName)
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		for _, srcPath := range packSkills {
			data, err := assets.ReadFile(srcPath)
			if err != nil {
				fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
				return 2
			}
			skillName := extractSkillDirName(srcPath)
			if skillName == "" {
				continue
			}
			// Install pack skills when absent; preserve user-customized skills under .agents/skills/ even on init --force.
			if err := writeManagedFile(targetDir, rootReal, ".agents/skills/"+skillName+"/SKILL.md", data, false, 0o644); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
				return 2
			}
		}
	}

	// Install canonical personas into .agents/personas/.
	for _, persona := range corePersonas {
		data, err := assets.ReadFile(".agents/personas/" + persona + ".md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := writeManagedFile(targetDir, rootReal, ".agents/personas/"+persona+".md", data, force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	// Install GitHub issue/PR templates and CODEOWNERS.
	ghCopies := []struct {
		src string
		dst string
	}{
		{"templates/github/ISSUE_TEMPLATE/task-slice.yml", ".github/ISSUE_TEMPLATE/task-slice.yml"},
		{"templates/github/ISSUE_TEMPLATE/config.yml", ".github/ISSUE_TEMPLATE/config.yml"},
		{"templates/github/pull_request_template.md", ".github/pull_request_template.md"},
		{"templates/github/CODEOWNERS.example", ".github/CODEOWNERS"},
	}
	for _, item := range ghCopies {
		data, err := assets.ReadFile(item.src)
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := writeManagedFile(targetDir, rootReal, item.dst, data, force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	// Write default .slophound.json unless present without --force.
	if err := writeDefaultConfig(targetDir, rootReal, selectedPacks, force); err != nil {
		fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
		return 2
	}

	// Ensure .slophound/active-task.json is ignored in .gitignore.
	if err := ensureGitignoreEntry(targetDir, rootReal, ".slophound/active-task.json"); err != nil {
		fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
		return 2
	}

	// Multi-IDE wiring.
	if ideSet["codex"] {
		snippetBytes, err := assets.ReadFile("internal/assets/ide/agents-snippet.md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := upsertAgentsMD(targetDir, rootReal, string(snippetBytes), force); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	if ideSet["claude"] {
		if err := writeManagedFile(targetDir, rootReal, "CLAUDE.md", []byte("@AGENTS.md\n"), force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		for _, agent := range coreClaudeAgents {
			data, err := assets.ReadFile(".claude/agents/" + agent + ".md")
			if err != nil {
				fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
				return 2
			}
			if err := writeManagedFile(targetDir, rootReal, ".claude/agents/"+agent+".md", data, force, 0o644); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
				return 2
			}
		}
		claudeSettings, err := assets.ReadFile("internal/assets/ide/claude-settings.json")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := writeManagedFile(targetDir, rootReal, ".claude/settings.slophound.json", claudeSettings, force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	if ideSet["cursor"] {
		cursorData, err := assets.ReadFile("internal/assets/ide/cursor-slophound.mdc")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := writeManagedFile(targetDir, rootReal, ".cursor/rules/slophound.mdc", cursorData, force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	if ideSet["copilot"] {
		copilotData, err := assets.ReadFile("internal/assets/ide/copilot-instructions.md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
		if err := writeManagedFile(targetDir, rootReal, ".github/copilot-instructions.md", copilotData, force, 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound init: %v\n", err)
			return 2
		}
	}

	if !noLabels {
		seedGitHubLabels(opts.Runner, targetDir)
	}

	fmt.Fprintf(opts.Stdout, "slophound: initialized repository governance in %s\n", targetDir)
	return 0
}
