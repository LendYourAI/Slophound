package memory

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/fspath"
)

var memoryDirSegments = []string{".slophound", "memory"}

// LoadAll reads and parses all valid memory cards under .slophound/memory/ sorted deterministically.
func LoadAll(repoDir string) ([]Card, error) {
	memDir, exists, err := fspath.ConfineDir(repoDir, memoryDirSegments, false)
	if err != nil {
		return nil, err
	}
	if !exists {
		return []Card{}, nil
	}
	entries, err := os.ReadDir(memDir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", MemoryDirRel, err)
	}

	var cards []Card
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			continue
		}
		full, confErr := fspath.ConfineJoinedFile(repoDir, memoryDirSegments, ent.Name(), false)
		if confErr != nil {
			return nil, confErr
		}
		raw, rErr := os.ReadFile(full)
		if rErr != nil {
			return nil, fmt.Errorf("read %s/%s: %w", MemoryDirRel, ent.Name(), rErr)
		}
		rel := MemoryDirRel + "/" + ent.Name()
		card, pErr := ParseCard(string(raw), rel)
		if pErr != nil {
			return nil, fmt.Errorf("%s: %w", rel, pErr)
		}
		for i, p := range card.Paths {
			card.Paths[i] = NormalizeGlob(p)
		}
		cards = append(cards, card)
	}
	SortCards(cards)
	return cards, nil
}

// SortCards sorts memory cards deterministically by canonical kind order then ID.
func SortCards(cards []Card) {
	sort.Slice(cards, func(i, j int) bool {
		ki := KindOrder(cards[i].Kind)
		kj := KindOrder(cards[j].Kind)
		if ki != kj {
			return ki < kj
		}
		return cards[i].ID < cards[j].ID
	})
}

// CurrentHeadSHA returns the 40-char lowercase HEAD commit SHA if available, or "".
func CurrentHeadSHA(repoDir string, runner board.Runner) string {
	if runner == nil {
		runner = board.ExecRunner{}
	}
	out, _, err := runner.Run(repoDir, nil, "git", "rev-parse", "--verify", "HEAD")
	if err != nil {
		return ""
	}
	sha := strings.ToLower(strings.TrimSpace(string(out)))
	if !hexSHARe.MatchString(sha) {
		return ""
	}
	return sha
}

// Propose validates, checks duplicate similarity, pins HEAD, and writes a new memory card.
func Propose(repoDir string, runner board.Runner, now func() time.Time, req ProposeRequest) (Card, error) {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = SlugifyID(req.Title)
	}
	normPaths := make([]string, 0, len(req.Paths))
	for _, p := range req.Paths {
		if t := strings.TrimSpace(p); t != "" {
			normPaths = append(normPaths, NormalizeGlob(t))
		}
	}
	card := Card{
		ID:             id,
		Title:          strings.TrimSpace(req.Title),
		Kind:           strings.TrimSpace(req.Kind),
		Paths:          normPaths,
		VerifiedCommit: CurrentHeadSHA(repoDir, runner),
		Evidence:       strings.TrimSpace(req.Evidence),
		UpdatedAt:      now().UTC().Format(time.RFC3339),
		Body:           strings.TrimSpace(strings.ReplaceAll(req.Body, "\r\n", "\n")),
		RelPath:        MemoryDirRel + "/" + id + ".md",
	}
	card.Tokens = EstimateCardTokens(card)

	formatted := FormatCard(card)
	if issues := ValidateCard(card, formatted); len(issues) > 0 {
		return Card{}, fmt.Errorf("%s: %s", issues[0].RuleID, issues[0].Message)
	}

	existing, err := LoadAll(repoDir)
	if err != nil {
		return Card{}, err
	}
	if !req.Force {
		for _, ex := range existing {
			if ex.ID == card.ID {
				return Card{}, fmt.Errorf("duplicate memory card id %q (use --force to overwrite)", card.ID)
			}
			if pathsOverlap(ex.Paths, card.Paths) {
				sim := jaccardSimilarity(ex.Title+" "+ex.Body, card.Title+" "+card.Body)
				if sim >= 0.75 {
					return Card{}, fmt.Errorf("near-duplicate memory card %q (similarity %.2f >= 0.75; use --force to save anyway)", ex.ID, sim)
				}
			}
		}
	}

	candidateSet := make([]Card, 0, len(existing)+1)
	replaced := false
	for _, ex := range existing {
		if ex.ID == card.ID {
			candidateSet = append(candidateSet, card)
			replaced = true
		} else {
			candidateSet = append(candidateSet, ex)
		}
	}
	if !replaced {
		candidateSet = append(candidateSet, card)
	}
	if budgetIssues := ValidateGlobalBudget(candidateSet); len(budgetIssues) > 0 {
		return Card{}, fmt.Errorf("%s: %s", budgetIssues[0].RuleID, budgetIssues[0].Message)
	}

	target, err := fspath.ConfineJoinedFile(repoDir, memoryDirSegments, card.ID+".md", true)
	if err != nil {
		return Card{}, err
	}
	if err := contract.WriteFileAtomic(target, []byte(formatted), 0o644); err != nil {
		return Card{}, fmt.Errorf("write memory card: %w", err)
	}
	return card, nil
}

// Verify refreshes verified_commit to HEAD and updated_at on an existing memory card.
func Verify(repoDir string, runner board.Runner, now func() time.Time, id string) (Card, error) {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	cleanID := strings.TrimSuffix(strings.TrimSpace(id), ".md")
	if !cardIDRe.MatchString(cleanID) {
		return Card{}, fmt.Errorf("invalid card id %q", id)
	}
	target, err := fspath.ConfineJoinedFile(repoDir, memoryDirSegments, cleanID+".md", false)
	if err != nil {
		return Card{}, err
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return Card{}, fmt.Errorf("read %s/%s.md: %w", MemoryDirRel, cleanID, err)
	}
	rel := MemoryDirRel + "/" + cleanID + ".md"
	card, err := ParseCard(string(raw), rel)
	if err != nil {
		return Card{}, err
	}
	headSHA := CurrentHeadSHA(repoDir, runner)
	if headSHA == "" {
		return Card{}, fmt.Errorf("cannot verify %q: git HEAD commit is unavailable", cleanID)
	}
	card.VerifiedCommit = headSHA
	card.UpdatedAt = now().UTC().Format(time.RFC3339)
	formatted := FormatCard(card)
	if issues := ValidateCard(card, formatted); len(issues) > 0 {
		return Card{}, fmt.Errorf("%s: %s", issues[0].RuleID, issues[0].Message)
	}
	if err := contract.WriteFileAtomic(target, []byte(formatted), 0o644); err != nil {
		return Card{}, fmt.Errorf("write %s: %w", rel, err)
	}
	card.Stale = false
	card.StaleFiles = nil
	return card, nil
}

// PruneStale lists (dryRun=true) or deletes stale memory cards under .slophound/memory/.
func PruneStale(repoDir string, runner board.Runner, dryRun bool) ([]Card, error) {
	cards, err := LoadAll(repoDir)
	if err != nil {
		return nil, err
	}
	cards, err = DetectStaleness(repoDir, runner, cards)
	if err != nil {
		return nil, err
	}
	var stale []Card
	for _, c := range cards {
		if !c.Stale {
			continue
		}
		if !dryRun {
			target, confErr := fspath.ConfineJoinedFile(repoDir, memoryDirSegments, c.ID+".md", false)
			if confErr != nil {
				return nil, confErr
			}
			if rmErr := os.Remove(target); rmErr != nil {
				return nil, fmt.Errorf("remove %s: %w", c.RelPath, rmErr)
			}
		}
		stale = append(stale, c)
	}
	return stale, nil
}
