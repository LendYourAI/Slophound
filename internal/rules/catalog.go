package rules

import (
	"sort"
	"strings"
)

// Rule describes structured metadata, rationale, and Bad-vs-Good examples for a Slophound rule.
type Rule struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Category         string `json:"category"`
	Severity         string `json:"severity"`
	SecuritySeverity string `json:"security_severity"`
	Pack             string `json:"pack"`
	Rationale        string `json:"rationale"`
	BadExample       string `json:"bad_example"`
	GoodExample      string `json:"good_example"`
}

var (
	catalogList  []Rule
	catalogByID  map[string]Rule
	ruleAliasMap = map[string]string{
		"secret-pattern": "secret-assignment",
	}
	packAliasMap = map[string]string{
		"golang":     "go",
		"phpvanilla": "php-vanilla",
		"sql":        "sql-migrations",
		"gha":        "github-actions",
	}
)

func init() {
	var merged []Rule
	merged = append(merged, universalRules...)
	merged = append(merged, slopRules...)
	merged = append(merged, packRules...)
	merged = append(merged, phpRules...)
	merged = append(merged, planRules...)

	sort.Slice(merged, func(i, j int) bool {
		li := strings.ToLower(merged[i].ID)
		lj := strings.ToLower(merged[j].ID)
		if li != lj {
			return li < lj
		}
		return merged[i].ID < merged[j].ID
	})

	catalogList = merged
	catalogByID = make(map[string]Rule, len(merged))
	for _, r := range merged {
		catalogByID[strings.ToLower(r.ID)] = r
	}
}

// All returns a deterministic copy of every rule in the catalog sorted by ID.
func All() []Rule {
	out := make([]Rule, len(catalogList))
	copy(out, catalogList)
	return out
}

// Lookup finds a rule by ID using case-insensitive matching with trimmed whitespace.
func Lookup(id string) (Rule, bool) {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return Rule{}, false
	}
	if canonical, ok := ruleAliasMap[key]; ok {
		key = canonical
	}
	r, ok := catalogByID[key]
	return r, ok
}

// Filter returns all rules matching optional pack and category filters (empty matches all).
func Filter(pack, category string) []Rule {
	pKey := normalizePackFilter(pack)
	cKey := strings.ToLower(strings.TrimSpace(category))

	out := make([]Rule, 0, len(catalogList))
	for _, r := range catalogList {
		if pKey != "" && strings.ToLower(r.Pack) != pKey {
			continue
		}
		if cKey != "" && strings.ToLower(r.Category) != cKey {
			continue
		}
		out = append(out, r)
	}
	return out
}

func normalizePackFilter(pack string) string {
	key := strings.ToLower(strings.TrimSpace(pack))
	if canonical, ok := packAliasMap[key]; ok {
		return canonical
	}
	return key
}
