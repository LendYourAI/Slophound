package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/contract"
)

// SyncAgentDocs updates a concise, token-budgeted managed block in AGENTS.md / CLAUDE.md
// pointing agents to .slophound/memory/ and Slophound's MCP/CLI context tools.
func SyncAgentDocs(repoDir string, runner board.Runner, maxTokens int) (SyncResult, error) {
	if maxTokens <= 0 {
		maxTokens = DefaultSyncMaxTokens
	}
	_, rootReal, err := confineRoot(repoDir)
	if err != nil {
		return SyncResult{}, err
	}

	cards, err := LoadAll(repoDir)
	if err != nil {
		return SyncResult{}, err
	}
	cards, err = DetectStaleness(repoDir, runner, cards)
	if err != nil {
		return SyncResult{}, err
	}

	block := buildManagedMemoryBlock(cards, maxTokens)
	res := SyncResult{
		TotalCards:      len(cards),
		EstimatedTokens: EstimateTokens(block),
	}
	for _, c := range cards {
		if c.Kind == KindInvariant && hasAnyGlobalGlob(c.Paths) {
			res.GlobalCards++
		}
	}

	if err := upsertManagedMemoryFile(repoDir, rootReal, "AGENTS.md", block, true); err != nil {
		return SyncResult{}, err
	}
	res.UpdatedFiles = append(res.UpdatedFiles, "AGENTS.md")

	claudePath := filepath.Join(repoDir, "CLAUDE.md")
	if info, statErr := os.Lstat(claudePath); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return SyncResult{}, fmt.Errorf("refusing symlink file: CLAUDE.md")
		}
		if info.Mode().IsRegular() {
			raw, rErr := os.ReadFile(claudePath)
			if rErr != nil {
				return SyncResult{}, rErr
			}
			if strings.TrimSpace(string(raw)) == "@AGENTS.md" {
				res.SkippedFiles = append(res.SkippedFiles, "CLAUDE.md (delegates to @AGENTS.md)")
			} else {
				if uErr := upsertManagedMemoryFile(repoDir, rootReal, "CLAUDE.md", block, false); uErr != nil {
					return SyncResult{}, uErr
				}
				res.UpdatedFiles = append(res.UpdatedFiles, "CLAUDE.md")
			}
		}
	} else if !os.IsNotExist(statErr) {
		return SyncResult{}, statErr
	}

	return res, nil
}

func buildManagedMemoryBlock(cards []Card, maxTokens int) string {
	var globalInvariants []Card
	staleCount := 0
	for _, c := range cards {
		if c.Stale {
			staleCount++
		}
		if c.Kind == KindInvariant && hasAnyGlobalGlob(c.Paths) {
			globalInvariants = append(globalInvariants, c)
		}
	}

	var b strings.Builder
	b.WriteString(MemoryMarkerBegin + "\n")
	b.WriteString("## Shared Project Memory & Token-Efficient Context\n")
	b.WriteString("- Canonical memory store: `.slophound/memory/`")
	fmt.Fprintf(&b, " (%d cards, %d stale). Never duplicate rules across tool-specific files.\n", len(cards), staleCount)
	b.WriteString("- Before reading files, call `context_compile` / `memory_for_paths` (MCP) or `slophound context --paths <glob>` / `slophound memory for-paths <path>`.\n")
	b.WriteString("- Run tests/builds via `run_compressed` (MCP) or `slophound run -- <cmd>` to avoid log bloat.\n")

	for _, inv := range globalInvariants {
		line := fmt.Sprintf("- Global invariant `%s`: %s\n", inv.ID, sanitizeSingleLine(inv.Title))
		if EstimateTokens(b.String()+line+MemoryMarkerEnd+"\n") > maxTokens {
			b.WriteString("- Additional global invariants omitted for token budget; query `slophound memory list --kind invariant`.\n")
			break
		}
		b.WriteString(line)
	}
	b.WriteString(MemoryMarkerEnd)
	return b.String()
}

func upsertManagedMemoryFile(repoDir, rootReal, relName, managedBlock string, createIfMissing bool) error {
	dst := filepath.Join(repoDir, relName)
	info, err := os.Lstat(dst)
	if os.IsNotExist(err) {
		if !createIfMissing {
			return nil
		}
		content := "# " + relName + "\n\n" + managedBlock + "\n"
		return contract.WriteFileAtomic(dst, []byte(content), 0o644)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink file: %s", relName)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", relName)
	}
	realPath, err := filepath.EvalSymlinks(dst)
	if err != nil {
		return err
	}
	if !isWithinRoot(rootReal, realPath) {
		return fmt.Errorf("%s resolves outside repository root", relName)
	}

	raw, err := os.ReadFile(dst)
	if err != nil {
		return err
	}
	existing := strings.ReplaceAll(string(raw), "\r\n", "\n")
	beginIdx := strings.Index(existing, MemoryMarkerBegin)
	endIdx := strings.Index(existing, MemoryMarkerEnd)

	var updated string
	if beginIdx >= 0 && endIdx > beginIdx {
		endFull := endIdx + len(MemoryMarkerEnd)
		updated = existing[:beginIdx] + managedBlock + existing[endFull:]
	} else {
		trimmed := strings.TrimRight(existing, "\n")
		if trimmed == "" {
			updated = managedBlock + "\n"
		} else {
			updated = trimmed + "\n\n" + managedBlock + "\n"
		}
	}
	return contract.WriteFileAtomic(dst, []byte(updated), 0o644)
}

func sanitizeSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}
