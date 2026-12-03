package syncer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"io"
	"os"
	"path/filepath"
)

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
