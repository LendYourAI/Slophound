package plan

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
)

var createdIssueURLRe = regexp.MustCompile(`/issues/([1-9][0-9]*)\b`)

// FormatIssueBody formats a Slice into Issue Form Markdown that round-trips cleanly
// through `slophound contract parse`, resolving symbolic dependencies via idToIssue.
func FormatIssueBody(s Slice, idToIssue map[string]int) string {
	var b strings.Builder
	wc := strings.TrimSpace(s.WorkCategory)
	if wc == "" {
		wc = "general"
	}

	b.WriteString("### Work Category\n\n")
	b.WriteString(wc + "\n\n")

	b.WriteString("### Objective\n\n")
	b.WriteString(strings.TrimSpace(s.Objective) + "\n\n")

	b.WriteString("### Expected Outcome\n\n")
	b.WriteString(strings.TrimSpace(s.ExpectedOutcome) + "\n\n")

	b.WriteString("### Acceptance Criteria\n\n")
	for _, ac := range s.AcceptanceCriteria {
		b.WriteString("- [ ] " + strings.TrimSpace(ac) + "\n")
	}
	b.WriteByte('\n')

	b.WriteString("### Invariants\n\n")
	for _, inv := range s.Invariants {
		b.WriteString("- " + strings.TrimSpace(inv) + "\n")
	}
	b.WriteByte('\n')

	b.WriteString("### Allowed Paths\n\n")
	for _, ap := range s.AllowedPaths {
		b.WriteString("- `" + strings.TrimSpace(ap) + "`\n")
	}
	b.WriteByte('\n')

	b.WriteString("### Required Checks\n\n")
	if len(s.RequiredChecks) == 0 {
		b.WriteString("None\n\n")
	} else {
		for _, rc := range s.RequiredChecks {
			b.WriteString("- " + strings.TrimSpace(rc) + "\n")
		}
		b.WriteByte('\n')
	}

	b.WriteString("### Task Dependencies\n\n")
	resolved := ResolveDependencies(s.Dependencies, idToIssue)
	if len(resolved) == 0 {
		b.WriteString("None\n")
	} else {
		for _, dep := range resolved {
			b.WriteString("- " + dep + "\n")
		}
	}

	if notes := strings.TrimSpace(s.Notes); notes != "" {
		b.WriteString("\n### Notes\n\n")
		b.WriteString(notes + "\n")
	}
	return b.String()
}

// ResolveDependencies translates manifest symbolic slice IDs into "#<issue>" strings when known.
func ResolveDependencies(deps []string, idToIssue map[string]int) []string {
	if len(deps) == 0 {
		return nil
	}
	out := make([]string, 0, len(deps))
	for _, raw := range deps {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		if num, ok := idToIssue[d]; ok && num > 0 {
			out = append(out, fmt.Sprintf("#%d", num))
			continue
		}
		out = append(out, d)
	}
	return out
}

// Apply creates GitHub issues in topological wave order, assigning status:ready to roots
// and status:blocked to slices with dependencies, rewriting symbolic deps to #<issue>.
func Apply(m Manifest, rep CheckReport, opts ApplyOptions) (ApplyResult, error) {
	if !rep.OK {
		return ApplyResult{}, fmt.Errorf("cannot apply invalid plan (%d check error(s))", len(rep.Errors))
	}
	deps := opts.Deps
	if deps.Runner == nil {
		deps.Runner = board.ExecRunner{}
	}
	if strings.TrimSpace(deps.WorkDir) == "" {
		deps.WorkDir = opts.RepoDir
	}

	cfg, err := config.Load(deps.WorkDir)
	if err != nil {
		return ApplyResult{}, err
	}
	if config.ResolveBoardMode(deps.WorkDir, cfg, opts.Local, func() bool { return board.IsGHOnline(deps) }) == config.BoardModeLocal {
		return applyLocal(m, rep, opts, deps)
	}

	repo := strings.TrimSpace(opts.Repo)
	if !opts.DryRun || repo == "" {
		resolved, err := board.ResolveRepo(deps, repo)
		if err != nil {
			if !opts.DryRun {
				return ApplyResult{}, err
			}
			repo = "(dry-run)"
		} else {
			repo = resolved
		}
	}

	if !opts.DryRun {
		ensureBlockedLabels(deps, repo)
	}

	byID := sliceIndex(m)
	idToIssue := make(map[string]int, len(m.Slices))
	items := make([]ApplyItem, 0, len(rep.TopologicalOrder))

	for idx, id := range rep.TopologicalOrder {
		s := byID[id]
		resolvedDeps := ResolveDependencies(s.Dependencies, idToIssue)
		label := "status:ready"
		if len(resolvedDeps) > 0 {
			label = "status:blocked"
		}
		body := FormatIssueBody(s, idToIssue)

		var issueNum int
		var issueURL string
		if opts.DryRun {
			issueNum = 1001 + idx
		} else {
			out, errOut, err := deps.Runner.Run(
				deps.WorkDir,
				[]byte(body),
				"gh", "issue", "create",
				"--repo", repo,
				"--title", s.Title,
				"--label", label,
				"--body-file", "-",
			)
			if err != nil {
				return ApplyResult{}, fmt.Errorf("create issue for slice %s: %v (%s)", s.ID, err, strings.TrimSpace(string(errOut)))
			}
			issueURL = strings.TrimSpace(string(out))
			issueNum = parseCreatedIssueNumber(issueURL)
			if issueNum <= 0 {
				return ApplyResult{}, fmt.Errorf("create issue for slice %s returned unexpected URL %q", s.ID, issueURL)
			}
		}

		idToIssue[s.ID] = issueNum
		items = append(items, ApplyItem{
			SliceID:     s.ID,
			Wave:        rep.WaveBySlice[s.ID],
			IssueNumber: issueNum,
			Title:       s.Title,
			Label:       label,
			Deps:        resolvedDeps,
			URL:         issueURL,
		})
	}

	res := ApplyResult{
		DryRun:    opts.DryRun,
		Repo:      repo,
		PlanTitle: rep.PlanTitle,
		IDToIssue: idToIssue,
		Items:     items,
	}
	if !opts.DryRun && strings.TrimSpace(opts.OutMap) != "" {
		payload, err := marshalPrettyJSON(res)
		if err != nil {
			return ApplyResult{}, err
		}
		if err := contract.WriteFileAtomic(opts.OutMap, payload, 0o644); err != nil {
			return ApplyResult{}, fmt.Errorf("write --out-map %q: %w", opts.OutMap, err)
		}
	}
	return res, nil
}

func ensureBlockedLabels(deps board.Deps, repo string) {
	labels := []struct{ name, color, desc string }{
		{"status:ready", "0E8A16", "Unclaimed slice ready for pickup"},
		{"status:blocked", "6E7781", "Waiting on prerequisite dependency issues"},
		{"status:blocked-human", "D73A4A", "Escalated to human CODEOWNERS after 3 review rounds"},
	}
	for _, lbl := range labels {
		_, _, _ = deps.Runner.Run(
			deps.WorkDir, nil,
			"gh", "label", "create", lbl.name,
			"--repo", repo,
			"--color", lbl.color,
			"--description", lbl.desc,
			"--force",
		)
	}
}

func parseCreatedIssueNumber(out string) int {
	m := createdIssueURLRe.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func marshalPrettyJSON(v any) ([]byte, error) {
	var b strings.Builder
	if err := RenderJSON(&b, v); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}
