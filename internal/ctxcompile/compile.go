package ctxcompile

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/fspath"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/memory"
)

var decisionIDRe = regexp.MustCompile(`\b(D-\d{1,4})\b`)

// Compile produces a deterministic, prompt-cache-ordered CompiledContext within MaxTokens.
func Compile(opts CompileOptions) (CompiledContext, error) {
	repoDir, _, err := fspath.ConfineRoot(opts.RepoDir)
	if err != nil {
		return CompiledContext{}, err
	}
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	runner := opts.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}

	commit := strings.TrimSpace(opts.BaseCommit)
	if commit == "" {
		commit = memory.CurrentHeadSHA(repoDir, runner)
	}

	taskInfo, err := resolveTaskContract(repoDir, opts.TaskRef, opts.TaskContract)
	if err != nil {
		return CompiledContext{}, err
	}

	targets := normalizeTargets(opts.Paths)
	if len(targets) == 0 && taskInfo != nil && len(taskInfo.AllowedPaths) > 0 {
		targets = normalizeTargets(taskInfo.AllowedPaths)
	}

	localCards, err := memory.LoadAll(repoDir)
	if err != nil {
		return CompiledContext{}, err
	}
	localCards, err = memory.DetectStaleness(repoDir, runner, localCards)
	if err != nil {
		return CompiledContext{}, err
	}

	mergedCards := mergeMemoryCards(localCards, opts.ExternalMemoryCards)
	staleCount := 0
	for _, c := range mergedCards {
		if c.Stale {
			staleCount++
		}
	}

	var ruleCards, negCards []memory.Card
	for _, c := range mergedCards {
		if c.Kind == memory.KindNegativeResult {
			negCards = append(negCards, c)
		} else {
			ruleCards = append(ruleCards, c)
		}
	}

	cardBudget := maxTokens / 2
	if cardBudget < 400 {
		cardBudget = maxTokens
	}
	forPathsRes, err := memory.ForPaths(ruleCards, targets, "", cardBudget)
	if err != nil {
		return CompiledContext{}, err
	}

	negRes, err := memory.ForPaths(negCards, targets, memory.KindNegativeResult, maxTokens/4)
	if err != nil {
		return CompiledContext{}, err
	}

	allFiles, err := collectRepoFiles(repoDir)
	if err != nil {
		return CompiledContext{}, err
	}
	repoSummaries, includedFiles := buildRepoMap(repoDir, allFiles, targets)

	sections := make([]Section, 0, 8)
	if sec := buildContextPackSection(repoDir, opts.ContextPacks); sec != nil {
		sections = append(sections, *sec)
	}
	if sec := buildMemoryCardSection(forPathsRes); sec != nil {
		sections = append(sections, *sec)
	}
	if sec := buildDecisionSection(forPathsRes.Cards, opts.ExternalDecisions, targets); sec != nil {
		sections = append(sections, *sec)
	}
	if sec := buildRepoMapSection(commit, repoSummaries); sec != nil {
		sections = append(sections, *sec)
	}
	if sec := buildTaskContractSection(taskInfo); sec != nil {
		sections = append(sections, *sec)
	}
	if sec := buildNegativeResultSection(negRes.Cards, opts.NegativeResults); sec != nil {
		sections = append(sections, *sec)
	}
	sections = append(sections, buildSuffixSections(opts.Checkpoints, opts.SubmissionSummaries)...)

	sections, totalTokens, truncated := applyTokenBudget(sections, maxTokens)

	return CompiledContext{
		Commit:          commit,
		TargetPaths:     targets,
		RepoMapFiles:    includedFiles,
		Sections:        sections,
		MaxTokens:       maxTokens,
		EstimatedTokens: totalTokens,
		OmittedCards:    forPathsRes.OmittedCount,
		StaleCards:      staleCount,
		Truncated:       truncated,
	}, nil
}

func resolveTaskContract(repoDir, taskRef string, explicit *TaskContractInfo) (*TaskContractInfo, error) {
	if explicit != nil {
		return explicit, nil
	}
	ref := strings.TrimSpace(taskRef)
	if ref != "" {
		return loadTaskRef(repoDir, ref)
	}
	active, found, err := board.LoadActiveTask(repoDir)
	if err != nil || !found {
		return nil, err
	}
	if activeBranch := strings.TrimSpace(active.Branch); activeBranch != "" {
		out, gitErr := exec.Command("git", "-C", repoDir, "rev-parse", "--abbrev-ref", "HEAD").Output()
		if gitErr == nil {
			curBranch := strings.TrimSpace(string(out))
			if curBranch != "" && curBranch != activeBranch {
				return nil, nil
			}
		}
	}
	return &TaskContractInfo{
		ID:                 fmt.Sprintf("#%d", active.Issue),
		Title:              active.Title,
		AcceptanceCriteria: active.AcceptanceCriteria,
		AllowedPaths:       active.AllowedPaths,
	}, nil
}

func loadTaskRef(repoDir, ref string) (*TaskContractInfo, error) {
	cand, err := fspath.ConfineExistingFile(repoDir, ref)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(cand)
	if err != nil {
		return nil, fmt.Errorf("read --task %q: %w", ref, err)
	}

	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "{") {
		var tc TaskContractInfo
		if err := json.Unmarshal(raw, &tc); err == nil && (tc.Title != "" || tc.Objective != "" || len(tc.AllowedPaths) > 0) {
			return &tc, nil
		}
	}

	allowed, _, criteria := board.ParseIssueContract(string(raw))
	title := ""
	for _, ln := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		tr := strings.TrimSpace(ln)
		if strings.HasPrefix(tr, "# ") {
			title = strings.TrimSpace(strings.TrimPrefix(tr, "# "))
			break
		}
	}
	return &TaskContractInfo{
		ID:                 filepath.Base(cand),
		Title:              title,
		AcceptanceCriteria: criteria,
		AllowedPaths:       allowed,
	}, nil
}

func normalizeTargets(paths []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, p := range paths {
		for _, part := range strings.Split(p, ",") {
			norm := memory.NormalizeGlob(strings.ReplaceAll(strings.TrimSpace(part), "\\", "/"))
			if norm != "" && !seen[norm] {
				seen[norm] = true
				out = append(out, norm)
			}
		}
	}
	sort.Strings(out)
	return out
}

func mergeMemoryCards(local, external []memory.Card) []memory.Card {
	byID := make(map[string]memory.Card, len(local)+len(external))
	for _, c := range local {
		byID[c.ID] = c
	}
	for _, c := range external {
		if _, exists := byID[c.ID]; !exists {
			if c.Tokens <= 0 {
				c.Tokens = memory.EstimateCardTokens(c)
			}
			byID[c.ID] = c
		}
	}
	out := make([]memory.Card, 0, len(byID))
	for _, c := range byID {
		out = append(out, c)
	}
	memory.SortCards(out)
	return out
}

func buildContextPackSection(repoDir string, externalPacks []string) *Section {
	var b strings.Builder
	for _, pk := range externalPacks {
		if t := strings.TrimSpace(pk); t != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(t)
		}
	}
	if b.Len() == 0 {
		cfg, err := config.Load(repoDir)
		stacks := config.DetectStacks(repoDir)
		stackText := "none"
		if len(stacks) > 0 {
			stackText = strings.Join(stacks, ", ")
		}
		fmt.Fprintf(&b, "- Repo stacks: %s\n", stackText)
		if err == nil {
			fmt.Fprintf(&b, "- Guardrails: max_files=%d, max_changed_lines=%d", cfg.MaxFiles, cfg.MaxChangedLines)
			if len(cfg.AllowedPaths) > 0 {
				fmt.Fprintf(&b, ", allowed_paths=[%s]", strings.Join(cfg.AllowedPaths, ", "))
			}
			b.WriteByte('\n')
		}
	}
	content := strings.TrimSpace(b.String())
	if content == "" {
		return nil
	}
	return &Section{
		Kind:    SectionContextPack,
		Title:   "Context Pack",
		Content: content,
		Tokens:  EstimateTokens(content),
	}
}

func buildMemoryCardSection(res memory.ForPathsResult) *Section {
	if len(res.Cards) == 0 && res.OmittedCount == 0 {
		return nil
	}
	var b strings.Builder
	for _, c := range res.Cards {
		staleTag := ""
		if c.Stale {
			staleTag = fmt.Sprintf(" [STALE: %s]", strings.Join(c.StaleFiles, ", "))
		}
		fmt.Fprintf(&b, "- **[%s] `%s`** (%s)%s: %s\n", c.Kind, c.ID, strings.Join(c.Paths, ", "), staleTag, c.Title)
		for _, ln := range strings.Split(strings.TrimSpace(c.Body), "\n") {
			if t := strings.TrimSpace(ln); t != "" {
				fmt.Fprintf(&b, "  %s\n", t)
			}
		}
	}
	if res.OmittedCount > 0 {
		fmt.Fprintf(&b, "- [truncated: %d additional matching memory card(s) omitted for budget]\n", res.OmittedCount)
	}
	content := strings.TrimSpace(b.String())
	return &Section{
		Kind:    SectionMemoryCard,
		Title:   "Memory Cards",
		Content: content,
		Tokens:  EstimateTokens(content),
	}
}

func buildDecisionSection(cards []memory.Card, external []ExternalDecision, targets []string) *Section {
	seen := make(map[string]bool)
	var lines []string

	extSorted := append([]ExternalDecision(nil), external...)
	sort.Slice(extSorted, func(i, j int) bool { return extSorted[i].ID < extSorted[j].ID })
	for _, d := range extSorted {
		if !decisionMatchesTargets(d.Paths, targets) {
			continue
		}
		if seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		label := d.ID
		if d.Title != "" {
			label += " (" + d.Title + ")"
		}
		lines = append(lines, fmt.Sprintf("- **%s**: %s", label, strings.TrimSpace(d.Summary)))
	}

	for _, c := range cards {
		if c.Evidence == "" {
			continue
		}
		for _, m := range decisionIDRe.FindAllStringSubmatch(c.Evidence, -1) {
			id := m[1]
			if !seen[id] {
				seen[id] = true
				lines = append(lines, fmt.Sprintf("- **%s** (via `%s`): %s", id, c.ID, c.Title))
			}
		}
	}

	if len(lines) == 0 {
		return nil
	}
	content := strings.Join(lines, "\n")
	return &Section{
		Kind:    SectionDecision,
		Title:   "Active Decisions",
		Content: content,
		Tokens:  EstimateTokens(content),
	}
}

func decisionMatchesTargets(decPaths, targets []string) bool {
	if len(decPaths) == 0 || len(targets) == 0 {
		return true
	}
	for _, dp := range decPaths {
		np := memory.NormalizeGlob(dp)
		if memory.IsGlobalGlob(np) {
			return true
		}
		for _, t := range targets {
			if gitdiff.MatchGlob(np, t) || gitdiff.MatchGlob(t, np) || contract.GlobsOverlap(np, t) {
				return true
			}
		}
	}
	return false
}
