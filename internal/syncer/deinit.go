package syncer

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/hooks"
)

// RunDeinit parses `slophound deinit` / `remove` arguments and cleanly strips Slophound
// governance, hooks, and IDE adapters while preserving user content.
func RunDeinit(args []string, opts Options) int {
	opts = opts.withDefaults()
	dryRun := false
	purge := false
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
				printDeinitUsage(opts.Stdout)
				return 0
			case arg == "--dry-run":
				dryRun = true
				continue
			case arg == "--purge":
				purge = true
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(opts.Stderr, "slophound deinit: unknown option: %s\n", arg)
				return 2
			}
		}
		if targetDir != "" {
			fmt.Fprintf(opts.Stderr, "slophound deinit: unexpected argument: %s\n", arg)
			return 2
		}
		targetDir = arg
	}

	if targetDir == "" {
		targetDir = "."
	}
	if hasTraversal(targetDir) {
		fmt.Fprintf(opts.Stderr, "slophound deinit: target path must not contain .. traversal: %s\n", targetDir)
		return 2
	}

	info, err := os.Lstat(targetDir)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(opts.Stderr, "slophound deinit: target directory does not exist: %s\n", targetDir)
		} else {
			fmt.Fprintf(opts.Stderr, "slophound deinit: stat %s: %v\n", targetDir, err)
		}
		return 2
	}
	if info.Mode()&os.ModeSymlink != 0 {
		fmt.Fprintf(opts.Stderr, "slophound deinit: refusing symlink target directory: %s\n", targetDir)
		return 2
	}
	if !info.IsDir() {
		fmt.Fprintf(opts.Stderr, "slophound deinit: target path is not a directory: %s\n", targetDir)
		return 2
	}

	rootReal, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "slophound deinit: resolve %s: %v\n", targetDir, err)
		return 2
	}
	if opts.SelfRoot != "" {
		if selfReal, sErr := filepath.EvalSymlinks(opts.SelfRoot); sErr == nil && samePath(selfReal, rootReal) {
			fmt.Fprintf(opts.Stderr, "slophound deinit: refusing to deinit slophound itself (%s)\n", targetDir)
			return 2
		}
	}

	d := &deinitState{
		targetDir: targetDir,
		rootReal:  rootReal,
		dryRun:    dryRun,
		purge:     purge,
		stdout:    opts.Stdout,
	}

	if err := d.execute(); err != nil {
		fmt.Fprintf(opts.Stderr, "slophound deinit: %v\n", err)
		return 2
	}
	if dryRun {
		fmt.Fprintf(opts.Stdout, "slophound deinit: dry-run complete for %s (zero files modified)\n", targetDir)
	} else {
		fmt.Fprintf(opts.Stdout, "slophound deinit: removed Slophound artifacts from %s\n", targetDir)
	}
	return 0
}

type deinitState struct {
	targetDir string
	rootReal  string
	dryRun    bool
	purge     bool
	stdout    io.Writer
}

func (d *deinitState) execute() error {
	// 1. Git hooks & IDE JSON hooks/MCP configs.
	if err := hooks.UninstallGitHooks(d.targetDir, d.dryRun, d.stdout); err != nil {
		return err
	}
	if err := hooks.DeinitIDEConfigs(d.targetDir, d.dryRun, d.stdout); err != nil {
		return err
	}

	// 2. AGENTS.md marker strip; CLAUDE.md & GEMINI.md wrapper strip; .aider.conf.yml read strip.
	if err := d.stripAgentsMD(); err != nil {
		return err
	}
	for _, wrapper := range []string{"CLAUDE.md", "GEMINI.md"} {
		if err := d.stripWrapperMD(wrapper); err != nil {
			return err
		}
	}
	if err := d.stripAiderConfig(); err != nil {
		return err
	}

	// 3. Dedicated Slophound-named IDE rule files & runtime artifacts.
	fixedManaged := []string{
		".cursor/rules/slophound.mdc",
		".windsurf/rules/slophound.md",
		".clinerules/slophound.md",
		".roo/rules/slophound.md",
		".kilocode/rules/slophound.md",
		".continue/rules/slophound.md",
		".claude/settings.slophound.json",
		".slophound/active-task.json",
		".agents/.slophound-manifest.json",
	}
	for _, rel := range fixedManaged {
		if err := d.removeRegularFile(rel); err != nil {
			return err
		}
	}

	// 4. Shared-name IDE rule files (remove if SHA matches embedded asset or --purge).
	if err := d.removeByAssetSHA("internal/assets/ide/copilot-instructions.md", ".github/copilot-instructions.md", d.purge); err != nil {
		return err
	}
	if err := d.removeByAssetSHA("internal/assets/ide/junie-guidelines.md", ".junie/guidelines.md", d.purge); err != nil {
		return err
	}

	// 5. Core Claude agents (never touch custom repo agents).
	for _, agent := range coreClaudeAgents {
		rel := ".claude/agents/" + agent + ".md"
		if err := d.removeByAssetSHA(rel, rel, d.purge); err != nil {
			return err
		}
	}

	// 6. Embedded core + pack skills and personas.
	if err := d.removeManagedSkills(); err != nil {
		return err
	}
	if err := d.removeManagedPersonas(); err != nil {
		return err
	}

	// 7. GitHub templates & CODEOWNERS (SHA-matched; preserve modified unless --purge).
	ghFiles := []struct {
		src string
		dst string
	}{
		{"templates/github/ISSUE_TEMPLATE/task-slice.yml", ".github/ISSUE_TEMPLATE/task-slice.yml"},
		{"templates/github/ISSUE_TEMPLATE/config.yml", ".github/ISSUE_TEMPLATE/config.yml"},
		{"templates/github/pull_request_template.md", ".github/pull_request_template.md"},
		{"templates/github/CODEOWNERS.example", ".github/CODEOWNERS"},
	}
	for _, item := range ghFiles {
		if err := d.removeByAssetSHA(item.src, item.dst, d.purge); err != nil {
			return err
		}
	}

	// 8. Purge-only config/board/gitignore cleanup.
	if d.purge {
		for _, rel := range []string{".slophound.json", ".slophound/board.json"} {
			if err := d.removeRegularFile(rel); err != nil {
				return err
			}
		}
		if err := d.stripGitignoreEntries(); err != nil {
			return err
		}
	}

	// 9. Clean empty managed directories safely bottom-up.
	if !d.dryRun {
		d.cleanupEmptyManagedDirs()
	}
	return nil
}

func (d *deinitState) stripAgentsMD() error {
	rel := "AGENTS.md"
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, rel); err != nil {
		return err
	}
	p := filepath.Join(d.targetDir, rel)
	info, err := os.Lstat(p)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	cleaned, changed, empty := stripAgentsMarkerBlock(string(raw))
	if !changed {
		return nil
	}
	if empty {
		fmt.Fprintf(d.stdout, "REMOVE %s\n", rel)
		if !d.dryRun {
			return os.Remove(p)
		}
		return nil
	}
	fmt.Fprintf(d.stdout, "STRIP %s\n", rel)
	if !d.dryRun {
		return contract.WriteFileAtomic(p, []byte(cleaned), 0o644)
	}
	return nil
}

func (d *deinitState) stripWrapperMD(rel string) error {
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, rel); err != nil {
		return err
	}
	p := filepath.Join(d.targetDir, rel)
	info, err := os.Lstat(p)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	var kept []string
	removed := false
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "@AGENTS.md" {
			removed = true
			continue
		}
		kept = append(kept, ln)
	}
	if !removed {
		return nil
	}
	if strings.TrimSpace(strings.Join(kept, "\n")) == "" {
		fmt.Fprintf(d.stdout, "REMOVE %s\n", rel)
		if !d.dryRun {
			return os.Remove(p)
		}
		return nil
	}
	fmt.Fprintf(d.stdout, "STRIP %s\n", rel)
	if !d.dryRun {
		return contract.WriteFileAtomic(p, []byte(strings.TrimRight(strings.Join(kept, "\n"), "\n")+"\n"), 0o644)
	}
	return nil
}

func (d *deinitState) stripAiderConfig() error {
	rel := ".aider.conf.yml"
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, rel); err != nil {
		return err
	}
	p := filepath.Join(d.targetDir, rel)
	info, err := os.Lstat(p)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	updated, changed, empty := removeAiderReadEntry(string(raw))
	if !changed {
		return nil
	}
	if empty {
		fmt.Fprintf(d.stdout, "REMOVE %s\n", rel)
		if !d.dryRun {
			return os.Remove(p)
		}
		return nil
	}
	fmt.Fprintf(d.stdout, "STRIP %s\n", rel)
	if !d.dryRun {
		return contract.WriteFileAtomic(p, []byte(updated), 0o644)
	}
	return nil
}

func (d *deinitState) stripGitignoreEntries() error {
	rel := ".gitignore"
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, rel); err != nil {
		return err
	}
	p := filepath.Join(d.targetDir, rel)
	info, err := os.Lstat(p)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	var kept []string
	removed := false
	for _, ln := range lines {
		tr := strings.TrimSpace(ln)
		if tr == ".slophound/active-task.json" || tr == "/.slophound/active-task.json" ||
			tr == "!.slophound/" || tr == "!/.slophound/" ||
			tr == "!.slophound/board.json" || tr == "!/.slophound/board.json" {
			removed = true
			continue
		}
		kept = append(kept, ln)
	}
	if !removed {
		return nil
	}
	if strings.TrimSpace(strings.Join(kept, "\n")) == "" {
		fmt.Fprintf(d.stdout, "REMOVE %s\n", rel)
		if !d.dryRun {
			return os.Remove(p)
		}
		return nil
	}
	fmt.Fprintf(d.stdout, "STRIP %s\n", rel)
	if !d.dryRun {
		return contract.WriteFileAtomic(p, []byte(strings.TrimRight(strings.Join(kept, "\n"), "\n")+"\n"), 0o644)
	}
	return nil
}
