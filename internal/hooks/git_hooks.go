package hooks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func resolveConfinedRepoRoot(repoDir string) (string, error) {
	info, err := os.Lstat(repoDir)
	if err != nil {
		return "", fmt.Errorf("stat repo dir %s: %w", repoDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink repo directory: %s", repoDir)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", repoDir)
	}
	rootReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve repo dir %s: %w", repoDir, err)
	}
	return rootReal, nil
}

func resolveConfinedHooksDir(repoDir string, create bool) (string, error) {
	rootReal, err := resolveConfinedRepoRoot(repoDir)
	if err != nil {
		return "", err
	}

	gitPath := filepath.Join(repoDir, ".git")
	gitInfo, err := os.Lstat(gitPath)
	if err != nil {
		return "", fmt.Errorf("not a git repository (missing .git in %s)", repoDir)
	}
	if gitInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink .git directory: %s", gitPath)
	}
	if !gitInfo.IsDir() {
		return "", fmt.Errorf(".git in %s is not a directory", repoDir)
	}
	if err := ensureInsideRoot(rootReal, gitPath); err != nil {
		return "", err
	}

	hooksDir := filepath.Join(gitPath, "hooks")
	hooksInfo, err := os.Lstat(hooksDir)
	if err != nil {
		if os.IsNotExist(err) {
			if !create {
				return "", nil
			}
			if mkErr := os.MkdirAll(hooksDir, 0o755); mkErr != nil {
				return "", fmt.Errorf("create %s: %w", hooksDir, mkErr)
			}
			return hooksDir, nil
		}
		return "", fmt.Errorf("stat %s: %w", hooksDir, err)
	}
	if hooksInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink hooks directory: %s", hooksDir)
	}
	if !hooksInfo.IsDir() {
		return "", fmt.Errorf("%s is not a directory", hooksDir)
	}
	if err := ensureInsideRoot(rootReal, hooksDir); err != nil {
		return "", err
	}
	return hooksDir, nil
}

func ensureInsideRoot(rootReal, targetPath string) error {
	targetReal, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", targetPath, err)
	}
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return fmt.Errorf("confine %s: %w", targetPath, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("path resolves outside repository root: %s", targetPath)
	}
	return nil
}

func assertNotSymlinkFile(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink hook file: %s", path)
	}
	if info.IsDir() {
		return fmt.Errorf("hook path is a directory: %s", path)
	}
	return nil
}

func buildHookBlock(subCmd string) string {
	return fmt.Sprintf(`%s
if command -v slophound >/dev/null 2>&1; then
  slophound %s || exit $?
elif [ -x "./bin/slophound" ]; then
  ./bin/slophound %s || exit $?
else
  printf 'slophound: binary not found on PATH; run slophound %s manually\n' >&2
  exit 1
fi
%s`, markerBegin, subCmd, subCmd, subCmd, markerEnd)
}

func upsertHookBlock(existing, block string) string {
	norm := strings.ReplaceAll(existing, "\r\n", "\n")
	if strings.TrimSpace(norm) == "" {
		return "#!/bin/sh\n\n" + block + "\n"
	}
	if beginIdx, endIdx, ok := findMarkerSpan(norm); ok {
		before := strings.TrimRight(norm[:beginIdx], "\n")
		after := strings.TrimLeft(norm[endIdx:], "\n")
		var parts []string
		if before != "" {
			parts = append(parts, before)
		}
		parts = append(parts, block)
		if after != "" {
			parts = append(parts, strings.TrimRight(after, "\n"))
		}
		return strings.Join(parts, "\n\n") + "\n"
	}
	trimmed := strings.TrimRight(norm, "\n")
	return trimmed + "\n\n" + block + "\n"
}

func removeHookBlock(existing string) (string, bool) {
	norm := strings.ReplaceAll(existing, "\r\n", "\n")
	beginIdx, endIdx, ok := findMarkerSpan(norm)
	if !ok {
		return existing, false
	}
	before := strings.TrimRight(norm[:beginIdx], "\n")
	after := strings.TrimLeft(norm[endIdx:], "\n")
	switch {
	case before == "" && after == "":
		return "", true
	case before == "":
		return strings.TrimRight(after, "\n") + "\n", true
	case after == "":
		return before + "\n", true
	default:
		return before + "\n\n" + strings.TrimRight(after, "\n") + "\n", true
	}
}

func findMarkerSpan(content string) (int, int, bool) {
	beginIdx := strings.Index(content, markerBegin)
	if beginIdx < 0 {
		return 0, 0, false
	}
	rest := content[beginIdx+len(markerBegin):]
	endRel := strings.Index(rest, markerEnd)
	if endRel < 0 {
		return 0, 0, false
	}
	endIdx := beginIdx + len(markerBegin) + endRel + len(markerEnd)
	return beginIdx, endIdx, true
}

func hasManagedBlock(content string) bool {
	_, _, ok := findMarkerSpan(strings.ReplaceAll(content, "\r\n", "\n"))
	return ok
}

func isEffectivelyEmptyHook(content string) bool {
	for _, ln := range strings.Split(content, "\n") {
		tr := strings.TrimSpace(ln)
		if tr == "" || tr == "#!/bin/sh" || tr == "#!/usr/bin/env sh" {
			continue
		}
		return false
	}
	return true
}
