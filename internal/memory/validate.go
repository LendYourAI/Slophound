package memory

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LendYourAI/slophound/internal/fspath"
	"github.com/LendYourAI/slophound/internal/secrets"
)

var (
	cardIDRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,79}$`)
	hexSHARe  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	globBadCh = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// NormalizeGlob normalizes a forward-slash relative glob without altering validity checks.
func NormalizeGlob(raw string) string {
	g := strings.TrimSpace(raw)
	for strings.HasPrefix(g, "./") {
		g = strings.TrimPrefix(g, "./")
	}
	return g
}

// ValidateGlob checks a single memory card path glob for safety, normalization, and wildcard rules.
func ValidateGlob(raw string, kind string) error {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return fmt.Errorf("path glob must not be empty")
	}
	if globBadCh.MatchString(raw) {
		return fmt.Errorf("path glob contains control characters")
	}
	trimmed := strings.TrimSpace(raw)
	if strings.Contains(trimmed, "\\") {
		return fmt.Errorf("path glob %q must use forward slashes '/'", raw)
	}
	if strings.HasPrefix(trimmed, "/") {
		return fmt.Errorf("path glob %q must not start with '/'", raw)
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) {
		return fmt.Errorf("path glob %q must be repo-relative without drive prefix", raw)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return fmt.Errorf("path glob %q must not contain '..' traversal", raw)
		}
	}
	norm := NormalizeGlob(trimmed)
	if IsGlobalGlob(norm) && kind != KindInvariant {
		return fmt.Errorf("global wildcard %q is allowed only on kind: invariant cards", raw)
	}
	return nil
}

// ValidateCard checks schema, sizes, path globs, control chars, and secrets on a parsed memory card.
func ValidateCard(c Card, raw string) []ValidationIssue {
	var issues []ValidationIssue
	rel := c.RelPath
	if rel == "" && c.ID != "" {
		rel = MemoryDirRel + "/" + c.ID + ".md"
	}
	add := func(ruleID string, line int, msg string) {
		issues = append(issues, ValidationIssue{
			RuleID:  ruleID,
			Path:    rel,
			Line:    line,
			Message: msg,
		})
	}

	if !cardIDRe.MatchString(c.ID) || strings.Contains(c.ID, "..") {
		add("memory-schema", 1, fmt.Sprintf("invalid card id %q (must match ^[a-z0-9][a-z0-9._-]{1,79}$ without '..')", c.ID))
	} else if c.RelPath != "" {
		base := strings.TrimSuffix(path.Base(filepath.ToSlash(c.RelPath)), ".md")
		if base != c.ID {
			add("memory-schema", 1, fmt.Sprintf("card filename %q does not match id %q", path.Base(filepath.ToSlash(c.RelPath)), c.ID))
		}
	}

	titleRunes := utf8.RuneCountInString(strings.TrimSpace(c.Title))
	if titleRunes == 0 {
		add("memory-schema", 1, "card title must not be empty")
	} else if titleRunes > MaxTitleChars {
		add("memory-size", 1, fmt.Sprintf("card title length %d exceeds max %d chars", titleRunes, MaxTitleChars))
	}
	if HasControlChars(c.Title, false) {
		add("memory-schema", 1, "card title contains forbidden control characters")
	}

	if !IsValidKind(c.Kind) {
		add("memory-schema", 1, fmt.Sprintf("invalid card kind %q (expected invariant, decision, gotcha, or negative_result)", c.Kind))
	}

	if len(c.Paths) < MinPaths || len(c.Paths) > MaxPaths {
		add("memory-glob", 1, fmt.Sprintf("card paths count %d must be between %d and %d", len(c.Paths), MinPaths, MaxPaths))
	}
	for _, p := range c.Paths {
		if err := ValidateGlob(p, c.Kind); err != nil {
			add("memory-glob", 1, err.Error())
		}
	}

	if strings.TrimSpace(c.VerifiedCommit) != "" && !hexSHARe.MatchString(c.VerifiedCommit) {
		add("memory-schema", 1, fmt.Sprintf("verified_commit %q must be a 40-char lowercase hex SHA", c.VerifiedCommit))
	}

	evRunes := utf8.RuneCountInString(c.Evidence)
	if evRunes > MaxEvidenceChars {
		add("memory-size", 1, fmt.Sprintf("evidence length %d exceeds max %d chars", evRunes, MaxEvidenceChars))
	}
	if HasControlChars(c.Evidence, false) {
		add("memory-schema", 1, "evidence contains forbidden control characters")
	}

	if strings.TrimSpace(c.UpdatedAt) == "" {
		add("memory-schema", 1, "updated_at timestamp is required")
	} else if _, err := time.Parse(time.RFC3339, c.UpdatedAt); err != nil {
		add("memory-schema", 1, fmt.Sprintf("updated_at %q must be valid RFC3339", c.UpdatedAt))
	}

	bodyRunes := utf8.RuneCountInString(strings.TrimSpace(c.Body))
	if bodyRunes == 0 {
		add("memory-schema", 1, "card body must not be empty")
	} else if bodyRunes > MaxBodyChars {
		add("memory-size", 1, fmt.Sprintf("card body length %d exceeds max %d chars", bodyRunes, MaxBodyChars))
	}
	if HasControlChars(c.Body, true) {
		add("memory-schema", 1, "card body contains forbidden control characters")
	}

	issues = append(issues, scanCardSecrets(c, raw, rel)...)
	return issues
}

func scanCardSecrets(c Card, raw, rel string) []ValidationIssue {
	var issues []ValidationIssue
	seen := make(map[string]bool)
	checkLine := func(lineNo int, text string) {
		if ruleID, ok := secrets.MatchLine(text); ok {
			key := fmt.Sprintf("%s:%d", ruleID, lineNo)
			if seen[key] {
				return
			}
			seen[key] = true
			issues = append(issues, ValidationIssue{
				RuleID:  "memory-secret",
				Path:    rel,
				Line:    lineNo,
				Message: fmt.Sprintf("potential secret detected (%s)", ruleID),
			})
		}
	}

	if raw != "" {
		norm := strings.ReplaceAll(raw, "\r\n", "\n")
		for idx, ln := range strings.Split(norm, "\n") {
			checkLine(idx+1, ln)
		}
		return issues
	}

	checkLine(1, c.Title)
	if c.Evidence != "" {
		checkLine(1, c.Evidence)
	}
	for idx, ln := range strings.Split(strings.ReplaceAll(c.Body, "\r\n", "\n"), "\n") {
		checkLine(idx+1, ln)
	}
	return issues
}

// ValidateRepo inspects all .slophound/memory/*.md files for schema, glob, size, and secret violations.
func ValidateRepo(repoDir string) ([]ValidationIssue, error) {
	memDir, exists, err := fspath.ConfineDir(repoDir, memoryDirSegments, false)
	if err != nil {
		return []ValidationIssue{{
			RuleID:  "memory-schema",
			Path:    MemoryDirRel,
			Message: err.Error(),
		}}, nil
	}
	if !exists {
		return nil, nil
	}

	entries, err := os.ReadDir(memDir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", MemoryDirRel, err)
	}

	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			continue
		}
		names = append(names, ent.Name())
	}
	sort.Strings(names)

	var issues []ValidationIssue
	seenIDs := make(map[string]string)
	var allCards []Card
	for _, name := range names {
		rel := MemoryDirRel + "/" + name
		full, confErr := fspath.ConfineJoinedFile(repoDir, memoryDirSegments, name, false)
		if confErr != nil {
			issues = append(issues, ValidationIssue{
				RuleID:  "memory-glob",
				Path:    rel,
				Message: confErr.Error(),
			})
			continue
		}
		rawBytes, readErr := os.ReadFile(full)
		if readErr != nil {
			issues = append(issues, ValidationIssue{
				RuleID:  "memory-schema",
				Path:    rel,
				Message: fmt.Sprintf("read memory card: %v", readErr),
			})
			continue
		}
		raw := string(rawBytes)
		card, parseErr := ParseCard(raw, rel)
		if parseErr != nil {
			issues = append(issues, ValidationIssue{
				RuleID:  "memory-schema",
				Path:    rel,
				Line:    1,
				Message: parseErr.Error(),
			})
			issues = append(issues, scanCardSecrets(Card{}, raw, rel)...)
			continue
		}

		issues = append(issues, ValidateCard(card, raw)...)
		if card.ID != "" {
			if prev, dup := seenIDs[card.ID]; dup {
				issues = append(issues, ValidationIssue{
					RuleID:  "memory-schema",
					Path:    rel,
					Line:    1,
					Message: fmt.Sprintf("duplicate memory card id %q (already defined in %s)", card.ID, prev),
				})
			} else {
				seenIDs[card.ID] = rel
			}
		}
		allCards = append(allCards, card)
	}

	issues = append(issues, ValidateGlobalBudget(allCards)...)
	return issues, nil
}

// ValidateGlobalBudget enforces repo-wide count and token caps for global wildcard invariants.
func ValidateGlobalBudget(cards []Card) []ValidationIssue {
	globalCards := 0
	globalTokens := 0
	for _, card := range cards {
		if card.Kind == KindInvariant && hasAnyGlobalGlob(card.Paths) {
			globalCards++
			tokens := card.Tokens
			if tokens <= 0 {
				tokens = EstimateCardTokens(card)
			}
			globalTokens += tokens
		}
	}
	var issues []ValidationIssue
	if globalCards > MaxGlobalCards {
		issues = append(issues, ValidationIssue{
			RuleID:  "memory-size",
			Path:    MemoryDirRel,
			Message: fmt.Sprintf("global invariant card count %d exceeds cap %d", globalCards, MaxGlobalCards),
		})
	}
	if globalTokens > MaxGlobalBudgetTokens {
		issues = append(issues, ValidationIssue{
			RuleID:  "memory-size",
			Path:    MemoryDirRel,
			Message: fmt.Sprintf("global invariant budget %d tokens exceeds cap %d", globalTokens, MaxGlobalBudgetTokens),
		})
	}
	return issues
}

func hasAnyGlobalGlob(paths []string) bool {
	for _, p := range paths {
		if IsGlobalGlob(NormalizeGlob(p)) {
			return true
		}
	}
	return false
}
