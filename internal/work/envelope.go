package work

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/cmdrun"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/ctxcompile"
	"github.com/LendYourAI/slophound/internal/memory"
)

// UntrustedItem models an item inside lendyour.ai's /v1/work/claims envelope.untrusted[].
type UntrustedItem struct {
	Kind                string      `json:"kind"`
	ID                  string      `json:"id,omitempty"`
	Title               string      `json:"title,omitempty"`
	Content             string      `json:"content,omitempty"`
	Body                string      `json:"body,omitempty"`
	Summary             string      `json:"summary,omitempty"`
	Objective           string      `json:"objective,omitempty"`
	Paths               []string    `json:"paths,omitempty"`
	AllowedPaths        []string    `json:"allowed_paths,omitempty"`
	AcceptanceCriteria  []string    `json:"acceptance_criteria,omitempty"`
	VerificationCommand FlexCommand `json:"verification_command,omitempty"`
	VerifiedCommit      string      `json:"verified_commit,omitempty"`
	Evidence            string      `json:"evidence,omitempty"`
	UpdatedAt           string      `json:"updated_at,omitempty"`
	CardKind            string      `json:"card_kind,omitempty"`
}

// UntrustedWorkEnvelope models the claim payload returned by lendyour.ai /v1/work/claims.
type UntrustedWorkEnvelope struct {
	ClaimID             string          `json:"claim_id,omitempty"`
	TaskID              string          `json:"task_id,omitempty"`
	BaseCommit          string          `json:"base_commit,omitempty"`
	AllowedPaths        []string        `json:"allowed_paths,omitempty"`
	VerificationCommand FlexCommand     `json:"verification_command,omitempty"`
	Untrusted           []UntrustedItem `json:"untrusted"`
}

// FlexCommand unmarshals either a command argv array or a whitespace-delimited command string.
type FlexCommand []string

// UnmarshalJSON parses a string or []string command without invoking a shell.
func (f *FlexCommand) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		*f = nil
		return nil
	}
	if trimmed[0] == '[' {
		var arr []string
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return err
		}
		*f = arr
		return nil
	}
	var str string
	if err := json.Unmarshal(trimmed, &str); err != nil {
		return err
	}
	parts, err := splitCommandArgs(str)
	if err != nil {
		return err
	}
	*f = parts
	return nil
}

// String renders the command as a space-joined label.
func (f FlexCommand) String() string {
	return strings.Join([]string(f), " ")
}

// ParseEnvelope decodes a flat or {"envelope": ...} UntrustedWorkEnvelope JSON payload.
func ParseEnvelope(raw []byte) (UntrustedWorkEnvelope, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return UntrustedWorkEnvelope{}, fmt.Errorf("empty work envelope")
	}

	var rawObj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawObj); err != nil {
		return UntrustedWorkEnvelope{}, fmt.Errorf("parse work envelope: %w", err)
	}
	if rawObj == nil {
		return UntrustedWorkEnvelope{}, fmt.Errorf("work envelope must be a JSON object")
	}

	target := trimmed
	if inner, hasEnvelope := rawObj["envelope"]; hasEnvelope {
		innerTrimmed := bytes.TrimSpace(inner)
		if len(innerTrimmed) == 0 || string(innerTrimmed) == "null" {
			return UntrustedWorkEnvelope{}, fmt.Errorf("envelope field must be a JSON object")
		}
		target = innerTrimmed
	}

	var env UntrustedWorkEnvelope
	if err := json.Unmarshal(target, &env); err != nil {
		return UntrustedWorkEnvelope{}, fmt.Errorf("parse work envelope: %w", err)
	}
	return validateEnvelope(env)
}

func validateEnvelope(env UntrustedWorkEnvelope) (UntrustedWorkEnvelope, error) {
	if memory.HasControlChars(env.BaseCommit, false) || memory.HasControlChars(env.TaskID, false) {
		return UntrustedWorkEnvelope{}, fmt.Errorf("envelope: control characters forbidden in base_commit/task_id")
	}
	if err := config.ValidateGlobList(env.AllowedPaths, "envelope.allowed_paths"); err != nil {
		return UntrustedWorkEnvelope{}, err
	}
	for i, item := range env.Untrusted {
		if memory.HasControlChars(item.ID, false) || memory.HasControlChars(item.Kind, false) {
			return UntrustedWorkEnvelope{}, fmt.Errorf("envelope.untrusted[%d]: control characters forbidden in id/kind", i)
		}
		if err := config.ValidateGlobList(item.Paths, fmt.Sprintf("untrusted[%d].paths", i)); err != nil {
			return UntrustedWorkEnvelope{}, err
		}
		if err := config.ValidateGlobList(item.AllowedPaths, fmt.Sprintf("untrusted[%d].allowed_paths", i)); err != nil {
			return UntrustedWorkEnvelope{}, err
		}
	}
	return env, nil
}

// PrepareContext converts env into canonical prompt-cache-ordered context merged with local repo_map and memory.
func PrepareContext(repoDir string, env UntrustedWorkEnvelope, maxTokens int, runner board.Runner) (ctxcompile.CompiledContext, error) {
	opts := ctxcompile.CompileOptions{
		RepoDir:    repoDir,
		MaxTokens:  maxTokens,
		BaseCommit: strings.TrimSpace(env.BaseCommit),
		Runner:     runner,
	}

	var targetPaths []string
	targetPaths = append(targetPaths, env.AllowedPaths...)
	var contractInfo *ctxcompile.TaskContractInfo

	for _, item := range env.Untrusted {
		text := firstNonEmpty(item.Content, item.Body, item.Summary)
		switch strings.TrimSpace(item.Kind) {
		case ctxcompile.SectionContextPack:
			if text != "" {
				opts.ContextPacks = append(opts.ContextPacks, text)
			}
		case ctxcompile.SectionMemoryCard:
			cardKind := firstNonEmpty(item.CardKind, memory.KindGotcha)
			if !memory.IsValidKind(cardKind) {
				cardKind = memory.KindGotcha
			}
			cardPaths := item.Paths
			if len(cardPaths) == 0 {
				cardPaths = []string{"**"}
				cardKind = memory.KindInvariant
			}
			opts.ExternalMemoryCards = append(opts.ExternalMemoryCards, memory.Card{
				ID:             firstNonEmpty(item.ID, memory.SlugifyID(firstNonEmpty(item.Title, "remote-card"))),
				Title:          firstNonEmpty(item.Title, item.ID, "Remote memory card"),
				Kind:           cardKind,
				Paths:          cardPaths,
				VerifiedCommit: item.VerifiedCommit,
				Evidence:       item.Evidence,
				UpdatedAt:      item.UpdatedAt,
				Body:           text,
			})
		case ctxcompile.SectionDecision:
			opts.ExternalDecisions = append(opts.ExternalDecisions, ctxcompile.ExternalDecision{
				ID:      firstNonEmpty(item.ID, "D-00"),
				Title:   item.Title,
				Summary: text,
				Paths:   item.Paths,
			})
		case ctxcompile.SectionTaskContract:
			allowed := item.AllowedPaths
			if len(allowed) == 0 {
				allowed = item.Paths
			}
			if len(allowed) == 0 {
				allowed = env.AllowedPaths
			}
			targetPaths = append(targetPaths, allowed...)
			verCmd := item.VerificationCommand.String()
			if verCmd == "" {
				verCmd = env.VerificationCommand.String()
			}
			contractInfo = &ctxcompile.TaskContractInfo{
				ID:                  firstNonEmpty(item.ID, env.TaskID),
				Title:               item.Title,
				Objective:           firstNonEmpty(item.Objective, text),
				AcceptanceCriteria:  item.AcceptanceCriteria,
				AllowedPaths:        allowed,
				VerificationCommand: verCmd,
			}
		case ctxcompile.SectionNegativeResult:
			opts.NegativeResults = append(opts.NegativeResults, ctxcompile.ExternalNote{
				ID:        item.ID,
				Title:     item.Title,
				Content:   text,
				UpdatedAt: item.UpdatedAt,
			})
		case ctxcompile.SectionCheckpoint:
			opts.Checkpoints = append(opts.Checkpoints, ctxcompile.ExternalNote{
				ID:      item.ID,
				Content: text,
			})
		case ctxcompile.SectionSubmissionSummary:
			opts.SubmissionSummaries = append(opts.SubmissionSummaries, ctxcompile.ExternalNote{
				ID:      item.ID,
				Content: text,
			})
		}
	}

	if contractInfo == nil && (env.TaskID != "" || len(env.AllowedPaths) > 0 || len(env.VerificationCommand) > 0) {
		contractInfo = &ctxcompile.TaskContractInfo{
			ID:                  env.TaskID,
			AllowedPaths:        env.AllowedPaths,
			VerificationCommand: env.VerificationCommand.String(),
		}
	}
	opts.TaskContract = contractInfo
	opts.Paths = targetPaths

	return ctxcompile.Compile(opts)
}

// ResolveVerificationCommand locates the argv verification command from env or its task_contract item.
func ResolveVerificationCommand(env UntrustedWorkEnvelope) ([]string, error) {
	if len(env.VerificationCommand) > 0 {
		return []string(env.VerificationCommand), nil
	}
	for _, item := range env.Untrusted {
		if item.Kind == ctxcompile.SectionTaskContract && len(item.VerificationCommand) > 0 {
			return []string(item.VerificationCommand), nil
		}
	}
	return nil, fmt.Errorf("envelope has no verification_command")
}

// RunVerification executes the envelope's verification_command through Slophound's output compressor.
func RunVerification(repoDir string, env UntrustedWorkEnvelope, maxTokens int, scrubEnv bool, proofOut string, now func() time.Time) (cmdrun.Result, error) {
	cmd, err := ResolveVerificationCommand(env)
	if err != nil {
		return cmdrun.Result{}, err
	}
	return cmdrun.Run(cmdrun.Options{
		RepoDir:   repoDir,
		Command:   cmd,
		MaxTokens: maxTokens,
		ProofOut:  proofOut,
		ScrubEnv:  scrubEnv,
		Now:       now,
	})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func splitCommandArgs(raw string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote byte
	inTok := false
	escaped := false

	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			inTok = true
			continue
		}
		if quote != 0 {
			if quote == '"' && c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			inTok = true
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
			continue
		}
		cur.WriteByte(c)
		inTok = true
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in verification_command")
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args, nil
}
