package memory

import "strings"

const (
	// MemoryDirRel is the git-versioned directory holding shared memory cards.
	MemoryDirRel = ".slophound/memory"
	// MaxTitleChars is the maximum rune length of a memory card title.
	MaxTitleChars = 120
	// MaxBodyChars is the maximum rune length of a memory card body.
	MaxBodyChars = 1500
	// MaxEvidenceChars is the maximum rune length of a memory card evidence ref.
	MaxEvidenceChars = 160
	// MinPaths is the minimum number of path globs per memory card.
	MinPaths = 1
	// MaxPaths is the maximum number of path globs per memory card.
	MaxPaths = 15
	// MaxGlobalBudgetTokens caps total estimated tokens across global invariant cards.
	MaxGlobalBudgetTokens = 600
	// MaxGlobalCards caps the number of global wildcard invariant cards.
	MaxGlobalCards = 8
	// DefaultForPathsMaxTokens is the default token cap for `slophound memory for-paths`.
	DefaultForPathsMaxTokens = 1500
	// DefaultSyncMaxTokens is the default token budget for the managed agent docs block.
	DefaultSyncMaxTokens = 350

	// MemoryMarkerBegin marks the start of the managed memory block in AGENTS.md / CLAUDE.md.
	MemoryMarkerBegin = "<!-- slophound:memory:begin -->"
	// MemoryMarkerEnd marks the end of the managed memory block in AGENTS.md / CLAUDE.md.
	MemoryMarkerEnd = "<!-- slophound:memory:end -->"

	KindInvariant      = "invariant"
	KindDecision       = "decision"
	KindGotcha         = "gotcha"
	KindNegativeResult = "negative_result"
)

// Card represents a single git-versioned memory card under .slophound/memory/<id>.md.
type Card struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Kind           string   `json:"kind"`
	Paths          []string `json:"paths"`
	VerifiedCommit string   `json:"verified_commit,omitempty"`
	Evidence       string   `json:"evidence,omitempty"`
	UpdatedAt      string   `json:"updated_at"`
	Body           string   `json:"body"`
	RelPath        string   `json:"rel_path,omitempty"`
	Stale          bool     `json:"stale"`
	StaleFiles     []string `json:"stale_files,omitempty"`
	Tokens         int      `json:"tokens"`
}

// ValidationIssue describes a schema, glob, size, or security defect on a memory card.
type ValidationIssue struct {
	RuleID  string `json:"rule_id"`
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// ForPathsResult holds path-matched cards capped by a deterministic token budget.
type ForPathsResult struct {
	Targets         []string `json:"targets"`
	Cards           []Card   `json:"cards"`
	OmittedCount    int      `json:"omitted_count"`
	EstimatedTokens int      `json:"estimated_tokens"`
	MaxTokens       int      `json:"max_tokens"`
}

// ProposeRequest defines parameters for creating a new shared memory card.
type ProposeRequest struct {
	ID       string
	Title    string
	Kind     string
	Paths    []string
	Evidence string
	Body     string
	Force    bool
}

// SyncResult reports files updated by `slophound memory sync`.
type SyncResult struct {
	UpdatedFiles    []string `json:"updated_files"`
	SkippedFiles    []string `json:"skipped_files,omitempty"`
	TotalCards      int      `json:"total_cards"`
	GlobalCards     int      `json:"global_cards"`
	EstimatedTokens int      `json:"estimated_tokens"`
}

// KindOrder returns the canonical deterministic sort rank for a memory card kind.
func KindOrder(kind string) int {
	switch kind {
	case KindInvariant:
		return 0
	case KindDecision:
		return 1
	case KindGotcha:
		return 2
	case KindNegativeResult:
		return 3
	default:
		return 99
	}
}

// IsValidKind reports whether kind is one of the 4 supported memory card kinds.
func IsValidKind(kind string) bool {
	switch kind {
	case KindInvariant, KindDecision, KindGotcha, KindNegativeResult:
		return true
	default:
		return false
	}
}

// EstimateTokens estimates token count deterministically at ~4 characters per token.
func EstimateTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	return (len(s) + 3) / 4
}

// EstimateCardTokens estimates the rendered token footprint of a memory card.
func EstimateCardTokens(c Card) int {
	base := c.ID + "\n" + c.Title + "\n" + c.Kind + "\n" + strings.Join(c.Paths, ",") + "\n" + c.Evidence + "\n" + c.Body
	return EstimateTokens(base)
}

// IsGlobalGlob reports whether a normalized path glob is repo-wide rather than path-scoped.
func IsGlobalGlob(glob string) bool {
	g := strings.TrimSpace(glob)
	g = strings.TrimPrefix(g, "./")
	switch g {
	case "**", "**/*", "*":
		return true
	default:
		return false
	}
}
