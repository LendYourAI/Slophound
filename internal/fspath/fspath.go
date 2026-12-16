package fspath

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ConfineRoot validates repoDir as a non-symlink directory and returns the
// normalized input path alongside its symlink-resolved real path.
func ConfineRoot(repoDir string) (dir string, rootReal string, err error) {
	dir = strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	} else {
		dir = filepath.Clean(dir)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", "", fmt.Errorf("stat repo dir %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink repo directory: %s", dir)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("repo path is not a directory: %s", dir)
	}
	rootReal, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo dir %s: %w", dir, err)
	}
	return dir, rootReal, nil
}

// IsWithinRoot reports whether candidateReal equals or resides inside rootReal.
func IsWithinRoot(rootReal, candidateReal string) bool {
	ca := filepath.Clean(rootReal)
	cb := filepath.Clean(candidateReal)
	if runtime.GOOS == "windows" && strings.EqualFold(ca, cb) {
		return true
	}
	if ca == cb {
		return true
	}
	rel, err := filepath.Rel(ca, cb)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ConfineDir walks relSegments under repoDir, rejecting symlinks, non-directories,
// and root escapes. When create is true, missing directory segments are created
// iteratively with os.Mkdir and re-verified.
func ConfineDir(repoDir string, relSegments []string, create bool) (dirPath string, exists bool, err error) {
	dir, rootReal, err := ConfineRoot(repoDir)
	if err != nil {
		return "", false, err
	}
	return confineDirFromRoot(dir, rootReal, relSegments, create)
}

func validateRelSegments(relSegments []string) ([]string, error) {
	cleaned := make([]string, 0, len(relSegments))
	for _, rawSeg := range relSegments {
		seg := strings.TrimSpace(rawSeg)
		if seg == "" || seg == "." || seg == ".." || strings.ContainsRune(seg, 0) || strings.ContainsAny(seg, `/\`) || filepath.VolumeName(seg) != "" {
			return nil, fmt.Errorf("invalid directory segment %q", rawSeg)
		}
		cleaned = append(cleaned, seg)
	}
	return cleaned, nil
}

func confineDirFromRoot(dir, rootReal string, relSegments []string, create bool) (string, bool, error) {
	segs, err := validateRelSegments(relSegments)
	if err != nil {
		return "", false, err
	}
	cur := dir
	for _, seg := range segs {
		cur = filepath.Join(cur, seg)
		info, lErr := os.Lstat(cur)
		if os.IsNotExist(lErr) {
			if !create {
				return "", false, nil
			}
			if mkErr := os.Mkdir(cur, 0o755); mkErr != nil && !os.IsExist(mkErr) {
				return "", false, fmt.Errorf("create %s: %w", cur, mkErr)
			}
			info, lErr = os.Lstat(cur)
		}
		if lErr != nil {
			return "", false, fmt.Errorf("stat %s: %w", cur, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", false, fmt.Errorf("refusing symlink directory: %s", cur)
		}
		if !info.IsDir() {
			return "", false, fmt.Errorf("%s is not a directory", cur)
		}
		curReal, eErr := filepath.EvalSymlinks(cur)
		if eErr != nil {
			return "", false, fmt.Errorf("resolve %s: %w", cur, eErr)
		}
		if !IsWithinRoot(rootReal, curReal) {
			return "", false, fmt.Errorf("%s resolves outside repository root", cur)
		}
	}
	return cur, true, nil
}

// ConfineExistingFile validates that ref resolves to an existing regular file
// inside repoDir without traversing or targeting any symlink, and returns its
// resolved real path.
func ConfineExistingFile(repoDir, ref string) (string, error) {
	dir, rootReal, err := ConfineRoot(repoDir)
	if err != nil {
		return "", err
	}
	rel, err := resolveConfinedRel(dir, rootReal, ref)
	if err != nil {
		return "", err
	}
	cur := rootReal
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("invalid path segment in %q", ref)
		}
		cur = filepath.Join(cur, part)
		info, lErr := os.Lstat(cur)
		if lErr != nil {
			return "", fmt.Errorf("stat %q: %w", ref, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("path %q traverses or targets a symlink", ref)
		}
	}
	realFile, eErr := filepath.EvalSymlinks(cur)
	if eErr != nil || !IsWithinRoot(rootReal, realFile) {
		return "", fmt.Errorf("path %q resolves outside repository root", ref)
	}
	info, sErr := os.Lstat(realFile)
	if sErr != nil || info.IsDir() || !info.Mode().IsRegular() {
		return "", fmt.Errorf("invalid target file %q", ref)
	}
	return realFile, nil
}

// ConfineOutputFile validates that outPath is a safe output file target inside
// repoDir. It walks existing prefix segments to reject symlinked parents or
// leaves and directory targets, and returns the target path under rootReal.
func ConfineOutputFile(repoDir, outPath string) (string, error) {
	dir, rootReal, err := ConfineRoot(repoDir)
	if err != nil {
		return "", err
	}
	rel, err := resolveConfinedRel(dir, rootReal, outPath)
	if err != nil {
		return "", err
	}
	cur := rootReal
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("output path %q has invalid segment", outPath)
		}
		cur = filepath.Join(cur, part)
		info, lErr := os.Lstat(cur)
		if os.IsNotExist(lErr) {
			break
		}
		if lErr != nil {
			return "", fmt.Errorf("stat output path %q: %w", outPath, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("output path %q traverses or targets a symlink", outPath)
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return "", fmt.Errorf("output path %q parent segment is not a directory", outPath)
			}
			curReal, eErr := filepath.EvalSymlinks(cur)
			if eErr != nil || !IsWithinRoot(rootReal, curReal) {
				return "", fmt.Errorf("output path %q resolves outside repository root", outPath)
			}
		} else {
			if info.IsDir() {
				return "", fmt.Errorf("output path %q is a directory", outPath)
			}
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("output path %q is not a regular file", outPath)
			}
			curReal, eErr := filepath.EvalSymlinks(cur)
			if eErr != nil || !IsWithinRoot(rootReal, curReal) {
				return "", fmt.Errorf("output path %q resolves outside repository root", outPath)
			}
		}
	}
	return filepath.Join(rootReal, rel), nil
}

// ConfineJoinedFile validates leaf under repoDir/relSegments, creating missing
// parent directories when createParent is true, and rejecting symlinks,
// directories, and root escapes.
func ConfineJoinedFile(repoDir string, relSegments []string, leaf string, createParent bool) (string, error) {
	if strings.TrimSpace(leaf) == "" || leaf == "." || strings.ContainsRune(leaf, 0) || strings.ContainsAny(leaf, `/\`) || strings.Contains(leaf, "..") || filepath.VolumeName(leaf) != "" {
		return "", fmt.Errorf("invalid filename %q", leaf)
	}
	segs, err := validateRelSegments(relSegments)
	if err != nil {
		return "", err
	}
	dir, rootReal, err := ConfineRoot(repoDir)
	if err != nil {
		return "", err
	}
	parentDir, exists, err := confineDirFromRoot(dir, rootReal, segs, createParent)
	if err != nil {
		return "", err
	}
	if !exists {
		parts := make([]string, 0, len(segs)+2)
		parts = append(parts, dir)
		parts = append(parts, segs...)
		parts = append(parts, leaf)
		return filepath.Join(parts...), nil
	}
	target := filepath.Join(parentDir, leaf)
	if info, lErr := os.Lstat(target); lErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing symlink file: %s", target)
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s is a directory", target)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", target)
		}
		targetReal, eErr := filepath.EvalSymlinks(target)
		if eErr != nil {
			return "", fmt.Errorf("resolve %s: %w", target, eErr)
		}
		if !IsWithinRoot(rootReal, targetReal) {
			return "", fmt.Errorf("%s resolves outside repository root", target)
		}
	} else if !os.IsNotExist(lErr) {
		return "", fmt.Errorf("stat %s: %w", target, lErr)
	}
	return target, nil
}

func resolveConfinedRel(dir, rootReal, rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || trimmed == "." {
		return "", fmt.Errorf("invalid path %q", rawPath)
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("invalid path %q", rawPath)
	}
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path %q must not contain '..' traversal", rawPath)
		}
	}
	if filepath.IsAbs(trimmed) {
		cleaned := filepath.Clean(trimmed)
		rel, err := filepath.Rel(rootReal, cleaned)
		if err != nil || !isSubRel(rel) {
			if dirAbs, aErr := filepath.Abs(dir); aErr == nil {
				if r2, e2 := filepath.Rel(dirAbs, cleaned); e2 == nil && isSubRel(r2) {
					rel = r2
					err = nil
				}
			}
		}
		if err != nil || !isSubRel(rel) {
			return "", fmt.Errorf("path %q resolves outside repository root", rawPath)
		}
		return rel, nil
	}
	if filepath.VolumeName(trimmed) != "" || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return "", fmt.Errorf("path %q resolves outside repository root", rawPath)
	}
	cleaned := filepath.Clean(trimmed)
	if !isSubRel(cleaned) {
		return "", fmt.Errorf("path %q resolves outside repository root", rawPath)
	}
	return cleaned, nil
}

func isSubRel(rel string) bool {
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}
