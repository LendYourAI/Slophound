package syncer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/assets"
	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/packs/all"
)

const (
	agentsMarkerBegin = "<!-- slophound:begin -->"
	agentsMarkerEnd   = "<!-- slophound:end -->"
)

// Options configures injectable dependencies for init and sync.
type Options struct {
	Runner           board.Runner
	Stdout           io.Writer
	Stderr           io.Writer
	SlophoundVersion string
	SelfRoot         string
}

func (o Options) withDefaults() Options {
	if o.Runner == nil {
		o.Runner = board.ExecRunner{}
	}
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	if o.SlophoundVersion == "" {
		o.SlophoundVersion = "0.2.0"
	}
	return o
}

var coreSkills = []string{
	"task-board-claim",
	"slice-spec-and-verify",
	"independent-pr-review",
}

var corePersonas = []string{
	"spec-architect",
	"principal-craftsman",
	"ui-art-director",
	"adversarial-breaker",
	"reality-checker",
}

var coreClaudeAgents = []string{
	"spec-architect",
	"principal-craftsman",
	"ui-art-director",
	"adversarial-breaker",
	"reality-checker",
	"independent-pr-reviewer",
}

var githubLabels = []struct {
	name  string
	color string
	desc  string
}{
	{"status:ready", "0E8A16", "Unclaimed slice ready for pickup"},
	{"status:in-progress", "1D76DB", "Actively worked with 3h lease"},
	{"status:needs-review", "D93F0B", "Ready for independent second-AI PR review"},
	{"status:paused-quota", "FBCA04", "Paused on AI quota window with 6h hold"},
	{"status:changes-requested", "B60205", "Independent review requested fixes"},
	{"status:approved", "2EA44F", "Approved by independent AI review"},
	{"status:blocked-human", "5319E7", "Escalated to human CODEOWNERS after 3 review rounds"},
	{"status:done", "5319E7", "Completed and merged to main"},
}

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

type syncManifestEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type syncManifest struct {
	Version          int                 `json:"version"`
	SlophoundVersion string              `json:"slophound_version"`
	Packs            []string            `json:"packs"`
	SyncedFiles      []syncManifestEntry `json:"synced_files"`
	PreservedFiles   []string            `json:"preserved_files"`
}

type syncState struct {
	targetDir      string
	rootReal       string
	dryRun         bool
	force          bool
	stdout         io.Writer
	syncedFiles    []syncManifestEntry
	syncedSet      map[string]bool
	preservedFiles []string
	preservedSet   map[string]bool
}

// RunSync parses `slophound sync` arguments and syncs canonical assets into target-repo safely.
func RunSync(args []string, opts Options) int {
	opts = opts.withDefaults()
	dryRun := false
	force := false
	var cliPacks []string
	seenCLIPack := make(map[string]bool)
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
				printSyncUsage(opts.Stdout)
				return 0
			case arg == "--dry-run":
				dryRun = true
				continue
			case arg == "--force":
				force = true
				continue
			case arg == "--pack":
				if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
					fmt.Fprintln(opts.Stderr, "slophound sync: --pack requires a value")
					return 2
				}
				if !isValidPackToken(args[i+1]) {
					fmt.Fprintf(opts.Stderr, "slophound sync: invalid --pack name: %s\n", args[i+1])
					return 2
				}
				if !seenCLIPack[args[i+1]] {
					seenCLIPack[args[i+1]] = true
					cliPacks = append(cliPacks, args[i+1])
				}
				i++
				continue
			case strings.HasPrefix(arg, "--pack="):
				val := strings.TrimPrefix(arg, "--pack=")
				if !isValidPackToken(val) {
					fmt.Fprintf(opts.Stderr, "slophound sync: invalid --pack name: %s\n", val)
					return 2
				}
				if !seenCLIPack[val] {
					seenCLIPack[val] = true
					cliPacks = append(cliPacks, val)
				}
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(opts.Stderr, "slophound sync: unknown option: %s\n", arg)
				return 2
			}
		}

		if targetDir != "" {
			fmt.Fprintf(opts.Stderr, "slophound sync: unexpected argument: %s\n", arg)
			return 2
		}
		targetDir = arg
	}

	if targetDir == "" {
		fmt.Fprintln(opts.Stderr, "slophound sync: <target-repo> is required")
		printSyncUsage(opts.Stderr)
		return 2
	}
	if hasTraversal(targetDir) {
		fmt.Fprintf(opts.Stderr, "slophound sync: target path must not contain .. traversal: %s\n", targetDir)
		return 2
	}

	targetInfo, err := os.Lstat(targetDir)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(opts.Stderr, "slophound sync: target directory does not exist: %s\n", targetDir)
		} else {
			fmt.Fprintf(opts.Stderr, "slophound sync: stat %s: %v\n", targetDir, err)
		}
		return 2
	}
	if targetInfo.Mode()&os.ModeSymlink != 0 {
		fmt.Fprintf(opts.Stderr, "slophound sync: refusing symlink target directory: %s\n", targetDir)
		return 2
	}
	if !targetInfo.IsDir() {
		fmt.Fprintf(opts.Stderr, "slophound sync: target path is not a directory: %s\n", targetDir)
		return 2
	}

	targetReal, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "slophound sync: unable to resolve target directory: %s\n", targetDir)
		return 2
	}

	if opts.SelfRoot != "" {
		if selfReal, sErr := filepath.EvalSymlinks(opts.SelfRoot); sErr == nil && samePath(selfReal, targetReal) {
			fmt.Fprintf(opts.Stderr, "slophound sync: refusing to sync slophound onto itself (%s)\n", targetDir)
			return 2
		}
	}

	if err := preflightSyncPaths(targetDir, targetReal); err != nil {
		fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
		return 2
	}

	reg := all.DefaultRegistry()
	activePacks := make([]string, 0)
	seenPacks := make(map[string]bool)
	addPack := func(name string) {
		if name != "" && !seenPacks[name] {
			seenPacks[name] = true
			activePacks = append(activePacks, name)
		}
	}

	for _, cp := range cliPacks {
		p, ok := reg.Lookup(cp)
		if !ok {
			fmt.Fprintf(opts.Stderr, "slophound sync: unknown pack: %s\n", cp)
			return 2
		}
		addPack(p.Name())
	}

	cfgPath := filepath.Join(targetDir, ".slophound.json")
	var hasConfiguredPacks bool
	if cfgInfo, statErr := os.Lstat(cfgPath); statErr == nil && cfgInfo.Mode()&os.ModeSymlink == 0 {
		cfg, cfgErr := config.Load(targetDir)
		if cfgErr != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", cfgErr)
			return 2
		}
		if cfg.Packs != nil {
			hasConfiguredPacks = true
		}
		for _, cp := range cfg.Packs {
			if p, ok := reg.Lookup(cp); ok {
				addPack(p.Name())
			}
		}
	}

	if !hasConfiguredPacks {
		for _, detected := range config.DetectStacks(targetDir) {
			addPack(detected)
		}
	}

	for _, avail := range []string{"typescript", "python", "go", "rust", "php-vanilla"} {
		if nonSymlinkDirExists(filepath.Join(targetDir, "packs", avail)) ||
			nonSymlinkDirExists(filepath.Join(targetDir, "tools", "slophound", "packs", avail)) {
			addPack(avail)
		}
	}

	st := &syncState{
		targetDir:    targetDir,
		rootReal:     targetReal,
		dryRun:       dryRun,
		force:        force,
		stdout:       opts.Stdout,
		syncedSet:    make(map[string]bool),
		preservedSet: make(map[string]bool),
	}

	skillsDirExists := nonSymlinkDirExists(filepath.Join(targetDir, "skills"))
	personasDirExists := nonSymlinkDirExists(filepath.Join(targetDir, "personas"))

	// 1. Core canonical skills (.agents/skills/ always; legacy skills/ only if already present).
	for _, skill := range coreSkills {
		data, err := assets.ReadFile(".agents/skills/" + skill + "/SKILL.md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		if err := st.applyFile(data, ".agents/skills/"+skill+"/SKILL.md", false); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		if skillsDirExists {
			if err := st.applyFile(data, "skills/"+skill+"/SKILL.md", false); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
				return 2
			}
		}
	}

	// 2. Core canonical personas (.agents/personas/ always; legacy personas/ only if already present).
	for _, persona := range corePersonas {
		data, err := assets.ReadFile(".agents/personas/" + persona + ".md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		if err := st.applyFile(data, ".agents/personas/"+persona+".md", false); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		if personasDirExists {
			if err := st.applyFile(data, "personas/"+persona+".md", false); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
				return 2
			}
		}
	}

	// 3. Core .claude/agents/ shims (never delete repo-custom agents).
	for _, agent := range coreClaudeAgents {
		data, err := assets.ReadFile(".claude/agents/" + agent + ".md")
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		if err := st.applyFile(data, ".claude/agents/"+agent+".md", false); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
	}

	// 4. GitHub issue and PR templates.
	ghManaged := []struct {
		src string
		dst string
	}{
		{"templates/github/ISSUE_TEMPLATE/task-slice.yml", ".github/ISSUE_TEMPLATE/task-slice.yml"},
		{"templates/github/ISSUE_TEMPLATE/config.yml", ".github/ISSUE_TEMPLATE/config.yml"},
		{"templates/github/pull_request_template.md", ".github/pull_request_template.md"},
	}
	for _, item := range ghManaged {
		data, err := assets.ReadFile(item.src)
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		if err := st.applyFile(data, item.dst, false); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
	}

	// 5. CODEOWNERS: install only if missing unless --force is passed.
	coData, err := assets.ReadFile("templates/github/CODEOWNERS.example")
	if err != nil {
		fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
		return 2
	}
	if err := st.applyFile(coData, ".github/CODEOWNERS", true); err != nil {
		fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
		return 2
	}

	// 6. Always preserve repo-local guardrails.config.php.
	if err := st.markPreserved("guardrails.config.php"); err != nil {
		fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
		return 2
	}

	// 7. Optional or auto-detected stack packs.
	for _, packName := range activePacks {
		if packName == "php-vanilla" {
			if err := st.syncPHPVanillaPack(skillsDirExists); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
				return 2
			}
			continue
		}
		packSkills, err := assets.ListPackSkills(packName)
		if err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		for _, srcPath := range packSkills {
			data, err := assets.ReadFile(srcPath)
			if err != nil {
				fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
				return 2
			}
			skillName := extractSkillDirName(srcPath)
			if skillName == "" {
				continue
			}
			if err := st.applyFile(data, ".agents/skills/"+skillName+"/SKILL.md", true); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
				return 2
			}
		}
	}

	// 8. Record repo-local custom pack skills as preserved if not handled by pack sync.
	for _, localSkill := range []string{"ts-clean-slice", "py-clean-slice", "go-clean-slice", "rust-clean-slice", "backend-slice", "frontend-ui"} {
		agentsRel := ".agents/skills/" + localSkill + "/SKILL.md"
		if _, err := os.Lstat(filepath.Join(targetDir, filepath.FromSlash(agentsRel))); err == nil && !st.syncedSet[agentsRel] {
			if err := st.markPreserved(agentsRel); err != nil {
				fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
				return 2
			}
		}
		if skillsDirExists {
			skillsRel := "skills/" + localSkill + "/SKILL.md"
			if _, err := os.Lstat(filepath.Join(targetDir, filepath.FromSlash(skillsRel))); err == nil && !st.syncedSet[skillsRel] {
				if err := st.markPreserved(skillsRel); err != nil {
					fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
					return 2
				}
			}
		}
	}

	// 9. Write manifest ONLY on real sync (never during --dry-run).
	if !dryRun {
		manifestRel := ".agents/.slophound-manifest.json"
		if err := assertNoSymlinkAncestors(targetDir, targetReal, manifestRel); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: %v\n", err)
			return 2
		}
		manifest := syncManifest{
			Version:          1,
			SlophoundVersion: opts.SlophoundVersion,
			Packs:            nonNilStrings(activePacks),
			SyncedFiles:      nonNilEntries(st.syncedFiles),
			PreservedFiles:   nonNilStrings(st.preservedFiles),
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(manifest); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: encode manifest: %v\n", err)
			return 2
		}
		manifestPath := filepath.Join(targetDir, filepath.FromSlash(manifestRel))
		if err := contract.WriteFileAtomic(manifestPath, buf.Bytes(), 0o644); err != nil {
			fmt.Fprintf(opts.Stderr, "slophound sync: write manifest: %v\n", err)
			return 2
		}
		fmt.Fprintf(opts.Stdout, "slophound sync: updated %s\n", targetDir)
	} else {
		fmt.Fprintf(opts.Stdout, "slophound sync: dry-run complete for %s (zero files modified)\n", targetDir)
	}

	return 0
}

func (st *syncState) syncPHPVanillaPack(skillsDirExists bool) error {
	packRelDest := "packs/php-vanilla"
	if nonSymlinkDirExists(filepath.Join(st.targetDir, "tools", "slophound", "packs", "php-vanilla")) {
		packRelDest = "tools/slophound/packs/php-vanilla"
	}
	if err := assertNoSymlinkAncestors(st.targetDir, st.rootReal, packRelDest); err != nil {
		return err
	}

	for _, skill := range []string{"backend-slice", "frontend-ui"} {
		srcAsset := "packs/php-vanilla/skills/" + skill + "/SKILL.md"
		data, err := assets.ReadFile(srcAsset)
		if err != nil {
			return err
		}
		if err := st.applyFile(data, packRelDest+"/skills/"+skill+"/SKILL.md", false); err != nil {
			return err
		}
		if err := st.applyFile(data, ".agents/skills/"+skill+"/SKILL.md", true); err != nil {
			return err
		}
		if skillsDirExists {
			if err := st.applyFile(data, "skills/"+skill+"/SKILL.md", true); err != nil {
				return err
			}
		}
	}

	return st.markPreserved(packRelDest + "/guardrails.config.php")
}

func extractSkillDirName(srcAsset string) string {
	parts := strings.Split(strings.Trim(filepath.ToSlash(srcAsset), "/"), "/")
	// Expected format: packs/<pack>/skills/<skill-dir>/SKILL.md
	if len(parts) >= 5 && parts[0] == "packs" && parts[2] == "skills" {
		return parts[3]
	}
	return ""
}

func (st *syncState) applyFile(srcData []byte, relDst string, preserveUnlessForce bool) error {
	if err := assertNoSymlinkAncestors(st.targetDir, st.rootReal, relDst); err != nil {
		return err
	}
	dstPath := filepath.Join(st.targetDir, filepath.FromSlash(relDst))
	sum := sha256.Sum256(srcData)
	digest := hex.EncodeToString(sum[:])

	info, err := os.Lstat(dstPath)
	if os.IsNotExist(err) {
		fmt.Fprintf(st.stdout, "ADD %s\n", relDst)
		if !st.dryRun {
			if err := contract.WriteFileAtomic(dstPath, srcData, 0o644); err != nil {
				return err
			}
		}
		st.recordSynced(relDst, digest)
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", relDst, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("non-regular file blocks destination: %s", relDst)
	}

	if preserveUnlessForce && !st.force {
		return st.markPreserved(relDst)
	}

	existing, err := os.ReadFile(dstPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", relDst, err)
	}
	if bytes.Equal(existing, srcData) {
		fmt.Fprintf(st.stdout, "UNCHANGED %s\n", relDst)
	} else {
		fmt.Fprintf(st.stdout, "UPDATE %s\n", relDst)
		if !st.dryRun {
			if err := contract.WriteFileAtomic(dstPath, srcData, 0o644); err != nil {
				return err
			}
		}
	}
	st.recordSynced(relDst, digest)
	return nil
}

func (st *syncState) recordSynced(relPath, digest string) {
	st.syncedSet[relPath] = true
	st.syncedFiles = append(st.syncedFiles, syncManifestEntry{
		Path:   relPath,
		SHA256: digest,
	})
}

func (st *syncState) markPreserved(relPath string) error {
	if err := assertNoSymlinkAncestors(st.targetDir, st.rootReal, relPath); err != nil {
		return err
	}
	dstPath := filepath.Join(st.targetDir, filepath.FromSlash(relPath))
	if _, err := os.Lstat(dstPath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if st.preservedSet[relPath] {
		return nil
	}
	st.preservedSet[relPath] = true
	st.preservedFiles = append(st.preservedFiles, relPath)
	fmt.Fprintf(st.stdout, "PRESERVE %s\n", relPath)
	return nil
}

func preflightSyncPaths(targetDir, rootReal string) error {
	probes := []string{
		".slophound.json",
		".agents",
		".agents/skills",
		".agents/personas",
		".agents/.slophound-manifest.json",
		".claude",
		".claude/agents",
		".github",
		".github/ISSUE_TEMPLATE",
		".github/CODEOWNERS",
		".github/pull_request_template.md",
		"skills",
		"personas",
		"packs",
		"tools",
		"tools/slophound",
		"tools/slophound/packs",
		"guardrails.config.php",
	}
	for _, rel := range probes {
		if err := assertNoSymlinkAncestors(targetDir, rootReal, rel); err != nil {
			return err
		}
	}
	return nil
}

func assertNoSymlinkAncestors(targetDir, rootReal, relPath string) error {
	if relPath == "" || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") {
		return fmt.Errorf("invalid relative target path: %s", relPath)
	}
	if hasTraversal(relPath) {
		return fmt.Errorf("relative target path must not contain ..: %s", relPath)
	}

	rootInfo, err := os.Lstat(targetDir)
	if err != nil {
		return fmt.Errorf("stat target root %s: %w", targetDir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink target root: %s", targetDir)
	}

	cur := targetDir
	for _, seg := range strings.Split(filepath.ToSlash(relPath), "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("stat %s: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink path component: %s", cur)
		}
		if info.IsDir() {
			curReal, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return fmt.Errorf("unable to resolve directory: %s", cur)
			}
			if !isWithinRoot(rootReal, curReal) {
				return fmt.Errorf("path resolves outside target root: %s", cur)
			}
		}
	}
	return nil
}

func isWithinRoot(rootReal, candidateReal string) bool {
	if samePath(rootReal, candidateReal) {
		return true
	}
	rel, err := filepath.Rel(rootReal, candidateReal)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func samePath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func nonSymlinkDirExists(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink == 0 && info.IsDir()
}

func hasTraversal(p string) bool {
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isValidPackToken(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func writeManagedFile(targetDir, rootReal, relDst string, data []byte, force bool, mode os.FileMode) error {
	if err := assertNoSymlinkAncestors(targetDir, rootReal, relDst); err != nil {
		return err
	}
	dst := filepath.Join(targetDir, filepath.FromSlash(relDst))
	if _, err := os.Lstat(dst); err == nil && !force {
		return nil
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return contract.WriteFileAtomic(dst, data, mode)
}

func writeDefaultConfig(targetDir, rootReal string, packs []string, force bool) error {
	rel := ".slophound.json"
	if err := assertNoSymlinkAncestors(targetDir, rootReal, rel); err != nil {
		return err
	}
	dst := filepath.Join(targetDir, rel)
	if _, err := os.Lstat(dst); err == nil && !force {
		return nil
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}

	def := config.Default()
	def.NoNode = nil
	if packs == nil {
		packs = []string{}
	}
	def.Packs = packs

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(def); err != nil {
		return err
	}
	return contract.WriteFileAtomic(dst, buf.Bytes(), 0o644)
}

func upsertAgentsMD(targetDir, rootReal, snippet string, force bool) error {
	rel := "AGENTS.md"
	if err := assertNoSymlinkAncestors(targetDir, rootReal, rel); err != nil {
		return err
	}
	dst := filepath.Join(targetDir, rel)
	managedBlock := agentsMarkerBegin + "\n" + strings.TrimSpace(snippet) + "\n" + agentsMarkerEnd

	existingBytes, err := os.ReadFile(dst)
	if os.IsNotExist(err) {
		content := "# AGENTS.md\n\n" + managedBlock + "\n"
		return contract.WriteFileAtomic(dst, []byte(content), 0o644)
	}
	if err != nil {
		return err
	}

	existing := strings.ReplaceAll(string(existingBytes), "\r\n", "\n")
	beginIdx := strings.Index(existing, agentsMarkerBegin)
	endIdx := strings.Index(existing, agentsMarkerEnd)
	if beginIdx >= 0 && endIdx > beginIdx {
		if !force {
			return nil
		}
		afterEnd := endIdx + len(agentsMarkerEnd)
		updated := existing[:beginIdx] + managedBlock + existing[afterEnd:]
		return contract.WriteFileAtomic(dst, []byte(updated), 0o644)
	}

	trimmed := strings.TrimRight(existing, "\n")
	var updated string
	if trimmed == "" {
		updated = managedBlock + "\n"
	} else {
		updated = trimmed + "\n\n" + managedBlock + "\n"
	}
	return contract.WriteFileAtomic(dst, []byte(updated), 0o644)
}

func parseAgentsSelection(spec, targetDir string) (map[string]bool, error) {
	trimmed := strings.TrimSpace(strings.ToLower(spec))
	if trimmed == "" || trimmed == "auto" {
		selected := map[string]bool{
			"codex":  true,
			"claude": true,
			"cursor": true,
		}
		copilotPath := filepath.Join(targetDir, ".github", "copilot-instructions.md")
		if info, err := os.Lstat(copilotPath); err == nil && !info.IsDir() {
			selected["copilot"] = true
		}
		return selected, nil
	}
	if trimmed == "all" {
		return map[string]bool{
			"codex":   true,
			"claude":  true,
			"cursor":  true,
			"copilot": true,
		}, nil
	}

	selected := make(map[string]bool)
	for _, tok := range strings.Split(trimmed, ",") {
		name := strings.TrimSpace(tok)
		if name == "" {
			continue
		}
		switch name {
		case "codex", "claude", "cursor", "copilot":
			selected[name] = true
		default:
			return nil, fmt.Errorf("unknown --agents target %q (expected auto, all, or comma-separated claude,cursor,codex,copilot)", name)
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("--agents requires at least one target")
	}
	return selected, nil
}

func seedGitHubLabels(runner board.Runner, targetDir string) {
	if _, isExec := runner.(board.ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			return
		}
	}
	if _, _, err := runner.Run(targetDir, nil, "git", "-C", targetDir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return
	}
	out, _, err := runner.Run(targetDir, nil, "git", "-C", targetDir, "remote", "get-url", "origin")
	if err != nil {
		return
	}
	if !strings.Contains(strings.ToLower(string(out)), "github.com") {
		return
	}

	for _, lbl := range githubLabels {
		_, _, _ = runner.Run(
			targetDir, nil, "gh",
			"label", "create", lbl.name,
			"--color", lbl.color,
			"--description", lbl.desc,
			"--force",
		)
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	cp := append([]string(nil), in...)
	sort.Strings(cp)
	return cp
}

func nonNilEntries(in []syncManifestEntry) []syncManifestEntry {
	if in == nil {
		return []syncManifestEntry{}
	}
	return in
}

func printInitUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound init [--agents auto|all|claude,cursor,codex,copilot] [--force] [--no-labels] [--pack <name>] [target-dir]

Options:
  --agents <mode> IDE wiring targets (default 'auto')
  --force         Overwrite existing managed files and .slophound.json
  --no-labels     Skip creating status:* GitHub labels via gh
  --pack <name>   Enable a stack pack in .slophound.json (repeatable)
  -h, --help      Show init usage
`)
}

func printSyncUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound sync [--dry-run] [--pack <name>] [--force] [--] <target-repo>

Options:
  --dry-run       Report planned ADD/UPDATE/UNCHANGED/PRESERVE actions without writing files
  --pack <name>   Sync optional stack pack (repeatable; auto-detected if installed or configured)
  --force         Overwrite preserved custom files such as CODEOWNERS and pack skills
  -h, --help      Show sync usage
`)
}
