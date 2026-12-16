package ctxcompile

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/fspath"
	"github.com/LendYourAI/slophound/internal/gitdiff"
)

const (
	maxRepoMapTargetFiles = 24
	maxRepoMapHopFiles    = 16
	maxSourceFileBytes    = 256 * 1024
)

var skipWalkDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"target":       true,
	"dist":         true,
	"build":        true,
	"vendor":       true,
	"__pycache__":  true,
	".venv":        true,
}

func collectRepoFiles(repoDir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(repoDir, func(full string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if full != repoDir && skipWalkDirs[name] {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(repoDir, full)
			slash := filepath.ToSlash(rel)
			if slash == ".slophound/worktrees" || slash == ".slophound/logs" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(repoDir, full)
		if err != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func resolveTargetFiles(allFiles []string, targetGlobs []string) []string {
	if len(targetGlobs) == 0 {
		var code []string
		for _, f := range allFiles {
			if isCodeFile(f) {
				code = append(code, f)
				if len(code) >= maxRepoMapTargetFiles {
					break
				}
			}
		}
		return code
	}

	var matched []string
	seen := make(map[string]bool)
	for _, f := range allFiles {
		for _, g := range targetGlobs {
			ng := strings.TrimPrefix(strings.TrimSpace(g), "./")
			if ng == "" {
				continue
			}
			if gitdiff.MatchGlob(ng, f) || f == ng || strings.HasPrefix(f, strings.TrimSuffix(ng, "/")+"/") {
				if !seen[f] {
					seen[f] = true
					matched = append(matched, f)
				}
				break
			}
		}
	}
	sort.Strings(matched)
	if len(matched) > maxRepoMapTargetFiles {
		matched = matched[:maxRepoMapTargetFiles]
	}
	return matched
}

func readGoModulePath(repoDir string) string {
	modFile, err := fspath.ConfineExistingFile(repoDir, "go.mod")
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(modFile)
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		tr := strings.TrimSpace(ln)
		if strings.HasPrefix(tr, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(tr, "module "))
		}
	}
	return ""
}

func buildRepoMap(repoDir string, allFiles []string, targetGlobs []string) ([]FileSummary, []string) {
	modPath := readGoModulePath(repoDir)
	targets := resolveTargetFiles(allFiles, targetGlobs)
	if len(targets) == 0 {
		return nil, nil
	}

	allFileSet := make(map[string]bool, len(allFiles))
	for _, f := range allFiles {
		allFileSet[f] = true
	}

	summaries := make([]FileSummary, 0, len(targets))
	seenFiles := make(map[string]bool, len(targets))
	hopCandidates := make([]string, 0)

	for _, rel := range targets {
		seenFiles[rel] = true
		sum, ok := extractRepoFile(repoDir, rel, modPath)
		if !ok {
			continue
		}
		summaries = append(summaries, sum)
		for _, imp := range resolveLocalImportFiles(rel, sum.LocalImports, allFiles, allFileSet) {
			if !seenFiles[imp] {
				hopCandidates = append(hopCandidates, imp)
			}
		}
	}

	sort.Strings(hopCandidates)
	hopAdded := 0
	for _, imp := range hopCandidates {
		if seenFiles[imp] || hopAdded >= maxRepoMapHopFiles {
			continue
		}
		seenFiles[imp] = true
		if sum, ok := extractRepoFile(repoDir, imp, modPath); ok {
			summaries = append(summaries, sum)
			hopAdded++
		}
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].Path < summaries[j].Path
	})
	included := make([]string, 0, len(summaries))
	for _, s := range summaries {
		included = append(included, s.Path)
	}
	return summaries, included
}

func extractRepoFile(repoDir, relPath, modPath string) (FileSummary, bool) {
	full, err := fspath.ConfineExistingFile(repoDir, relPath)
	if err != nil {
		return FileSummary{}, false
	}
	info, err := os.Lstat(full)
	if err != nil || info.Size() > maxSourceFileBytes {
		return FileSummary{}, false
	}
	raw, err := os.ReadFile(full)
	if err != nil || isBinaryBytes(raw) {
		return FileSummary{}, false
	}
	return ExtractFile(relPath, raw, modPath), true
}

func resolveLocalImportFiles(sourceRel string, localImps, allFiles []string, allSet map[string]bool) []string {
	dir := path.Dir(sourceRel)
	ext := strings.ToLower(path.Ext(sourceRel))
	var out []string

	for _, imp := range localImps {
		switch ext {
		case ".go":
			prefix := imp
			if prefix == "." {
				prefix = ""
			}
			for _, f := range allFiles {
				if strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") {
					if (prefix == "" && !strings.Contains(f, "/")) || (prefix != "" && path.Dir(f) == prefix) {
						out = append(out, f)
					}
				}
			}
		case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".svelte":
			base := normalizeSlashClean(path.Join(dir, imp))
			for _, candExt := range []string{"", ".ts", ".tsx", ".js", ".jsx", ".svelte", "/index.ts", "/index.js"} {
				cand := base + candExt
				if allSet[cand] {
					out = append(out, cand)
					break
				}
			}
		case ".rs":
			if strings.HasPrefix(imp, "mod:") {
				modName := strings.TrimPrefix(imp, "mod:")
				for _, cand := range []string{
					normalizeSlashClean(path.Join(dir, modName+".rs")),
					normalizeSlashClean(path.Join(dir, modName, "mod.rs")),
				} {
					if allSet[cand] {
						out = append(out, cand)
						break
					}
				}
			} else if strings.HasPrefix(imp, "crate::") {
				parts := strings.Split(strings.TrimPrefix(imp, "crate::"), "::")
				if len(parts) > 0 {
					cand := "src/" + parts[0] + ".rs"
					if allSet[cand] {
						out = append(out, cand)
					}
					modCand := "src/" + parts[0] + "/mod.rs"
					if allSet[modCand] {
						out = append(out, modCand)
					}
				}
			}
		case ".py", ".pyi":
			trimmed := strings.TrimLeft(imp, ".")
			if trimmed != "" {
				cand := normalizeSlashClean(path.Join(dir, strings.ReplaceAll(trimmed, ".", "/")+".py"))
				if allSet[cand] {
					out = append(out, cand)
				}
			}
		}
	}
	return out
}

func isCodeFile(rel string) bool {
	if strings.HasSuffix(rel, "_test.go") {
		return false
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".go", ".rs", ".ts", ".tsx", ".js", ".jsx", ".svelte", ".py", ".sql":
		return true
	default:
		return false
	}
}

func isBinaryBytes(data []byte) bool {
	limit := len(data)
	if limit > 8000 {
		limit = 8000
	}
	return bytes.IndexByte(data[:limit], 0) >= 0
}
