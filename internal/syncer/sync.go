package syncer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/assets"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/packs/all"
	"os"
	"path/filepath"
	"strings"
)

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
