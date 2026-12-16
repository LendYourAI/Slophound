package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/contract"
)

func confineRoot(repoDir string) (string, string, error) {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", "", fmt.Errorf("stat repo dir %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink repo directory: %s", dir)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("repo path is not a directory: %s", dir)
	}
	rootReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo dir %s: %w", dir, err)
	}
	return dir, rootReal, nil
}

func isWithinRoot(rootReal, candidateReal string) bool {
	ca := filepath.Clean(rootReal)
	cb := filepath.Clean(candidateReal)
	if runtime.GOOS == "windows" && strings.EqualFold(ca, cb) {
		return true
	}
	if ca == cb {
		return true
	}
	rel, err := filepath.Rel(ca, cb)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func confineMemoryDir(repoDir string, create bool) (string, bool, error) {
	dir, rootReal, err := confineRoot(repoDir)
	if err != nil {
		return "", false, err
	}
	cur := dir
	for _, seg := range []string{".slophound", "memory"} {
		cur = filepath.Join(cur, seg)
		info, lErr := os.Lstat(cur)
		if os.IsNotExist(lErr) {
			if !create {
				return "", false, nil
			}
			if mkErr := os.MkdirAll(cur, 0o755); mkErr != nil {
				return "", false, fmt.Errorf("create %s: %w", cur, mkErr)
			}
			info, lErr = os.Lstat(cur)
		}
		if lErr != nil {
			return "", false, fmt.Errorf("stat %s: %w", cur, lErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", false, fmt.Errorf("refusing symlink directory: %s", cur)
		}
		if !info.IsDir() {
			return "", false, fmt.Errorf("%s is not a directory", cur)
		}
		curReal, eErr := filepath.EvalSymlinks(cur)
		if eErr != nil {
			return "", false, fmt.Errorf("resolve %s: %w", cur, eErr)
		}
		if !isWithinRoot(rootReal, curReal) {
			return "", false, fmt.Errorf("%s resolves outside repository root", cur)
		}
	}
	return filepath.Join(dir, ".slophound", "memory"), true, nil
}

func confineMemoryFile(repoDir, name string, createDir bool) (string, error) {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", fmt.Errorf("invalid memory card filename %q", name)
	}
	memDir, exists, err := confineMemoryDir(repoDir, createDir)
	if err != nil {
		return "", err
	}
	if !exists {
		return filepath.Join(repoDir, ".slophound", "memory", name), nil
	}
	_, rootReal, err := confineRoot(repoDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(memDir, name)
	if info, lErr := os.Lstat(target); lErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing symlink memory card: %s/%s", MemoryDirRel, name)
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s/%s is a directory", MemoryDirRel, name)
		}
		targetReal, eErr := filepath.EvalSymlinks(target)
		if eErr != nil {
			return "", fmt.Errorf("resolve %s/%s: %w", MemoryDirRel, name, eErr)
		}
		if !isWithinRoot(rootReal, targetReal) {
			return "", fmt.Errorf("%s/%s resolves outside repository root", MemoryDirRel, name)
		}
	} else if !os.IsNotExist(lErr) {
		return "", fmt.Errorf("stat %s/%s: %w", MemoryDirRel, name, lErr)
	}
	return target, nil
}

// LoadAll reads and parses all valid memory cards under .slophound/memory/ sorted deterministically.
func LoadAll(repoDir string) ([]Card, error) {
	memDir, exists, err := confineMemoryDir(repoDir, false)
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
		full, confErr := confineMemoryFile(repoDir, ent.Name(), false)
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

	target, err := confineMemoryFile(repoDir, card.ID+".md", true)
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
	target, err := confineMemoryFile(repoDir, cleanID+".md", false)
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
			target, confErr := confineMemoryFile(repoDir, c.ID+".md", false)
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
