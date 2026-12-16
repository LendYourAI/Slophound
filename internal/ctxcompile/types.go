package ctxcompile

import (
	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/memory"
)

const (
	// DefaultMaxTokens is the default output budget for `slophound context` compiler mode.
	DefaultMaxTokens = 3000

	SectionContextPack       = "context_pack"
	SectionMemoryCard        = "memory_card"
	SectionDecision          = "decision"
	SectionRepoMap           = "repo_map"
	SectionTaskContract      = "task_contract"
	SectionNegativeResult    = "negative_result"
	SectionCheckpoint        = "checkpoint"
	SectionSubmissionSummary = "submission_summary"
)

// SectionOrder defines the canonical static-prefix -> dynamic-suffix prompt-cache order.
var SectionOrder = []string{
	SectionContextPack,
	SectionMemoryCard,
	SectionDecision,
	SectionRepoMap,
	SectionTaskContract,
	SectionNegativeResult,
	SectionCheckpoint,
}

// Section represents one canonical block in compiled prompt-cache-ordered context.
type Section struct {
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Tokens    int    `json:"tokens"`
	Truncated bool   `json:"truncated,omitempty"`
}

// TaskContractInfo describes the structured task contract for section 5.
type TaskContractInfo struct {
	ID                  string   `json:"id,omitempty"`
	Title               string   `json:"title,omitempty"`
	Objective           string   `json:"objective,omitempty"`
	AcceptanceCriteria  []string `json:"acceptance_criteria,omitempty"`
	AllowedPaths        []string `json:"allowed_paths,omitempty"`
	VerificationCommand string   `json:"verification_command,omitempty"`
}

// ExternalDecision represents an active D-NN decision supplied externally or discovered locally.
type ExternalDecision struct {
	ID      string   `json:"id"`
	Title   string   `json:"title,omitempty"`
	Summary string   `json:"summary"`
	Paths   []string `json:"paths,omitempty"`
}

// ExternalNote represents a dynamic suffix or prior failed-attempt note.
type ExternalNote struct {
	ID        string   `json:"id,omitempty"`
	Title     string   `json:"title,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Content   string   `json:"content"`
	Paths     []string `json:"paths,omitempty"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

// CompileOptions configures deterministic context compilation.
type CompileOptions struct {
	RepoDir             string
	Paths               []string
	TaskRef             string
	MaxTokens           int
	BaseCommit          string
	Runner              board.Runner
	ContextPacks        []string
	ExternalMemoryCards []memory.Card
	ExternalDecisions   []ExternalDecision
	TaskContract        *TaskContractInfo
	NegativeResults     []ExternalNote
	Checkpoints         []ExternalNote
	SubmissionSummaries []ExternalNote
}

// FileSummary holds structural declarations and local import edges extracted from a source file.
type FileSummary struct {
	Path         string   `json:"path"`
	Language     string   `json:"language"`
	Imports      []string `json:"imports,omitempty"`
	LocalImports []string `json:"local_imports,omitempty"`
	Declarations []string `json:"declarations,omitempty"`
	LineCount    int      `json:"line_count"`
}

// CompiledContext is the deterministic prompt-cache-ordered output of Compile.
type CompiledContext struct {
	Commit          string    `json:"commit,omitempty"`
	TargetPaths     []string  `json:"target_paths,omitempty"`
	RepoMapFiles    []string  `json:"repo_map_files,omitempty"`
	Sections        []Section `json:"sections"`
	MaxTokens       int       `json:"max_tokens"`
	EstimatedTokens int       `json:"estimated_tokens"`
	OmittedCards    int       `json:"omitted_cards,omitempty"`
	StaleCards      int       `json:"stale_cards,omitempty"`
	Truncated       bool      `json:"truncated,omitempty"`
}

// EstimateTokens estimates token count deterministically at ~4 characters per token.
func EstimateTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	return (len(s) + 3) / 4
}
