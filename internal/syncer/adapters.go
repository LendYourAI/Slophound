package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/assets"
	"github.com/LendYourAI/slophound/internal/hooks"
)

type ideRuleSpec struct {
	asset               string
	dst                 string
	preserveUnlessForce bool
}

var ideRuleFiles = []ideRuleSpec{
	{"internal/assets/ide/cursor-slophound.mdc", ".cursor/rules/slophound.mdc", false},
	{"internal/assets/ide/windsurf-slophound.md", ".windsurf/rules/slophound.md", false},
	{"internal/assets/ide/copilot-instructions.md", ".github/copilot-instructions.md", true},
	{"internal/assets/ide/cline-slophound.md", ".clinerules/slophound.md", false},
	{"internal/assets/ide/cline-slophound.md", ".roo/rules/slophound.md", false},
	{"internal/assets/ide/cline-slophound.md", ".kilocode/rules/slophound.md", false},
	{"internal/assets/ide/continue-slophound.md", ".continue/rules/slophound.md", false},
	{"internal/assets/ide/junie-guidelines.md", ".junie/guidelines.md", true},
}

func parseAgentsSelection(spec, targetDir string) (map[string]bool, bool, error) {
	trimmed := strings.TrimSpace(strings.ToLower(spec))
	if trimmed == "" || trimmed == "auto" {
		selected := map[string]bool{"codex": true}
		if pathExists(targetDir, ".claude") || pathExists(targetDir, "CLAUDE.md") {
			selected["claude"] = true
		}
		if pathExists(targetDir, ".cursor") {
			selected["cursor"] = true
		}
		if pathExists(targetDir, ".windsurf") {
			selected["windsurf"] = true
		}
		if pathExists(targetDir, ".vscode") || pathExists(targetDir, ".github/copilot-instructions.md") {
			selected["copilot"] = true
		}
		if pathExists(targetDir, ".gemini") || pathExists(targetDir, "GEMINI.md") {
			selected["gemini"] = true
		}
		if pathExists(targetDir, ".clinerules") || pathExists(targetDir, ".roo") || pathExists(targetDir, ".kilocode") {
			selected["cline"] = true
		}
		if pathExists(targetDir, ".continue") {
			selected["continue"] = true
		}
		if pathExists(targetDir, ".junie") || pathExists(targetDir, ".idea") {
			selected["jetbrains"] = true
		}
		if pathExists(targetDir, ".aider.conf.yml") || hasDotPrefixEntry(targetDir, ".aider") {
			selected["aider"] = true
		}
		return selected, false, nil
	}

	if trimmed == "all" {
		return map[string]bool{
			"codex":     true,
			"claude":    true,
			"cursor":    true,
			"windsurf":  true,
			"copilot":   true,
			"gemini":    true,
			"cline":     true,
			"continue":  true,
			"jetbrains": true,
			"aider":     true,
		}, true, nil
	}

	selected := map[string]bool{"codex": true}
	count := 0
	for _, tok := range strings.Split(trimmed, ",") {
		name := strings.TrimSpace(tok)
		if name == "" {
			continue
		}
		switch name {
		case "codex", "claude", "cursor", "windsurf", "copilot", "gemini", "cline", "continue", "jetbrains", "aider":
			selected[name] = true
			count++
		default:
			return nil, false, fmt.Errorf("unknown --agents target %q (expected auto, all, or comma-separated claude,cursor,windsurf,copilot,gemini,cline,continue,jetbrains,aider,codex)", name)
		}
	}
	if count == 0 {
		return nil, false, fmt.Errorf("--agents requires at least one target")
	}
	return selected, true, nil
}

func installIDEAdapters(targetDir, rootReal string, ideSet map[string]bool, explicit, force bool) error {
	// Universal Core AGENTS.md is always installed.
	snippetBytes, err := assets.ReadFile("internal/assets/ide/agents-snippet.md")
	if err != nil {
		return err
	}
	if err := upsertAgentsMD(targetDir, rootReal, string(snippetBytes), force); err != nil {
		return err
	}

	if ideSet["claude"] {
		if err := writeManagedFile(targetDir, rootReal, "CLAUDE.md", []byte("@AGENTS.md\n"), force, 0o644); err != nil {
			return err
		}
		for _, agent := range coreClaudeAgents {
			data, err := assets.ReadFile(".claude/agents/" + agent + ".md")
			if err != nil {
				return err
			}
			if err := writeManagedFile(targetDir, rootReal, ".claude/agents/"+agent+".md", data, force, 0o644); err != nil {
				return err
			}
		}
		claudeSettings, err := assets.ReadFile("internal/assets/ide/claude-settings.json")
		if err != nil {
			return err
		}
		if err := writeManagedFile(targetDir, rootReal, ".claude/settings.slophound.json", claudeSettings, force, 0o644); err != nil {
			return err
		}
	}

	if ideSet["cursor"] {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/cursor-slophound.mdc", ".cursor/rules/slophound.mdc", force); err != nil {
			return err
		}
	}
	if ideSet["windsurf"] {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/windsurf-slophound.md", ".windsurf/rules/slophound.md", force); err != nil {
			return err
		}
	}
	if ideSet["copilot"] {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/copilot-instructions.md", ".github/copilot-instructions.md", force); err != nil {
			return err
		}
		if nonSymlinkDirExists(filepath.Join(targetDir, ".vscode")) {
			if err := hooks.InstallVSCode(targetDir); err != nil {
				return err
			}
		}
	}
	if ideSet["gemini"] {
		if err := writeManagedFile(targetDir, rootReal, "GEMINI.md", []byte("@AGENTS.md\n"), force, 0o644); err != nil {
			return err
		}
		if nonSymlinkDirExists(filepath.Join(targetDir, ".gemini")) {
			if err := hooks.InstallGemini(targetDir); err != nil {
				return err
			}
		}
	}
	if ideSet["cline"] {
		if err := installClineAdapters(targetDir, rootReal, explicit, force); err != nil {
			return err
		}
	}
	if ideSet["continue"] {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/continue-slophound.md", ".continue/rules/slophound.md", force); err != nil {
			return err
		}
	}
	if ideSet["jetbrains"] {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/junie-guidelines.md", ".junie/guidelines.md", force); err != nil {
			return err
		}
	}
	if ideSet["aider"] {
		if err := upsertAiderConfigFile(targetDir, rootReal); err != nil {
			return err
		}
	}
	return nil
}

func installClineAdapters(targetDir, rootReal string, explicit, force bool) error {
	clinerulesPath := filepath.Join(targetDir, ".clinerules")
	clinerulesInfo, statErr := os.Lstat(clinerulesPath)
	switch {
	case statErr == nil && clinerulesInfo.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("refusing symlink path component: %s", clinerulesPath)
	case statErr == nil && clinerulesInfo.IsDir():
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/cline-slophound.md", ".clinerules/slophound.md", force); err != nil {
			return err
		}
	case os.IsNotExist(statErr) && explicit:
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/cline-slophound.md", ".clinerules/slophound.md", force); err != nil {
			return err
		}
	}

	if pathExists(targetDir, ".roo") {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/cline-slophound.md", ".roo/rules/slophound.md", force); err != nil {
			return err
		}
	}
	if pathExists(targetDir, ".kilocode") {
		if err := writeAssetFile(targetDir, rootReal, "internal/assets/ide/cline-slophound.md", ".kilocode/rules/slophound.md", force); err != nil {
			return err
		}
	}
	return nil
}

func writeAssetFile(targetDir, rootReal, srcAsset, relDst string, force bool) error {
	data, err := assets.ReadFile(srcAsset)
	if err != nil {
		return err
	}
	return writeManagedFile(targetDir, rootReal, relDst, data, force, 0o644)
}

func syncIDEAdapters(st *syncState) error {
	// Sync AGENTS.md only when it already exists with a Slophound marker block.
	agentsPath := filepath.Join(st.targetDir, "AGENTS.md")
	if info, err := os.Lstat(agentsPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink path component: %s", agentsPath)
		}
		if info.Mode().IsRegular() {
			raw, rErr := os.ReadFile(agentsPath)
			if rErr != nil {
				return rErr
			}
			norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
			if _, _, ok := findAgentsMarkerSpan(norm); ok && !st.dryRun {
				snippetBytes, sErr := assets.ReadFile("internal/assets/ide/agents-snippet.md")
				if sErr != nil {
					return sErr
				}
				if err := upsertAgentsMD(st.targetDir, st.rootReal, string(snippetBytes), true); err != nil {
					return err
				}
			}
		}
	}

	// Sync .claude/agents/ and settings.slophound.json only if Claude adapter is present.
	if pathExists(st.targetDir, ".claude") || pathExists(st.targetDir, "CLAUDE.md") {
		for _, agent := range coreClaudeAgents {
			data, err := assets.ReadFile(".claude/agents/" + agent + ".md")
			if err != nil {
				return err
			}
			if err := st.applyFile(data, ".claude/agents/"+agent+".md", false); err != nil {
				return err
			}
		}
		if regularFileExists(filepath.Join(st.targetDir, ".claude", "settings.slophound.json")) {
			data, err := assets.ReadFile("internal/assets/ide/claude-settings.json")
			if err != nil {
				return err
			}
			if err := st.applyFile(data, ".claude/settings.slophound.json", false); err != nil {
				return err
			}
		}
	}

	for _, spec := range ideRuleFiles {
		dst := filepath.Join(st.targetDir, filepath.FromSlash(spec.dst))
		if !regularFileExists(dst) {
			continue
		}
		data, err := assets.ReadFile(spec.asset)
		if err != nil {
			return err
		}
		if err := st.applyFile(data, spec.dst, spec.preserveUnlessForce); err != nil {
			return err
		}
	}
	return nil
}

func pathExists(targetDir, rel string) bool {
	_, err := os.Lstat(filepath.Join(targetDir, filepath.FromSlash(rel)))
	return err == nil
}

func regularFileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular()
}

func hasDotPrefixEntry(targetDir, prefix string) bool {
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), prefix) {
			return true
		}
	}
	return false
}
