package plan

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/contract"
)

func applyLocal(m Manifest, rep CheckReport, opts ApplyOptions, deps board.Deps) (ApplyResult, error) {
	if deps.Runner == nil {
		deps.Runner = board.ExecRunner{}
	}
	if strings.TrimSpace(deps.WorkDir) == "" {
		deps.WorkDir = opts.RepoDir
	}
	if strings.TrimSpace(deps.WorkDir) == "" {
		deps.WorkDir = "."
	}
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}

	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		if resolved, err := board.ResolveRepo(deps, ""); err == nil {
			repo = resolved
		} else {
			repo = "local"
		}
	}

	lb, found, err := board.LoadLocalBoard(deps.WorkDir)
	if err != nil {
		return ApplyResult{}, err
	}
	if !found {
		lb = board.LocalBoard{
			Version:   board.LocalBoardVersion,
			Repo:      repo,
			PlanTitle: rep.PlanTitle,
			NextID:    1,
			Items:     []board.LocalBoardItem{},
		}
	} else {
		if lb.Repo == "" {
			lb.Repo = repo
		}
		if rep.PlanTitle != "" {
			lb.PlanTitle = rep.PlanTitle
		}
	}

	byID := sliceIndex(m)
	idToIssue := make(map[string]int, len(m.Slices))
	for _, it := range lb.Items {
		if it.SliceID != "" {
			idToIssue[it.SliceID] = it.Number
		}
	}

	ts := deps.Now().UTC().Format(time.RFC3339)
	items := make([]ApplyItem, 0, len(rep.TopologicalOrder))

	for _, id := range rep.TopologicalOrder {
		s := byID[id]
		_, existing := lb.FindItemBySliceID(s.ID)
		var issueNum int
		if existing != nil {
			issueNum = existing.Number
		} else {
			issueNum = lb.NextID
			lb.NextID++
		}
		idToIssue[s.ID] = issueNum

		resolvedDeps := ResolveDependencies(s.Dependencies, idToIssue)
		depNums := resolveLocalDepNumbers(s.Dependencies, idToIssue)
		allDone := areAllLocalDepsDone(lb.Items, depNums)

		targetStatus := board.LocalStatusReady
		if !allDone {
			targetStatus = board.LocalStatusBlocked
		}
		body := FormatIssueBody(s, idToIssue)
		lc := sliceToLocalContract(s)

		if existing != nil {
			if existing.Status == board.LocalStatusReady || existing.Status == board.LocalStatusBlocked {
				existing.Status = targetStatus
			}
			existing.Wave = rep.WaveBySlice[s.ID]
			existing.Title = s.Title
			existing.DependsOn = depNums
			existing.Body = body
			existing.Contract = lc
			existing.Labels = board.SetStatusLabel(existing.Labels, existing.Status)
			existing.UpdatedAt = ts
			targetStatus = existing.Status
		} else {
			newItem := board.LocalBoardItem{
				Number:    issueNum,
				SliceID:   s.ID,
				Wave:      rep.WaveBySlice[s.ID],
				Title:     s.Title,
				Status:    targetStatus,
				Labels:    []string{"status:" + targetStatus},
				DependsOn: depNums,
				Body:      body,
				Contract:  lc,
				UpdatedAt: ts,
			}
			lb.Items = append(lb.Items, newItem)
		}

		items = append(items, ApplyItem{
			SliceID:     s.ID,
			Wave:        rep.WaveBySlice[s.ID],
			IssueNumber: issueNum,
			Title:       s.Title,
			Label:       "status:" + targetStatus,
			Deps:        resolvedDeps,
		})
	}

	res := ApplyResult{
		DryRun:    opts.DryRun,
		Repo:      repo,
		PlanTitle: rep.PlanTitle,
		IDToIssue: idToIssue,
		Items:     items,
	}

	if !opts.DryRun {
		lb.UpdatedAt = ts
		if err := board.SaveLocalBoard(deps.WorkDir, lb); err != nil {
			return ApplyResult{}, err
		}
		if strings.TrimSpace(opts.OutMap) != "" {
			payload, err := marshalPrettyJSON(res)
			if err != nil {
				return ApplyResult{}, err
			}
			if err := contract.WriteFileAtomic(opts.OutMap, payload, 0o644); err != nil {
				return ApplyResult{}, fmt.Errorf("write --out-map %q: %w", opts.OutMap, err)
			}
		}
	}
	return res, nil
}

func resolveLocalDepNumbers(deps []string, idToIssue map[string]int) []int {
	if len(deps) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(deps))
	var out []int
	for _, raw := range deps {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		if num, ok := idToIssue[d]; ok && num > 0 {
			if !seen[num] {
				seen[num] = true
				out = append(out, num)
			}
			continue
		}
		if strings.HasPrefix(d, "#") {
			if n, err := strconv.Atoi(strings.TrimPrefix(d, "#")); err == nil && n > 0 && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Ints(out)
	return out
}

func areAllLocalDepsDone(items []board.LocalBoardItem, depNums []int) bool {
	if len(depNums) == 0 {
		return true
	}
	statusByNum := make(map[int]string, len(items))
	for _, it := range items {
		statusByNum[it.Number] = it.Status
	}
	for _, n := range depNums {
		if statusByNum[n] != board.LocalStatusDone {
			return false
		}
	}
	return true
}

func sliceToLocalContract(s Slice) *board.LocalContract {
	wc := strings.TrimSpace(s.WorkCategory)
	if wc == "" {
		wc = "general"
	}
	return &board.LocalContract{
		WorkCategory:       wc,
		Objective:          strings.TrimSpace(s.Objective),
		ExpectedOutcome:    strings.TrimSpace(s.ExpectedOutcome),
		AcceptanceCriteria: append([]string(nil), s.AcceptanceCriteria...),
		Invariants:         append([]string(nil), s.Invariants...),
		AllowedPaths:       append([]string(nil), s.AllowedPaths...),
		RequiredChecks:     append([]string(nil), s.RequiredChecks...),
	}
}
