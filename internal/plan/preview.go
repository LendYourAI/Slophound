package plan

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// RenderCheckText writes validation results and wave summary in plain text.
func RenderCheckText(w io.Writer, rep CheckReport) {
	status := "PASS"
	if !rep.OK {
		status = "FAIL"
	}
	fmt.Fprintf(w, "slophound plan check: %s | plan=%q | slices=%d | waves=%d | max_parallel=%d | errors=%d | warnings=%d\n",
		status, rep.PlanTitle, rep.TotalSlices, rep.WaveCount, rep.MaxWidth, len(rep.Errors), len(rep.Warnings))

	for _, f := range rep.Errors {
		fmt.Fprintf(w, "  [ERROR] [%s] %s\n", f.Code, f.Message)
		if f.Hint != "" {
			fmt.Fprintf(w, "          hint: %s\n", f.Hint)
		}
	}
	for _, f := range rep.Warnings {
		fmt.Fprintf(w, "  [WARN]  [%s] %s\n", f.Code, f.Message)
		if f.Hint != "" {
			fmt.Fprintf(w, "          hint: %s\n", f.Hint)
		}
	}
}

// RenderPreviewText writes a readable wave schedule table and slice summary to w.
func RenderPreviewText(w io.Writer, m Manifest, rep CheckReport) {
	byID := sliceIndex(m)
	fmt.Fprintf(w, "Plan Preview: %s\n", rep.PlanTitle)
	fmt.Fprintf(w, "Total slices: %d | Waves: %d | Max parallel agents: %d\n\n", rep.TotalSlices, rep.WaveCount, rep.MaxWidth)

	for _, wave := range rep.Waves {
		fmt.Fprintf(w, "Wave %d (%d slice(s)):\n", wave.Wave, len(wave.SliceIDs))
		for _, id := range wave.SliceIDs {
			s := byID[id]
			deps := "none"
			if len(s.Dependencies) > 0 {
				deps = strings.Join(s.Dependencies, ", ")
			}
			fmt.Fprintf(w, "  - %-6s [%s] %s (deps: %s | ~%df / ~%d LOC)\n",
				s.ID, s.Type, s.Title, deps, s.EstimatedFiles, s.EstimatedLOC)
		}
		fmt.Fprintln(w)
	}
	if len(rep.Warnings) > 0 {
		fmt.Fprintf(w, "Warnings (%d):\n", len(rep.Warnings))
		for _, warn := range rep.Warnings {
			fmt.Fprintf(w, "  - [%s] %s\n", warn.Code, warn.Message)
		}
	}
}

// RenderPreviewMarkdown writes a Markdown wave table and GitHub-compatible Mermaid flowchart LR DAG.
func RenderPreviewMarkdown(w io.Writer, m Manifest, rep CheckReport) {
	byID := sliceIndex(m)
	fmt.Fprintf(w, "## Plan Preview: %s\n\n", rep.PlanTitle)
	fmt.Fprintf(w, "- **Total slices:** %d\n- **Waves:** %d\n- **Max parallel width:** %d\n\n",
		rep.TotalSlices, rep.WaveCount, rep.MaxWidth)

	fmt.Fprintln(w, "| Wave | Slice | Type | Title | Dependencies | Estimate |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|")
	for _, wave := range rep.Waves {
		for _, id := range wave.SliceIDs {
			s := byID[id]
			deps := "None"
			if len(s.Dependencies) > 0 {
				deps = strings.Join(s.Dependencies, ", ")
			}
			fmt.Fprintf(w, "| %d | `%s` | `%s` | %s | %s | ~%df / ~%d LOC |\n",
				wave.Wave, s.ID, s.Type, escapePipe(s.Title), escapePipe(deps), s.EstimatedFiles, s.EstimatedLOC)
		}
	}

	fmt.Fprintln(w, "\n```mermaid")
	fmt.Fprintln(w, "flowchart LR")
	for _, id := range rep.TopologicalOrder {
		s := byID[id]
		node := mermaidID(s.ID)
		label := fmt.Sprintf("%s: %s", s.ID, sanitizeMermaidLabel(s.Title))
		fmt.Fprintf(w, "  %s[\"%s\"]\n", node, label)
	}
	for _, id := range rep.TopologicalOrder {
		s := byID[id]
		seen := make(map[string]bool)
		for _, dep := range s.Dependencies {
			d := strings.TrimSpace(dep)
			if d == "" || seen[d] {
				continue
			}
			if _, ok := byID[d]; ok {
				seen[d] = true
				fmt.Fprintf(w, "  %s --> %s\n", mermaidID(d), mermaidID(s.ID))
			}
		}
	}
	fmt.Fprintln(w, "```")
}

// RenderJSON pretty-prints an arbitrary report payload as JSON to w.
func RenderJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func sliceIndex(m Manifest) map[string]Slice {
	idx := make(map[string]Slice, len(m.Slices))
	for _, s := range m.Slices {
		idx[s.ID] = s
	}
	return idx
}

func mermaidID(id string) string {
	var b strings.Builder
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "slice"
	}
	return b.String()
}

func sanitizeMermaidLabel(s string) string {
	s = strings.ReplaceAll(s, "\"", "'")
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 48 {
		return s[:45] + "..."
	}
	return s
}

func escapePipe(s string) string {
	return strings.ReplaceAll(s, "|", "\\|")
}
