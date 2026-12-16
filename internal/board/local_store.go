package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/fspath"
)

const (
	// LocalBoardVersion is the schema version for .slophound/board.json.
	LocalBoardVersion = 1
	// LocalBoardRelPath is the repository-relative path of the local task board store.
	LocalBoardRelPath = config.LocalBoardRelPath

	LocalStatusReady       = "ready"
	LocalStatusInProgress  = "in-progress"
	LocalStatusPausedQuota = "paused-quota"
	LocalStatusNeedsReview = "needs-review"
	LocalStatusDone        = "done"
	LocalStatusBlocked     = "blocked"
)

// LocalBoard stores task-board items in .slophound/board.json for zero-daemon offline work.
type LocalBoard struct {
	Version   int              `json:"version"`
	Repo      string           `json:"repo,omitempty"`
	PlanTitle string           `json:"plan_title,omitempty"`
	NextID    int              `json:"next_id"`
	UpdatedAt string           `json:"updated_at,omitempty"`
	Items     []LocalBoardItem `json:"items"`
}

// LocalBoardItem represents a single task slice/issue in the local board.
type LocalBoardItem struct {
	Number         int            `json:"number"`
	SliceID        string         `json:"slice_id,omitempty"`
	Wave           int            `json:"wave,omitempty"`
	Title          string         `json:"title"`
	Status         string         `json:"status"`
	Labels         []string       `json:"labels,omitempty"`
	Assignee       string         `json:"assignee,omitempty"`
	ClaimedAt      string         `json:"claimed_at,omitempty"`
	LeaseExpiresAt string         `json:"lease_expires_at,omitempty"`
	PausedUntil    string         `json:"paused_until,omitempty"`
	LastHeartbeat  string         `json:"last_heartbeat,omitempty"`
	Branch         string         `json:"branch,omitempty"`
	DependsOn      []int          `json:"depends_on,omitempty"`
	Body           string         `json:"body,omitempty"`
	Contract       *LocalContract `json:"contract,omitempty"`
	WIPCheckpoint  *WIPCheckpoint `json:"wip_checkpoint,omitempty"`
	Comments       []Comment      `json:"comments,omitempty"`
	ExportedIssue  *int           `json:"exported_issue,omitempty"`
	ExportedRepo   string         `json:"exported_repo,omitempty"`
	UpdatedAt      string         `json:"updated_at,omitempty"`
}

// LocalContract holds structured task contract metadata for local items.
type LocalContract struct {
	WorkCategory       string   `json:"work_category,omitempty"`
	Objective          string   `json:"objective,omitempty"`
	ExpectedOutcome    string   `json:"expected_outcome,omitempty"`
	AcceptanceCriteria []string `json:"acceptance_criteria,omitempty"`
	Invariants         []string `json:"invariants,omitempty"`
	AllowedPaths       []string `json:"allowed_paths,omitempty"`
	ProtectedPaths     []string `json:"protected_paths,omitempty"`
	RequiredChecks     []string `json:"required_checks,omitempty"`
}

// WIPCheckpoint stores handoff notes recorded when pausing a local item.
type WIPCheckpoint struct {
	Completed    string `json:"completed,omitempty"`
	NextStep     string `json:"next_step,omitempty"`
	Verification string `json:"verification,omitempty"`
	Branch       string `json:"branch,omitempty"`
	PR           int    `json:"pr,omitempty"`
	PausedAt     string `json:"paused_at,omitempty"`
}

// IsGHOnline reports whether `gh` is available and authenticated via `gh auth status`.
func IsGHOnline(deps Deps) bool {
	deps = deps.withDefaults()
	if _, isExec := deps.Runner.(ExecRunner); isExec {
		if _, err := exec.LookPath("gh"); err != nil {
			return false
		}
	}
	_, _, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "auth", "status")
	return err == nil
}

// ResolveBoardMode loads .slophound.json and returns "local" or "github" for the active command.
func ResolveBoardMode(deps Deps, forceLocal bool) (string, config.Config, error) {
	deps = deps.withDefaults()
	cfg, err := config.Load(deps.WorkDir)
	if err != nil {
		return "", config.Config{}, err
	}
	mode := config.ResolveBoardMode(deps.WorkDir, cfg, forceLocal, func() bool {
		return IsGHOnline(deps)
	})
	return mode, cfg, nil
}

// NormalizeLocalStatus validates and normalizes a local item status (with or without "status:" prefix).
func NormalizeLocalStatus(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "status:")
	switch s {
	case LocalStatusReady,
		LocalStatusInProgress,
		LocalStatusPausedQuota,
		LocalStatusNeedsReview,
		LocalStatusDone,
		LocalStatusBlocked:
		return s, nil
	default:
		return "", fmt.Errorf("invalid local board status %q", raw)
	}
}

// SetStatusLabel returns labels with any existing "status:*" label replaced by "status:" + status.
func SetStatusLabel(labels []string, status string) []string {
	out := make([]string, 0, len(labels)+1)
	for _, lbl := range labels {
		trimmed := strings.TrimSpace(lbl)
		if trimmed == "" || strings.HasPrefix(trimmed, "status:") {
			continue
		}
		out = append(out, trimmed)
	}
	if status != "" {
		out = append(out, "status:"+status)
	}
	return out
}

// LoadLocalBoard reads <repoDir>/.slophound/board.json with symlink confinement.
// Returns (zero, false, nil) when the file or .slophound directory does not exist.
func LoadLocalBoard(repoDir string) (LocalBoard, bool, error) {
	_, filePath, err := resolveLocalBoardPaths(repoDir, false)
	if err != nil {
		if os.IsNotExist(err) {
			return LocalBoard{}, false, nil
		}
		return LocalBoard{}, false, err
	}
	if _, statErr := os.Lstat(filePath); statErr != nil {
		if os.IsNotExist(statErr) {
			return LocalBoard{}, false, nil
		}
		return LocalBoard{}, false, statErr
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return LocalBoard{}, false, fmt.Errorf("read %s: %w", LocalBoardRelPath, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return LocalBoard{}, false, fmt.Errorf("invalid %s: empty file", LocalBoardRelPath)
	}

	var lb LocalBoard
	if err := json.Unmarshal(raw, &lb); err != nil {
		return LocalBoard{}, false, fmt.Errorf("invalid %s: %w", LocalBoardRelPath, err)
	}
	if err := normalizeAndValidateBoard(&lb); err != nil {
		return LocalBoard{}, false, err
	}
	return lb, true, nil
}

// SaveLocalBoard atomically writes lb to <repoDir>/.slophound/board.json with symlink confinement.
func SaveLocalBoard(repoDir string, lb LocalBoard) error {
	if err := normalizeAndValidateBoard(&lb); err != nil {
		return err
	}
	_, filePath, err := resolveLocalBoardPaths(repoDir, true)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(lb, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", LocalBoardRelPath, err)
	}
	data = append(data, '\n')
	return contract.WriteFileAtomic(filePath, data, 0o644)
}

func normalizeAndValidateBoard(lb *LocalBoard) error {
	if lb.Version == 0 {
		lb.Version = LocalBoardVersion
	}
	if lb.Items == nil {
		lb.Items = []LocalBoardItem{}
	}
	maxNum := 0
	seen := make(map[int]bool, len(lb.Items))
	for i := range lb.Items {
		it := &lb.Items[i]
		if it.Number <= 0 {
			return fmt.Errorf("%s: item[%d] has invalid number %d", LocalBoardRelPath, i, it.Number)
		}
		if seen[it.Number] {
			return fmt.Errorf("%s: duplicate item number #%d", LocalBoardRelPath, it.Number)
		}
		seen[it.Number] = true
		if it.Number > maxNum {
			maxNum = it.Number
		}
		st, err := NormalizeLocalStatus(it.Status)
		if err != nil {
			return fmt.Errorf("%s (#%d): %w", LocalBoardRelPath, it.Number, err)
		}
		it.Status = st
		it.Labels = SetStatusLabel(it.Labels, st)
		if it.Contract != nil {
			if err := config.ValidateGlobList(it.Contract.AllowedPaths, "allowed_paths"); err != nil {
				return err
			}
			if err := config.ValidateGlobList(it.Contract.ProtectedPaths, "protected_paths"); err != nil {
				return err
			}
		}
	}
	if lb.NextID <= maxNum {
		lb.NextID = maxNum + 1
	}
	if lb.NextID <= 0 {
		lb.NextID = 1
	}
	return nil
}

// FindItem returns the index and pointer for item #num, or (-1, nil) when absent.
func (b *LocalBoard) FindItem(num int) (int, *LocalBoardItem) {
	for i := range b.Items {
		if b.Items[i].Number == num {
			return i, &b.Items[i]
		}
	}
	return -1, nil
}

// FindItemBySliceID returns the index and pointer for sliceID, or (-1, nil) when absent.
func (b *LocalBoard) FindItemBySliceID(sliceID string) (int, *LocalBoardItem) {
	trimmed := strings.TrimSpace(sliceID)
	if trimmed == "" {
		return -1, nil
	}
	for i := range b.Items {
		if b.Items[i].SliceID == trimmed {
			return i, &b.Items[i]
		}
	}
	return -1, nil
}

// ItemDeps returns sorted unique prerequisite numbers and whether any non-numeric dep is present.
func ItemDeps(it LocalBoardItem) ([]int, bool) {
	seen := make(map[int]bool, len(it.DependsOn))
	var deps []int
	for _, n := range it.DependsOn {
		if n > 0 && n != it.Number && !seen[n] {
			seen[n] = true
			deps = append(deps, n)
		}
	}
	bodyDeps, hasNonIssue := ParseBlockedDepRefs(it.Body, it.Title, it.Number)
	for _, n := range bodyDeps {
		if n > 0 && n != it.Number && !seen[n] {
			seen[n] = true
			deps = append(deps, n)
		}
	}
	sort.Ints(deps)
	return deps, hasNonIssue
}

func resolveLocalBoardPaths(repoDir string, createDir bool) (string, string, error) {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	rootInfo, err := os.Lstat(dir)
	if err != nil {
		return "", "", fmt.Errorf("stat repo dir %s: %w", dir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink repo directory: %s", dir)
	}
	if !rootInfo.IsDir() {
		return "", "", fmt.Errorf("repo path is not a directory: %s", dir)
	}
	rootReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo dir %s: %w", dir, err)
	}

	slopDir := filepath.Join(dir, ".slophound")
	info, err := os.Lstat(slopDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", "", fmt.Errorf("stat %s: %w", slopDir, err)
		}
		if !createDir {
			return "", "", err
		}
		if mkErr := os.MkdirAll(slopDir, 0o755); mkErr != nil {
			return "", "", fmt.Errorf("create %s: %w", slopDir, mkErr)
		}
		info, err = os.Lstat(slopDir)
		if err != nil {
			return "", "", fmt.Errorf("stat %s: %w", slopDir, err)
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink directory: %s", slopDir)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", slopDir)
	}
	slopReal, err := filepath.EvalSymlinks(slopDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve %s: %w", slopDir, err)
	}
	if !fspath.IsWithinRoot(rootReal, slopReal) {
		return "", "", fmt.Errorf("%s resolves outside repository root", slopDir)
	}

	filePath := filepath.Join(slopDir, "board.json")
	if fInfo, fErr := os.Lstat(filePath); fErr == nil {
		if fInfo.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("refusing symlink file: %s", LocalBoardRelPath)
		}
		if fInfo.IsDir() {
			return "", "", fmt.Errorf("%s is a directory", LocalBoardRelPath)
		}
		fileReal, evalErr := filepath.EvalSymlinks(filePath)
		if evalErr != nil {
			return "", "", fmt.Errorf("resolve %s: %w", LocalBoardRelPath, evalErr)
		}
		if !fspath.IsWithinRoot(rootReal, fileReal) {
			return "", "", fmt.Errorf("%s resolves outside repository root", LocalBoardRelPath)
		}
	} else if !os.IsNotExist(fErr) {
		return "", "", fmt.Errorf("stat %s: %w", LocalBoardRelPath, fErr)
	}

	return slopDir, filePath, nil
}
