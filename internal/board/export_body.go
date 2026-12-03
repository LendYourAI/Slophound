package board

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var exportDepTokenRe = regexp.MustCompile(`#([1-9][0-9]*)\b`)

func topoSortLocalItems(items []LocalBoardItem) []int {
	if len(items) == 0 {
		return nil
	}
	idxByNum := make(map[int]int, len(items))
	for i, it := range items {
		idxByNum[it.Number] = i
	}

	inDegree := make([]int, len(items))
	dependents := make(map[int][]int, len(items))
	for i, it := range items {
		deps, _ := ItemDeps(it)
		for _, depNum := range deps {
			if depIdx, ok := idxByNum[depNum]; ok && depIdx != i {
				inDegree[i]++
				dependents[depIdx] = append(dependents[depIdx], i)
			}
		}
	}

	ready := make([]int, 0)
	for i := range items {
		if inDegree[i] == 0 {
			ready = append(ready, i)
		}
	}
	sortItemIndices := func(idxs []int) {
		sort.Slice(idxs, func(a, b int) bool {
			ia, ib := items[idxs[a]], items[idxs[b]]
			if ia.Wave != ib.Wave {
				return ia.Wave < ib.Wave
			}
			return ia.Number < ib.Number
		})
	}
	sortItemIndices(ready)

	order := make([]int, 0, len(items))
	visited := make([]bool, len(items))
	for len(ready) > 0 {
		cur := ready[0]
		ready = ready[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		order = append(order, cur)
		for _, nextIdx := range dependents[cur] {
			inDegree[nextIdx]--
			if inDegree[nextIdx] == 0 {
				ready = append(ready, nextIdx)
			}
		}
		sortItemIndices(ready)
	}

	if len(order) < len(items) {
		var rem []int
		for i := range items {
			if !visited[i] {
				rem = append(rem, i)
			}
		}
		sortItemIndices(rem)
		order = append(order, rem...)
	}
	return order
}

func buildExportBody(it LocalBoardItem, localToGH map[int]int) string {
	if strings.TrimSpace(it.Body) != "" {
		return remapDepsInMarkdown(it.Body, localToGH)
	}

	var b strings.Builder
	wc := "general"
	if it.Contract != nil && strings.TrimSpace(it.Contract.WorkCategory) != "" {
		wc = strings.TrimSpace(it.Contract.WorkCategory)
	}
	b.WriteString("### Work Category\n\n" + wc + "\n\n")

	if it.Contract != nil {
		if obj := strings.TrimSpace(it.Contract.Objective); obj != "" {
			b.WriteString("### Objective\n\n" + obj + "\n\n")
		}
		if exp := strings.TrimSpace(it.Contract.ExpectedOutcome); exp != "" {
			b.WriteString("### Expected Outcome\n\n" + exp + "\n\n")
		}
		if len(it.Contract.AcceptanceCriteria) > 0 {
			b.WriteString("### Acceptance Criteria\n\n")
			for _, ac := range it.Contract.AcceptanceCriteria {
				b.WriteString("- [ ] " + strings.TrimSpace(ac) + "\n")
			}
			b.WriteByte('\n')
		}
		if len(it.Contract.Invariants) > 0 {
			b.WriteString("### Invariants\n\n")
			for _, inv := range it.Contract.Invariants {
				b.WriteString("- " + strings.TrimSpace(inv) + "\n")
			}
			b.WriteByte('\n')
		}
		if len(it.Contract.AllowedPaths) > 0 {
			b.WriteString("### Allowed Paths\n\n")
			for _, ap := range it.Contract.AllowedPaths {
				b.WriteString("- `" + strings.TrimSpace(ap) + "`\n")
			}
			b.WriteByte('\n')
		}
		if len(it.Contract.ProtectedPaths) > 0 {
			b.WriteString("### Protected Paths\n\n")
			for _, pp := range it.Contract.ProtectedPaths {
				b.WriteString("- `" + strings.TrimSpace(pp) + "`\n")
			}
			b.WriteByte('\n')
		}
		if len(it.Contract.RequiredChecks) > 0 {
			b.WriteString("### Required Checks\n\n")
			for _, rc := range it.Contract.RequiredChecks {
				b.WriteString("- " + strings.TrimSpace(rc) + "\n")
			}
			b.WriteByte('\n')
		}
	}

	b.WriteString("### Task Dependencies\n\n")
	if len(it.DependsOn) == 0 {
		b.WriteString("None\n")
	} else {
		for _, depNum := range it.DependsOn {
			target := depNum
			if mapped, ok := localToGH[depNum]; ok && mapped > 0 {
				target = mapped
			}
			b.WriteString(fmt.Sprintf("- #%d\n", target))
		}
	}
	return b.String()
}

func remapDepsInMarkdown(body string, localToGH map[int]int) string {
	if len(localToGH) == 0 {
		return body
	}
	norm := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	inDeps := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			heading := strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
			inDeps = heading == "task dependencies" || heading == "dependencies"
			continue
		}
		if !inDeps {
			continue
		}
		lines[i] = exportDepTokenRe.ReplaceAllStringFunc(line, func(tok string) string {
			num, err := strconv.Atoi(strings.TrimPrefix(tok, "#"))
			if err != nil {
				return tok
			}
			if mapped, ok := localToGH[num]; ok && mapped > 0 {
				return fmt.Sprintf("#%d", mapped)
			}
			return tok
		})
	}
	return strings.Join(lines, "\n")
}
