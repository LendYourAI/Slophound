package config

import (
	"os"
	"path/filepath"
	"strings"
)

var codeRootCandidates = []string{
	"src",
	"app",
	"cmd",
	"internal",
	"lib",
	"pkg",
	"packages",
	"apps",
	"services",
	"crates",
	"ui",
	"public",
	"migrations",
	"tests",
	"test",
	"__tests__",
}

// DetectCodeRoots scans dir for existing code and test root directories and returns
// "<root>/**" globs, falling back to []string{"**"} when none exist.
func DetectCodeRoots(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	var roots []string
	for _, name := range codeRootCandidates {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			roots = append(roots, name+"/**")
		}
	}
	if len(roots) == 0 {
		return []string{"**"}
	}
	return roots
}

// InitConfigForDir builds an initial Config tailored to dir's detected code roots
// and Node/TypeScript project markers.
func InitConfigForDir(dir string, packs []string) Config {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	cfg := Default()
	if packs == nil {
		cfg.Packs = []string{}
	} else {
		cfg.Packs = append([]string(nil), packs...)
	}
	cfg.AllowedPaths = DetectCodeRoots(dir)
	if hasNodeMarkers(dir) {
		noNode := false
		cfg.NoNode = &noNode
	} else {
		cfg.NoNode = nil
	}
	return cfg
}

func hasNodeMarkers(dir string) bool {
	if hasNodeConfigAt(dir) {
		return true
	}
	for _, single := range []string{"frontend", "backend"} {
		sub := filepath.Join(dir, single)
		if dirExists(sub) && hasNodeConfigAt(sub) {
			return true
		}
	}
	for _, group := range []string{"apps", "packages", "services"} {
		entries, err := os.ReadDir(filepath.Join(dir, group))
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() && hasNodeConfigAt(filepath.Join(dir, group, ent.Name())) {
				return true
			}
		}
	}
	return false
}

func hasNodeConfigAt(dir string) bool {
	return fileExists(filepath.Join(dir, "package.json")) || fileExists(filepath.Join(dir, "tsconfig.json"))
}
