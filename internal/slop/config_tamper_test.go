package slop

import (
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

func TestScanConfigTamperAndMultilineSwallow(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "tsconfig.json", Line: 4, Text: `    "strict": false,`},
		{Path: "tsconfig.build.json", Line: 5, Text: `    // "strict": false,`}, // comment ignored
		{Path: "tsconfig.json", Line: 6, Text: `    "strictNullChecks": true,`},
		{Path: "tsconfig.json", Line: 7, Text: `    "noImplicitAny": true // previously "strict": false`}, // trailing comment ignored
		{Path: "tsconfig.json", Line: 8, Text: `    /* sneaky */ "strict": false,`},
		{Path: "package.json", Line: 8, Text: `    "test": "echo skipping tests",`},
		{Path: "package.json", Line: 9, Text: `    "lint": "eslint src/ || true",`},
		{Path: "package.json", Line: 10, Text: `    "build": "tsc -p tsconfig.json",`},
		{Path: ".eslintrc.json", Line: 3, Text: `    "@typescript-eslint/no-explicit-any": "off",`},
		{Path: "biome.json", Line: 4, Text: `    "enabled": false,`},
		{Path: "pyproject.toml", Line: 12, Text: `ignore = ["ALL"]`},
		{Path: "mypy.ini", Line: 3, Text: `ignore_errors = True`},
		{Path: "Cargo.toml", Line: 15, Text: `unsafe_code = "allow"`},
		// Valid suppression
		{Path: "tsconfig.legacy.json", Line: 3, Text: `    "strict": false // slophound-ignore: SLOP-CONFIG-WEAKEN incremental migration`},
		// Multi-line empty catch with blank & comment lines inside
		{Path: "src/app.ts", Line: 20, Text: `  } catch (err) {`},
		{Path: "src/app.ts", Line: 21, Text: `    // TODO: ignore transient error`},
		{Path: "src/app.ts", Line: 22, Text: `  }`},
		// Block-comment empty catch caught
		{Path: "src/app.ts", Line: 24, Text: `  } catch (err) {`},
		{Path: "src/app.ts", Line: 25, Text: `    /* intentionally ignored */`},
		{Path: "src/app.ts", Line: 26, Text: `  }`},
		// Multi-line empty except with comment line
		{Path: "src/worker.py", Line: 10, Text: `except ValueError:`},
		{Path: "src/worker.py", Line: 11, Text: `    # silence error`},
		{Path: "src/worker.py", Line: 12, Text: `    pass`},
		// Non-empty multi-line catch (even after block comment) passes
		{Path: "src/app.ts", Line: 30, Text: `  } catch (err) {`},
		{Path: "src/app.ts", Line: 31, Text: `    /* note */ logError(err);`},
		{Path: "src/app.ts", Line: 32, Text: `  }`},
	}

	findings := ScanWithOptions(&gitdiff.DiffResult{AddedLines: lines}, Options{})
	want := []struct {
		rule string
		path string
		line int
	}{
		{"SLOP-SWALLOW", "src/app.ts", 20},
		{"SLOP-SWALLOW", "src/app.ts", 24},
		{"SLOP-SWALLOW", "src/worker.py", 10},
		{"SLOP-CONFIG-WEAKEN", "tsconfig.json", 4},
		{"SLOP-CONFIG-WEAKEN", "tsconfig.json", 8},
		{"SLOP-CONFIG-WEAKEN", "package.json", 8},
		{"SLOP-CONFIG-WEAKEN", "package.json", 9},
		{"SLOP-CONFIG-WEAKEN", ".eslintrc.json", 3},
		{"SLOP-CONFIG-WEAKEN", "biome.json", 4},
		{"SLOP-CONFIG-WEAKEN", "pyproject.toml", 12},
		{"SLOP-CONFIG-WEAKEN", "mypy.ini", 3},
		{"SLOP-CONFIG-WEAKEN", "Cargo.toml", 15},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Path != w.path || findings[i].Line != w.line {
			t.Fatalf("finding[%d] = %+v, want %+v", i, findings[i], w)
		}
	}
}

func TestScanCustomRules(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "src/service.go", Line: 10, Text: `exec.Command("sh", "-c", userCmd)`},
		{Path: "docs/notes.go", Line: 10, Text: `exec.Command("sh", "-c", userCmd)`},
	}
	findings := ScanWithOptions(&gitdiff.DiffResult{AddedLines: lines}, Options{
		GlobMatcher: gitdiff.MatchGlob,
		CustomRules: []CustomRuleSpec{
			{
				ID:       "CUSTOM-SHELL-C",
				Message:  "avoid raw sh -c wrapper",
				Glob:     "src/**/*.go",
				Pattern:  `exec\.Command\(\s*"sh"`,
				Severity: "warning",
			},
		},
	})
	if len(findings) != 1 || findings[0].RuleID != "CUSTOM-SHELL-C" || findings[0].Severity != "warning" || findings[0].Path != "src/service.go" {
		t.Fatalf("unexpected custom rule findings: %+v", findings)
	}
}
