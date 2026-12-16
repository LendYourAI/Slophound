package memory

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/gitdiff"
)

// DetectStaleness compares each card's verified_commit against HEAD via git diff --name-only.
func DetectStaleness(repoDir string, runner board.Runner, cards []Card) ([]Card, error) {
	if len(cards) == 0 {
		return cards, nil
	}
	if runner == nil {
		runner = board.ExecRunner{}
	}
	headSHA := CurrentHeadSHA(repoDir, runner)
	if headSHA == "" {
		return cards, nil
	}

	diffCache := make(map[string][]string)
	missingCommit := make(map[string]bool)

	for i := range cards {
		vc := strings.ToLower(strings.TrimSpace(cards[i].VerifiedCommit))
		if vc == "" || !hexSHARe.MatchString(vc) || vc == headSHA {
			continue
		}
		changed, cached := diffCache[vc]
		if !cached && !missingCommit[vc] {
			out, _, err := runner.Run(repoDir, nil, "git", "diff", "--name-only", vc+"..HEAD", "--")
			if err != nil {
				missingCommit[vc] = true
			} else {
				changed = splitNonEmptyLines(string(out))
				diffCache[vc] = changed
			}
		}
		if missingCommit[vc] {
			cards[i].Stale = true
			cards[i].StaleFiles = []string{"<verified_commit-not-found>"}
			continue
		}
		var hits []string
		for _, chFile := range changed {
			normFile := NormalizeGlob(filepath.ToSlash(chFile))
			for _, pat := range cards[i].Paths {
				if gitdiff.MatchGlob(NormalizeGlob(pat), normFile) {
					hits = append(hits, normFile)
					break
				}
			}
		}
		if len(hits) > 0 {
			sort.Strings(hits)
			cards[i].Stale = true
			cards[i].StaleFiles = hits
		}
	}
	return cards, nil
}

// ForPaths selects global invariants plus cards overlapping targets, enforcing maxTokens.
func ForPaths(cards []Card, targets []string, kindFilter string, maxTokens int) (ForPathsResult, error) {
	if maxTokens <= 0 {
		maxTokens = DefaultForPathsMaxTokens
	}
	normTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		if err := ValidateGlob(trimmed, KindInvariant); err != nil {
			return ForPathsResult{}, fmt.Errorf("invalid target path %q: %w", t, err)
		}
		normTargets = append(normTargets, NormalizeGlob(trimmed))
	}

	matched := make([]Card, 0, len(cards))
	for _, c := range cards {
		if kindFilter != "" && c.Kind != kindFilter {
			continue
		}
		if cardMatchesTargets(c, normTargets) {
			matched = append(matched, c)
		}
	}
	SortCards(matched)

	selected := make([]Card, 0, len(matched))
	usedTokens := 0
	omitted := 0
	for _, c := range matched {
		cost := c.Tokens
		if cost <= 0 {
			cost = EstimateCardTokens(c)
			c.Tokens = cost
		}
		if len(selected) > 0 && usedTokens+cost > maxTokens {
			omitted++
			continue
		}
		if len(selected) == 0 && cost > maxTokens {
			omitted++
			continue
		}
		selected = append(selected, c)
		usedTokens += cost
	}

	return ForPathsResult{
		Targets:         normTargets,
		Cards:           selected,
		OmittedCount:    omitted,
		EstimatedTokens: usedTokens,
		MaxTokens:       maxTokens,
	}, nil
}

func cardMatchesTargets(c Card, targets []string) bool {
	if c.Kind == KindInvariant && hasAnyGlobalGlob(c.Paths) {
		return true
	}
	if len(targets) == 0 {
		return false
	}
	for _, cardPat := range c.Paths {
		np := NormalizeGlob(cardPat)
		for _, t := range targets {
			if gitdiff.MatchGlob(np, t) || gitdiff.MatchGlob(t, np) || contract.GlobsOverlap(np, t) {
				return true
			}
		}
	}
	return false
}

func pathsOverlap(a, b []string) bool {
	for _, pa := range a {
		for _, pb := range b {
			if contract.GlobsOverlap(NormalizeGlob(pa), NormalizeGlob(pb)) {
				return true
			}
		}
	}
	return false
}

func jaccardSimilarity(a, b string) float64 {
	ta := tokenizeWords(a)
	tb := tokenizeWords(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	inter := 0
	union := len(ta)
	for w := range tb {
		if ta[w] {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func tokenizeWords(s string) map[string]bool {
	out := make(map[string]bool)
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 2 {
			out[cur.String()] = true
		}
		cur.Reset()
	}
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func splitNonEmptyLines(s string) []string {
	var out []string
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
		}
	}
	return out
}
