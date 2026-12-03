package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

// Manifest represents a declarative plan-manifest.v1.json task DAG document.
type Manifest struct {
	PlanVersion int     `json:"plan_version"`
	PlanTitle   string  `json:"plan_title"`
	SourcePlan  string  `json:"source_plan,omitempty"`
	Slices      []Slice `json:"slices"`
}

// Slice describes one vertical implementation unit inside a Manifest.
type Slice struct {
	ID                 string   `json:"id"`
	Title              string   `json:"title"`
	Type               string   `json:"type"`
	WorkCategory       string   `json:"work_category,omitempty"`
	Wave               *int     `json:"wave,omitempty"`
	Objective          string   `json:"objective"`
	ExpectedOutcome    string   `json:"expected_outcome"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	Invariants         []string `json:"invariants"`
	AllowedPaths       []string `json:"allowed_paths"`
	RequiredChecks     []string `json:"required_checks,omitempty"`
	Dependencies       []string `json:"dependencies,omitempty"`
	EstimatedFiles     int      `json:"estimated_files,omitempty"`
	EstimatedLOC       int      `json:"estimated_loc,omitempty"`
	Notes              string   `json:"notes,omitempty"`
}

// Finding reports a validation error or Goldilocks/parallelism diagnostic.
type Finding struct {
	Severity string `json:"severity"` // error or warning
	Code     string `json:"code"`
	SliceID  string `json:"slice_id,omitempty"`
	OtherID  string `json:"other_id,omitempty"`
	Message  string `json:"message"`
	Hint     string `json:"hint,omitempty"`
}

// WaveInfo groups slices scheduled into the same topological wave.
type WaveInfo struct {
	Wave     int      `json:"wave"`
	SliceIDs []string `json:"slice_ids"`
}

// CheckReport captures deterministic DAG validation, wave schedule, and diagnostics.
type CheckReport struct {
	OK               bool           `json:"ok"`
	PlanTitle        string         `json:"plan_title"`
	SourcePlan       string         `json:"source_plan,omitempty"`
	TotalSlices      int            `json:"total_slices"`
	WaveCount        int            `json:"wave_count"`
	MaxWidth         int            `json:"max_width"`
	Waves            []WaveInfo     `json:"waves"`
	TopologicalOrder []string       `json:"topological_order"`
	WaveBySlice      map[string]int `json:"wave_by_slice,omitempty"`
	Errors           []Finding      `json:"errors"`
	Warnings         []Finding      `json:"warnings"`
}

// ApplyOptions configures GitHub issue creation for `slophound plan apply`.
type ApplyOptions struct {
	Deps    board.Deps
	Repo    string
	RepoDir string
	DryRun  bool
	Local   bool
	OutMap  string
}

// ApplyItem records the created or simulated GitHub issue for one slice.
type ApplyItem struct {
	SliceID     string   `json:"slice_id"`
	Wave        int      `json:"wave"`
	IssueNumber int      `json:"issue_number"`
	Title       string   `json:"title"`
	Label       string   `json:"label"`
	Deps        []string `json:"dependencies,omitempty"`
	URL         string   `json:"url,omitempty"`
}

// ApplyResult summarizes all slices processed by `slophound plan apply`.
type ApplyResult struct {
	DryRun    bool           `json:"dry_run"`
	Repo      string         `json:"repo"`
	PlanTitle string         `json:"plan_title"`
	IDToIssue map[string]int `json:"id_to_issue"`
	Items     []ApplyItem    `json:"items"`
}

// Deps bundles dependencies for `slophound plan` CLI commands.
type Deps struct {
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Runner  board.Runner
	WorkDir string
	Now     func() time.Time
}

var (
	sliceIDRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	extIssueRe   = regexp.MustCompile(`^#[1-9][0-9]*$`)
	allowedTypes = map[string]bool{
		"feat":     true,
		"fix":      true,
		"refactor": true,
		"docs":     true,
		"test":     true,
	}
)

// LoadManifest reads and strictly JSON-decodes a plan-manifest.v1 file (or '-' for stdin).
func LoadManifest(path string, stdin io.Reader) (Manifest, error) {
	var raw []byte
	var err error
	if strings.TrimSpace(path) == "-" {
		if stdin == nil {
			stdin = strings.NewReader("")
		}
		raw, err = io.ReadAll(stdin)
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest %q: %w", path, err)
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(raw)) == 0 {
		return Manifest{}, fmt.Errorf("manifest %q is empty", path)
	}

	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest JSON: %w", err)
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return Manifest{}, fmt.Errorf("manifest JSON contains trailing tokens")
	}
	return m, nil
}

// SliceContractMap converts a Slice into a normalized map compatible with contract.ValidateContract.
func SliceContractMap(s Slice) map[string]any {
	ac := make([]any, 0, len(s.AcceptanceCriteria))
	for _, item := range s.AcceptanceCriteria {
		ac = append(ac, item)
	}
	inv := make([]any, 0, len(s.Invariants))
	for _, item := range s.Invariants {
		inv = append(inv, item)
	}
	ap := make([]any, 0, len(s.AllowedPaths))
	for _, item := range s.AllowedPaths {
		ap = append(ap, item)
	}
	rc := make([]any, 0, len(s.RequiredChecks))
	for _, item := range s.RequiredChecks {
		rc = append(rc, item)
	}
	deps := make([]any, 0, len(s.Dependencies))
	for _, d := range s.Dependencies {
		deps = append(deps, d)
	}
	wc := strings.TrimSpace(s.WorkCategory)
	if wc == "" {
		wc = "general"
	}
	return map[string]any{
		"id":                  s.ID,
		"title":               s.Title,
		"objective":           s.Objective,
		"expected_outcome":    s.ExpectedOutcome,
		"acceptance_criteria": ac,
		"invariants":          inv,
		"allowed_paths":       ap,
		"required_checks":     rc,
		"work_category":       wc,
		"task_dependencies":   deps,
		"revision":            1,
	}
}
