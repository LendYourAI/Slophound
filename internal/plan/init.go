package plan

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/contract"
)

// StarterManifest returns a valid starter Manifest conforming to schema/plan-manifest.v1.json.
func StarterManifest() Manifest {
	w0 := 0
	w1 := 1
	return Manifest{
		PlanVersion: 1,
		PlanTitle:   "Feature Plan",
		SourcePlan:  "PLAN.md",
		Slices: []Slice{
			{
				ID:                 "S1",
				Title:              "feat: define shared types and contracts",
				Type:               "feat",
				WorkCategory:       "backend",
				Wave:               &w0,
				Objective:          "Define core types, schema, and interfaces shared by downstream slices.",
				ExpectedOutcome:    "Shared contracts compile and pass unit tests without regressions.",
				AcceptanceCriteria: []string{"Core types and validation rules are implemented", "Unit tests cover valid and invalid inputs"},
				Invariants:         []string{"I1: Existing tests remain green and interfaces stay deterministic"},
				AllowedPaths:       []string{"src/core/**", "src/core/*_test.go"},
				RequiredChecks:     []string{"slophound check"},
				EstimatedFiles:     3,
				EstimatedLOC:       180,
			},
			{
				ID:                 "S2",
				Title:              "feat: implement vertical feature slice",
				Type:               "feat",
				WorkCategory:       "backend",
				Wave:               &w1,
				Objective:          "Build end-to-end feature flow consuming Wave 0 contracts.",
				ExpectedOutcome:    "Feature works end-to-end and passes automated tests.",
				AcceptanceCriteria: []string{"Feature behavior works for happy and edge cases", "Automated tests verify expected outcomes"},
				Invariants:         []string{"I1: Invalid inputs fail cleanly without partial state mutation"},
				AllowedPaths:       []string{"src/feature/**", "src/feature/*_test.go"},
				RequiredChecks:     []string{"slophound check"},
				Dependencies:       []string{"S1"},
				EstimatedFiles:     4,
				EstimatedLOC:       240,
			},
		},
	}
}

func runInit(args []string, deps Deps) int {
	outPath := "slices.json"
	force := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printInitUsage(deps.Stdout)
			return 0
		case arg == "--force":
			force = true
		case arg == "--out":
			if i+1 >= len(args) {
				fmt.Fprintln(deps.Stderr, "slophound plan init: --out requires a value")
				return 2
			}
			outPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "--out="):
			outPath = strings.TrimPrefix(arg, "--out=")
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(deps.Stderr, "slophound plan init: unknown option %s\n", arg)
			return 2
		default:
			fmt.Fprintf(deps.Stderr, "slophound plan init: unexpected argument %s\n", arg)
			return 2
		}
	}

	outPath = strings.TrimSpace(outPath)
	if outPath == "" {
		fmt.Fprintln(deps.Stderr, "slophound plan init: --out path must not be empty")
		return 2
	}
	target := outPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(deps.WorkDir, target)
	}

	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			fmt.Fprintf(deps.Stderr, "slophound plan init: refusing to overwrite symlink %s\n", target)
			return 2
		}
		if info.IsDir() {
			fmt.Fprintf(deps.Stderr, "slophound plan init: target path %s is a directory\n", target)
			return 2
		}
		if !force {
			fmt.Fprintf(deps.Stderr, "slophound plan init: %s already exists (pass --force to overwrite)\n", outPath)
			return 1
		}
	} else if !os.IsNotExist(err) {
		fmt.Fprintf(deps.Stderr, "slophound plan init: inspect %s: %v\n", target, err)
		return 2
	}

	payload, err := marshalPrettyJSON(StarterManifest())
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan init: %v\n", err)
		return 2
	}
	if err := contract.WriteFileAtomic(target, payload, 0o644); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan init: write %s: %v\n", target, err)
		return 2
	}

	fmt.Fprintf(deps.Stdout, "slophound plan init: wrote starter manifest to %s (run 'slophound plan check %s')\n", outPath, outPath)
	return 0
}

func printInitUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound plan init [--out slices.json] [--force]\n")
}
