package syncer

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/contract"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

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

func ensureGitignoreEntry(targetDir, rootReal, entry string) error {
	rel := ".gitignore"
	if err := assertNoSymlinkAncestors(targetDir, rootReal, rel); err != nil {
		return err
	}
	dst := filepath.Join(targetDir, rel)
	existingBytes, err := os.ReadFile(dst)
	if os.IsNotExist(err) {
		return contract.WriteFileAtomic(dst, []byte(entry+"\n"), 0o644)
	}
	if err != nil {
		return err
	}

	existing := strings.ReplaceAll(string(existingBytes), "\r\n", "\n")
	lines := strings.Split(existing, "\n")
	seen := make(map[string]bool, len(lines))
	hasDirIgnore := false
	hasGlobIgnore := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		seen[trimmed] = true
		switch trimmed {
		case ".slophound/", "/.slophound/", ".slophound", "/.slophound":
			hasDirIgnore = true
		case ".slophound/*", "/.slophound/*":
			hasGlobIgnore = true
		}
	}

	var toAppend []string
	if hasDirIgnore {
		if !seen["!.slophound/"] && !seen["!/.slophound/"] {
			toAppend = append(toAppend, "!.slophound/")
		}
		if !seen[entry] && !seen["/"+entry] {
			toAppend = append(toAppend, entry)
		}
		if !seen["!.slophound/board.json"] && !seen["!/.slophound/board.json"] {
			toAppend = append(toAppend, "!.slophound/board.json")
		}
	} else if hasGlobIgnore {
		if !seen[entry] && !seen["/"+entry] {
			toAppend = append(toAppend, entry)
		}
		if !seen["!.slophound/board.json"] && !seen["!/.slophound/board.json"] {
			toAppend = append(toAppend, "!.slophound/board.json")
		}
	} else if !seen[entry] && !seen["/"+entry] {
		toAppend = append(toAppend, entry)
	}
	if len(toAppend) == 0 {
		return nil
	}

	addition := strings.Join(toAppend, "\n") + "\n"
	var updated string
	if existing == "" {
		updated = addition
	} else if strings.HasSuffix(existing, "\n") {
		updated = existing + addition
	} else {
		updated = existing + "\n" + addition
	}
	return contract.WriteFileAtomic(dst, []byte(updated), 0o644)
}
