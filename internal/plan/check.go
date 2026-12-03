package plan

import (
	"fmt"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
)

// Check validates a Manifest against contract rules, DAG acyclicity, Goldilocks bounds,
// and transitive parallel allowed_paths collisions.
func Check(m Manifest, cfg config.Config, allowCollisions bool) CheckReport {
	rep := CheckReport{
		PlanTitle:        strings.TrimSpace(m.PlanTitle),
		SourcePlan:       strings.TrimSpace(m.SourcePlan),
		TotalSlices:      len(m.Slices),
		Waves:            []WaveInfo{},
		TopologicalOrder: []string{},
		WaveBySlice:      make(map[string]int),
		Errors:           []Finding{},
		Warnings:         []Finding{},
	}

	if m.PlanVersion != 1 {
		rep.Errors = append(rep.Errors, Finding{
			Severity: "error",
			Code:     "PLAN-VERSION",
			Message:  fmt.Sprintf("unsupported plan_version %d (expected 1)", m.PlanVersion),
		})
	}
	if rep.PlanTitle == "" {
		rep.Errors = append(rep.Errors, Finding{
			Severity: "error",
			Code:     "PLAN-TITLE",
			Message:  "plan_title is required",
		})
	}
	if len(m.Slices) == 0 {
		rep.Errors = append(rep.Errors, Finding{
			Severity: "error",
			Code:     "PLAN-EMPTY",
			Message:  "slices must contain at least one task slice",
		})
		return rep
	}

	hasGraphErr := false
	byID := make(map[string]Slice, len(m.Slices))
	for i, s := range m.Slices {
		if !sliceIDRe.MatchString(s.ID) {
			hasGraphErr = true
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-SLICE-ID",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("slices[%d].id %q is invalid (expected symbolic token like S1)", i, s.ID),
			})
		} else if _, dup := byID[s.ID]; dup {
			hasGraphErr = true
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-DUPLICATE-ID",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("duplicate slice id %q", s.ID),
			})
		} else {
			byID[s.ID] = s
		}

		if !allowedTypes[s.Type] {
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-SLICE-TYPE",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("slice %s has invalid type %q (expected feat|fix|refactor|docs|test)", s.ID, s.Type),
			})
		}

		for _, msg := range contract.ValidateContract(SliceContractMap(s), cfg.ProtectedPaths) {
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-CONTRACT-INVALID",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("slice %s: %s", s.ID, msg),
			})
		}
		if len(s.Invariants) == 0 {
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-CONTRACT-INVALID",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("slice %s: invariants must contain at least 1 invariant", s.ID),
			})
		}
		if s.EstimatedFiles < 0 || s.EstimatedLOC < 0 {
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-ESTIMATE-NEGATIVE",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("slice %s: estimated_files (%d) and estimated_loc (%d) must be >= 0", s.ID, s.EstimatedFiles, s.EstimatedLOC),
			})
		}
		if s.Wave != nil && *s.Wave < 0 {
			rep.Errors = append(rep.Errors, Finding{
				Severity: "error",
				Code:     "PLAN-WAVE-NEGATIVE",
				SliceID:  s.ID,
				Message:  fmt.Sprintf("slice %s: wave (%d) must be >= 0", s.ID, *s.Wave),
			})
		}

		appendGoldilocksFindings(&rep, s, cfg)
	}

	// Build DAG adjacency lists over in-manifest dependencies.
	inDeg := make(map[string]int, len(m.Slices))
	dependents := make(map[string][]string, len(m.Slices))
	manifestDeps := make(map[string][]string, len(m.Slices))
	for _, s := range m.Slices {
		inDeg[s.ID] = 0
	}

	for _, s := range m.Slices {
		seenDep := make(map[string]bool)
		for _, dep := range s.Dependencies {
			dep = strings.TrimSpace(dep)
			if extIssueRe.MatchString(dep) {
				continue
			}
			if dep == s.ID {
				hasGraphErr = true
				rep.Errors = append(rep.Errors, Finding{
					Severity: "error",
					Code:     "PLAN-CYCLE",
					SliceID:  s.ID,
					Message:  fmt.Sprintf("slice %s cannot depend on itself", s.ID),
				})
				continue
			}
			if _, ok := byID[dep]; !ok {
				hasGraphErr = true
				rep.Errors = append(rep.Errors, Finding{
					Severity: "error",
					Code:     "PLAN-UNKNOWN-DEP",
					SliceID:  s.ID,
					Message:  fmt.Sprintf("slice %s references unknown dependency %q", s.ID, dep),
				})
				continue
			}
			if !seenDep[dep] {
				seenDep[dep] = true
				inDeg[s.ID]++
				dependents[dep] = append(dependents[dep], s.ID)
				manifestDeps[s.ID] = append(manifestDeps[s.ID], dep)
			}
		}
	}

	if hasGraphErr {
		rep.OK = len(rep.Errors) == 0
		return rep
	}

	// Kahn's topological sort + wave computation.
	queue := make([]string, 0, len(m.Slices))
	for _, s := range m.Slices {
		if inDeg[s.ID] == 0 {
			queue = append(queue, s.ID)
			rep.WaveBySlice[s.ID] = 0
		}
	}

	order := make([]string, 0, len(m.Slices))
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		for _, nextID := range dependents[cur] {
			if rep.WaveBySlice[nextID] < rep.WaveBySlice[cur]+1 {
				rep.WaveBySlice[nextID] = rep.WaveBySlice[cur] + 1
			}
			inDeg[nextID]--
			if inDeg[nextID] == 0 {
				queue = append(queue, nextID)
			}
		}
	}

	if len(order) != len(m.Slices) {
		var stuck []string
		for _, s := range m.Slices {
			if inDeg[s.ID] > 0 {
				stuck = append(stuck, s.ID)
			}
		}
		sort.Strings(stuck)
		rep.Errors = append(rep.Errors, Finding{
			Severity: "error",
			Code:     "PLAN-CYCLE",
			Message:  fmt.Sprintf("dependency cycle detected involving slice(s): %s", strings.Join(stuck, ", ")),
		})
	} else {
		rep.TopologicalOrder = order
		wavesMap := make(map[int][]string)
		maxWave := 0
		for _, id := range order {
			w := rep.WaveBySlice[id]
			if w > maxWave {
				maxWave = w
			}
			wavesMap[w] = append(wavesMap[w], id)
		}
		for w := 0; w <= maxWave; w++ {
			ids := wavesMap[w]
			if len(ids) > rep.MaxWidth {
				rep.MaxWidth = len(ids)
			}
			rep.Waves = append(rep.Waves, WaveInfo{Wave: w, SliceIDs: ids})
		}
		rep.WaveCount = len(rep.Waves)
	}

	if !hasGraphErr && len(order) == len(m.Slices) {
		for _, s := range m.Slices {
			if s.Wave != nil && *s.Wave >= 0 {
				computed := rep.WaveBySlice[s.ID]
				if *s.Wave != computed {
					rep.Warnings = append(rep.Warnings, Finding{
						Severity: "warning",
						Code:     "PLAN-WAVE-MISMATCH",
						SliceID:  s.ID,
						Message:  fmt.Sprintf("slice %s declares wave %d, but topological dependencies place it in wave %d", s.ID, *s.Wave, computed),
						Hint:     fmt.Sprintf("Update wave to %d or adjust slice dependencies.", computed),
					})
				}
			}
		}
		checkParallelCollisions(&rep, m.Slices, dependents, allowCollisions)
	}

	rep.OK = len(rep.Errors) == 0
	return rep
}

func appendGoldilocksFindings(rep *CheckReport, s Slice, cfg config.Config) {
	if (cfg.MaxFiles > 0 && s.EstimatedFiles > cfg.MaxFiles) || (cfg.MaxChangedLines > 0 && s.EstimatedLOC > cfg.MaxChangedLines) {
		rep.Errors = append(rep.Errors, Finding{
			Severity: "error",
			Code:     "PLAN-TOO-LARGE",
			SliceID:  s.ID,
			Message: fmt.Sprintf(
				"slice %s exceeds guardrail cap (%d files / %d LOC vs max %d files / %d LOC)",
				s.ID, s.EstimatedFiles, s.EstimatedLOC, cfg.MaxFiles, cfg.MaxChangedLines,
			),
			Hint: "Split into two vertical slices or extract shared setup into Wave 0.",
		})
	} else if s.EstimatedFiles > 15 || s.EstimatedLOC > 800 {
		rep.Warnings = append(rep.Warnings, Finding{
			Severity: "warning",
			Code:     "PLAN-TOO-COARSE",
			SliceID:  s.ID,
			Message:  fmt.Sprintf("slice %s is coarse (%d files / %d LOC; target 3-12 files / 150-600 LOC)", s.ID, s.EstimatedFiles, s.EstimatedLOC),
			Hint:     "Consider splitting by feature sub-flow so one session completes it cleanly.",
		})
	}

	if s.EstimatedFiles > 0 && s.EstimatedFiles <= 1 && s.EstimatedLOC > 0 && s.EstimatedLOC < 30 {
		rep.Warnings = append(rep.Warnings, Finding{
			Severity: "warning",
			Code:     "PLAN-MICRO-SLICE",
			SliceID:  s.ID,
			Message:  fmt.Sprintf("slice %s is a micro-slice (%d file, %d LOC)", s.ID, s.EstimatedFiles, s.EstimatedLOC),
			Hint:     "Combine micro-chores with their caller or vertical slice unless strict serialization is required.",
		})
	}

	if (s.Type == "feat" || s.Type == "fix" || s.Type == "refactor") && !hasTestAllowedPath(s.AllowedPaths) {
		rep.Warnings = append(rep.Warnings, Finding{
			Severity: "warning",
			Code:     "PLAN-MISSING-TESTS",
			SliceID:  s.ID,
			Message:  fmt.Sprintf("slice %s (%s) includes no test path in allowed_paths", s.ID, s.Type),
			Hint:     "Include the vertical slice's own unit/integration test glob in allowed_paths.",
		})
	}
}

func hasTestAllowedPath(paths []string) bool {
	for _, p := range paths {
		low := strings.ToLower(p)
		if strings.Contains(low, "_test.") ||
			strings.Contains(low, ".test.") ||
			strings.Contains(low, ".spec.") ||
			strings.Contains(low, "tests/") ||
			strings.Contains(low, "test/") ||
			strings.Contains(low, "test_") ||
			strings.Contains(low, "__tests__/") ||
			strings.Contains(low, "test.php") {
			return true
		}
	}
	return false
}

func checkParallelCollisions(rep *CheckReport, slices []Slice, dependents map[string][]string, allowCollisions bool) {
	// Compute full transitive closure: reaches[a][b] == true iff b depends transitively on a.
	reaches := make(map[string]map[string]bool, len(slices))
	for _, s := range slices {
		visited := make(map[string]bool)
		queue := append([]string(nil), dependents[s.ID]...)
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if visited[cur] {
				continue
			}
			visited[cur] = true
			queue = append(queue, dependents[cur]...)
		}
		reaches[s.ID] = visited
	}

	for i := 0; i < len(slices); i++ {
		for j := i + 1; j < len(slices); j++ {
			a, b := slices[i], slices[j]
			if reaches[a.ID][b.ID] || reaches[b.ID][a.ID] {
				continue
			}
			if patA, patB, ok := findOverlappingAllowedPaths(a.AllowedPaths, b.AllowedPaths); ok {
				f := Finding{
					Severity: "error",
					Code:     "PLAN-WAVE-COLLISION",
					SliceID:  a.ID,
					OtherID:  b.ID,
					Message:  fmt.Sprintf("[PLAN-WAVE-COLLISION] parallel slices %s and %s have overlapping allowed_paths (%q overlaps %q)", a.ID, b.ID, patA, patB),
					Hint:     "Extract shared file to a Wave 0 spine slice or add a dependency edge.",
				}
				if allowCollisions {
					f.Severity = "warning"
					rep.Warnings = append(rep.Warnings, f)
				} else {
					rep.Errors = append(rep.Errors, f)
				}
			}
		}
	}
}

func findOverlappingAllowedPaths(pathsA, pathsB []string) (string, string, bool) {
	for _, pa := range pathsA {
		for _, pb := range pathsB {
			if contract.GlobsOverlap(pa, pb) {
				return pa, pb, true
			}
		}
	}
	return "", "", false
}
