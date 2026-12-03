package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/assets"
)

func (d *deinitState) removeManagedSkills() error {
	skillPaths, err := assets.ListSkills()
	if err != nil {
		return err
	}
	for _, src := range skillPaths {
		data, err := assets.ReadFile(src)
		if err != nil {
			return err
		}
		wantSHA := sha256HexBytes(data)
		var skillName string
		if strings.HasPrefix(src, ".agents/skills/") {
			parts := strings.Split(src, "/")
			if len(parts) >= 4 {
				skillName = parts[2]
			}
		} else {
			skillName = extractSkillDirName(src)
		}
		if skillName == "" {
			continue
		}
		for _, dst := range []string{
			".agents/skills/" + skillName + "/SKILL.md",
			"skills/" + skillName + "/SKILL.md",
		} {
			if err := d.removeIfMatchesSHA(dst, wantSHA, d.purge); err != nil {
				return err
			}
		}
		if strings.HasPrefix(src, "packs/php-vanilla/skills/") {
			for _, dst := range []string{
				"packs/php-vanilla/skills/" + skillName + "/SKILL.md",
				"tools/slophound/packs/php-vanilla/skills/" + skillName + "/SKILL.md",
			} {
				if err := d.removeIfMatchesSHA(dst, wantSHA, d.purge); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (d *deinitState) removeManagedPersonas() error {
	personaPaths, err := assets.ListPersonas()
	if err != nil {
		return err
	}
	for _, src := range personaPaths {
		data, err := assets.ReadFile(src)
		if err != nil {
			return err
		}
		wantSHA := sha256HexBytes(data)
		base := filepath.Base(src)
		for _, dst := range []string{src, "personas/" + base} {
			if err := d.removeIfMatchesSHA(dst, wantSHA, d.purge); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *deinitState) removeByAssetSHA(srcAsset, relDst string, forceRemove bool) error {
	data, err := assets.ReadFile(srcAsset)
	if err != nil {
		return err
	}
	return d.removeIfMatchesSHA(relDst, sha256HexBytes(data), forceRemove)
}

func (d *deinitState) removeIfMatchesSHA(relDst, wantSHA string, forceRemove bool) error {
	if blocked, err := parentBlockedByRegularFile(d.targetDir, relDst); err != nil {
		return err
	} else if blocked {
		return nil
	}
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, relDst); err != nil {
		return err
	}
	p := filepath.Join(d.targetDir, filepath.FromSlash(relDst))
	info, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	if !forceRemove {
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if sha256HexBytes(raw) != wantSHA {
			fmt.Fprintf(d.stdout, "PRESERVE %s\n", relDst)
			return nil
		}
	}
	fmt.Fprintf(d.stdout, "REMOVE %s\n", relDst)
	if !d.dryRun {
		return os.Remove(p)
	}
	return nil
}

func (d *deinitState) removeRegularFile(relDst string) error {
	if blocked, err := parentBlockedByRegularFile(d.targetDir, relDst); err != nil {
		return err
	} else if blocked {
		return nil
	}
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, relDst); err != nil {
		return err
	}
	p := filepath.Join(d.targetDir, filepath.FromSlash(relDst))
	info, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	fmt.Fprintf(d.stdout, "REMOVE %s\n", relDst)
	if !d.dryRun {
		return os.Remove(p)
	}
	return nil
}

func (d *deinitState) cleanupEmptyManagedDirs() {
	for _, skillParent := range []string{".agents/skills", "skills", "packs/php-vanilla/skills", "tools/slophound/packs/php-vanilla/skills"} {
		fullParent := filepath.Join(d.targetDir, filepath.FromSlash(skillParent))
		if !nonSymlinkDirExists(fullParent) {
			continue
		}
		entries, err := os.ReadDir(fullParent)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() {
				d.removeDirIfEmpty(skillParent + "/" + ent.Name())
			}
		}
	}

	dirs := []string{
		".claude/agents", ".claude",
		".cursor/rules", ".cursor",
		".windsurf/rules", ".windsurf",
		".vscode",
		".gemini",
		".clinerules",
		".roo/rules", ".roo",
		".kilocode/rules", ".kilocode",
		".continue/rules", ".continue",
		".junie",
		".github/ISSUE_TEMPLATE", ".github",
		".slophound",
		".agents/personas", ".agents/skills", ".agents",
		"personas", "skills",
		"packs/php-vanilla/skills", "packs/php-vanilla", "packs",
		"tools/slophound/packs/php-vanilla/skills", "tools/slophound/packs/php-vanilla",
		"tools/slophound/packs", "tools/slophound", "tools",
	}
	for _, rel := range dirs {
		d.removeDirIfEmpty(rel)
	}
}

func (d *deinitState) removeDirIfEmpty(rel string) {
	if blocked, err := parentBlockedByRegularFile(d.targetDir, rel); err != nil || blocked {
		return
	}
	if err := assertNoSymlinkAncestors(d.targetDir, d.rootReal, rel); err != nil {
		return
	}
	p := filepath.Join(d.targetDir, filepath.FromSlash(rel))
	if !nonSymlinkDirExists(p) {
		return
	}
	entries, err := os.ReadDir(p)
	if err != nil || len(entries) != 0 {
		return
	}
	_ = os.Remove(p)
}

func parentBlockedByRegularFile(targetDir, relPath string) (bool, error) {
	parts := strings.Split(filepath.ToSlash(relPath), "/")
	if len(parts) <= 1 {
		return false, nil
	}
	cur := targetDir
	for _, seg := range parts[:len(parts)-1] {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("refusing symlink path component: %s", cur)
		}
		if !info.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

func sha256HexBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
