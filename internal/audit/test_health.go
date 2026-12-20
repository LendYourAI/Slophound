package audit

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
)

// TestHealth captures non-blocking test-suite growth and hygiene metrics for `slophound audit`.
type TestHealth struct {
	TestFiles           int      `json:"test_files"`
	SourceFiles         int      `json:"source_files"`
	TestLines           int      `json:"test_lines"`
	SourceLines         int      `json:"source_lines"`
	TestToSourceRatio   float64  `json:"test_to_source_ratio"`
	RegressionTestFiles []string `json:"regression_test_files,omitempty"`
	Advisories          []string `json:"advisories,omitempty"`
}

type auditedFileStat struct {
	path  string
	lines int
}

var codeFileExts = map[string]bool{
	".go":     true,
	".ts":     true,
	".tsx":    true,
	".js":     true,
	".jsx":    true,
	".mjs":    true,
	".cjs":    true,
	".mts":    true,
	".cts":    true,
	".svelte": true,
	".vue":    true,
	".rs":     true,
	".py":     true,
	".php":    true,
	".rb":     true,
	".java":   true,
	".kt":     true,
	".cs":     true,
	".c":      true,
	".cc":     true,
	".cpp":    true,
	".h":      true,
	".hpp":    true,
	".swift":  true,
	".ex":     true,
	".exs":    true,
}

func computeTestHealth(files []auditedFileStat, cfg config.Config) *TestHealth {
	th := &TestHealth{}
	for _, f := range files {
		norm := NormalizePath(f.path)
		if !isCountableCodePath(norm) {
			continue
		}
		if isTestCodePath(norm) {
			th.TestFiles++
			th.TestLines += f.lines
			if isStandaloneRegressionTestPath(norm) {
				th.RegressionTestFiles = append(th.RegressionTestFiles, norm)
			}
		} else {
			th.SourceFiles++
			th.SourceLines += f.lines
		}
	}

	if th.TestFiles == 0 && th.SourceFiles == 0 {
		return nil
	}

	sort.Strings(th.RegressionTestFiles)
	if th.SourceLines > 0 {
		th.TestToSourceRatio = math.Round((float64(th.TestLines)/float64(th.SourceLines))*100) / 100
	}

	if maxFiles := cfg.TestHygieneWarnTestFiles(); maxFiles > 0 && th.TestFiles >= maxFiles {
		th.Advisories = append(th.Advisories, fmt.Sprintf(
			"test suite has %d test files (advisory threshold %d); consider a test-audit pass to consolidate redundant suites",
			th.TestFiles, maxFiles,
		))
	}
	if maxRatio := cfg.TestHygieneWarnRatio(); maxRatio > 0 && th.TestFiles >= 10 && th.SourceLines >= 500 && th.TestToSourceRatio >= maxRatio {
		th.Advisories = append(th.Advisories, fmt.Sprintf(
			"test-to-source line ratio is %.2fx across %d test files (advisory threshold %.2fx); consider pruning brittle or redundant tests",
			th.TestToSourceRatio, th.TestFiles, maxRatio,
		))
	}
	if maxReg := cfg.TestHygieneWarnRegressionFiles(); maxReg > 0 && len(th.RegressionTestFiles) >= maxReg {
		th.Advisories = append(th.Advisories, fmt.Sprintf(
			"found %d standalone *-regression* test files (advisory threshold %d); prefer extending owning module suites",
			len(th.RegressionTestFiles), maxReg,
		))
	}

	return th
}

func isCountableCodePath(norm string) bool {
	if norm == "" {
		return false
	}
	low := strings.ToLower(norm)
	for _, seg := range strings.Split(low, "/") {
		switch seg {
		case "testdata", "fixtures", "fixture", "vendor", "node_modules", "dist", "build", ".git":
			return false
		}
	}
	base := path.Base(low)
	if strings.HasSuffix(base, ".d.ts") || strings.Contains(base, ".min.") {
		return false
	}
	return codeFileExts[strings.ToLower(path.Ext(base))]
}

func isTestCodePath(norm string) bool {
	low := strings.ToLower(norm)
	for _, seg := range strings.Split(low, "/") {
		switch seg {
		case "test", "tests", "__tests__", "spec", "specs":
			return true
		}
	}
	base := path.Base(norm)
	lowBase := strings.ToLower(base)
	return strings.HasSuffix(lowBase, "_test.go") ||
		strings.HasSuffix(lowBase, "_test.rs") ||
		strings.HasSuffix(lowBase, "_test.py") ||
		(strings.HasPrefix(lowBase, "test_") && strings.HasSuffix(lowBase, ".py")) ||
		strings.Contains(lowBase, ".test.") ||
		strings.Contains(lowBase, ".spec.") ||
		strings.HasSuffix(base, "Test.php") ||
		strings.HasSuffix(lowBase, "_test.php") ||
		strings.HasSuffix(lowBase, "_spec.rb") ||
		strings.HasSuffix(lowBase, "_test.rb") ||
		strings.HasSuffix(base, "Test.java") ||
		strings.HasSuffix(base, "Tests.cs") ||
		strings.HasSuffix(base, "Test.kt")
}

func isStandaloneRegressionTestPath(norm string) bool {
	lowBase := strings.ToLower(path.Base(norm))
	return strings.Contains(lowBase, "regression")
}
