package ctxcompile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/LendYourAI/slophound/internal/memory"
)

func buildRepoMapSection(commit string, summaries []FileSummary) *Section {
	if len(summaries) == 0 {
		return nil
	}
	var b strings.Builder
	if commit != "" {
		fmt.Fprintf(&b, "_Pinned commit: `%s`_\n", commit)
	}
	for _, s := range summaries {
		fmt.Fprintf(&b, "### `%s` (%s, %d lines)\n", s.Path, s.Language, s.LineCount)
		if len(s.LocalImports) > 0 {
			fmt.Fprintf(&b, "imports: %s\n", strings.Join(s.LocalImports, ", "))
		}
		for _, decl := range s.Declarations {
			b.WriteString("  " + decl + "\n")
		}
	}
	content := strings.TrimSpace(b.String())
	return &Section{
		Kind:    SectionRepoMap,
		Title:   "Repo Map",
		Content: content,
		Tokens:  EstimateTokens(content),
	}
}

func buildTaskContractSection(tc *TaskContractInfo) *Section {
	if tc == nil {
		return nil
	}
	var b strings.Builder
	if tc.ID != "" || tc.Title != "" {
		fmt.Fprintf(&b, "- Task: %s %s\n", tc.ID, tc.Title)
	}
	if strings.TrimSpace(tc.Objective) != "" {
		fmt.Fprintf(&b, "- Objective: %s\n", strings.TrimSpace(tc.Objective))
	}
	if len(tc.AllowedPaths) > 0 {
		fmt.Fprintf(&b, "- Allowed paths: `%s`\n", strings.Join(tc.AllowedPaths, "`, `"))
	}
	if strings.TrimSpace(tc.VerificationCommand) != "" {
		fmt.Fprintf(&b, "- Verification: `%s`\n", strings.TrimSpace(tc.VerificationCommand))
	}
	if len(tc.AcceptanceCriteria) > 0 {
		b.WriteString("- Acceptance criteria:\n")
		for _, ac := range tc.AcceptanceCriteria {
			fmt.Fprintf(&b, "  - %s\n", strings.TrimSpace(ac))
		}
	}
	content := strings.TrimSpace(b.String())
	if content == "" {
		return nil
	}
	return &Section{
		Kind:    SectionTaskContract,
		Title:   "Task Contract",
		Content: content,
		Tokens:  EstimateTokens(content),
	}
}

func buildNegativeResultSection(cards []memory.Card, external []ExternalNote) *Section {
	type negEntry struct {
		updatedAt string
		id        string
		text      string
	}
	var entries []negEntry
	for _, c := range cards {
		entries = append(entries, negEntry{
			updatedAt: c.UpdatedAt,
			id:        c.ID,
			text:      fmt.Sprintf("- `%s` (%s): %s — %s", c.ID, c.UpdatedAt, c.Title, strings.TrimSpace(c.Body)),
		})
	}
	for idx, n := range external {
		id := n.ID
		if id == "" {
			id = fmt.Sprintf("attempt-%d", idx+1)
		}
		entries = append(entries, negEntry{
			updatedAt: n.UpdatedAt,
			id:        id,
			text:      fmt.Sprintf("- `%s`: %s", id, strings.TrimSpace(n.Content)),
		})
	}
	if len(entries) == 0 {
		return nil
	}
	// Oldest to newest deterministic ordering.
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].updatedAt != entries[j].updatedAt {
			return entries[i].updatedAt < entries[j].updatedAt
		}
		return entries[i].id < entries[j].id
	})

	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.text)
	}
	content := strings.Join(lines, "\n")
	return &Section{
		Kind:    SectionNegativeResult,
		Title:   "Prior Negative Results",
		Content: content,
		Tokens:  EstimateTokens(content),
	}
}

func buildSuffixSections(checkpoints, submissions []ExternalNote) []Section {
	var out []Section
	if len(checkpoints) > 0 {
		var lines []string
		for _, cp := range checkpoints {
			lines = append(lines, "- "+strings.TrimSpace(cp.Content))
		}
		content := strings.Join(lines, "\n")
		out = append(out, Section{
			Kind:    SectionCheckpoint,
			Title:   "Checkpoint",
			Content: content,
			Tokens:  EstimateTokens(content),
		})
	}
	if len(submissions) > 0 {
		var lines []string
		for _, sub := range submissions {
			lines = append(lines, "- "+strings.TrimSpace(sub.Content))
		}
		content := strings.Join(lines, "\n")
		out = append(out, Section{
			Kind:    SectionSubmissionSummary,
			Title:   "Submission Summary",
			Content: content,
			Tokens:  EstimateTokens(content),
		})
	}
	return out
}

func applyTokenBudget(sections []Section, maxTokens int) ([]Section, int, bool) {
	if maxTokens <= 0 || len(sections) == 0 {
		return sections, 0, false
	}

	total := sumSectionTokens(sections)
	if total <= maxTokens {
		return sections, total, false
	}

	// Trim in reverse priority order while keeping canonical section order.
	orderToTrim := []string{
		SectionRepoMap,
		SectionMemoryCard,
		SectionNegativeResult,
		SectionDecision,
		SectionCheckpoint,
		SectionSubmissionSummary,
		SectionTaskContract,
		SectionContextPack,
	}

	truncated := false
	for _, kind := range orderToTrim {
		if total <= maxTokens {
			break
		}
		for i := range sections {
			if sections[i].Kind != kind {
				continue
			}
			excess := total - maxTokens
			if excess <= 0 {
				break
			}
			minKeep := 24
			if maxTokens < 160 {
				minKeep = 8
			}
			if sections[i].Tokens <= minKeep {
				continue
			}
			targetTokens := sections[i].Tokens - excess
			if targetTokens < minKeep {
				targetTokens = minKeep
			}
			sections[i].Content = truncateToTokenBudget(sections[i].Content, targetTokens)
			sections[i].Tokens = EstimateTokens(sections[i].Content)
			sections[i].Truncated = true
			truncated = true
			total = sumSectionTokens(sections)
		}
	}

	// If headers + minimum markers still exceed maxTokens on ultra-tight budgets, drop lowest-priority sections.
	for _, kind := range orderToTrim {
		if total <= maxTokens || len(sections) <= 1 {
			break
		}
		filtered := sections[:0]
		dropped := false
		for _, s := range sections {
			if s.Kind == kind && !dropped {
				dropped = true
				truncated = true
				continue
			}
			filtered = append(filtered, s)
		}
		sections = filtered
		total = sumSectionTokens(sections)
	}

	return sections, total, truncated
}

func sumSectionTokens(sections []Section) int {
	total := 0
	for i, s := range sections {
		if i > 0 {
			total += 1
		}
		header := fmt.Sprintf("## %s (`%s`)\n\n", s.Title, s.Kind)
		total += s.Tokens + EstimateTokens(header)
	}
	if len(sections) > 0 {
		// Reserve tokens for RenderMarkdown summary footer line.
		total += EstimateTokens("\n_tokens=9999/9999 | repo_map_files=99 | omitted_cards=99 | stale_cards=99_\n")
	}
	return total
}

func truncateToTokenBudget(text string, maxTokens int) string {
	const marker = "\n... [truncated for token budget]"
	maxChars := maxTokens * 4
	if maxChars <= len(marker)+16 {
		return "[truncated for token budget]"
	}
	limit := maxChars - len(marker)
	if len(text) <= maxChars {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	cut := strings.LastIndex(text[:limit], "\n")
	if cut <= 0 {
		cut = limit
	}
	return strings.TrimRight(text[:cut], "\n") + marker
}

// RenderMarkdown renders CompiledContext in canonical prompt-cache section order.
func RenderMarkdown(c CompiledContext) string {
	var b strings.Builder
	for i, s := range c.Sections {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "## %s (`%s`)\n%s\n", s.Title, s.Kind, strings.TrimSpace(s.Content))
	}
	fmt.Fprintf(&b, "\n_tokens=%d/%d | repo_map_files=%d | omitted_cards=%d | stale_cards=%d_\n",
		c.EstimatedTokens, c.MaxTokens, len(c.RepoMapFiles), c.OmittedCards, c.StaleCards)
	return b.String()
}

// RenderJSON renders CompiledContext as deterministic pretty-printed JSON.
func RenderJSON(c CompiledContext) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
