package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/prmeta"
)

// BoardItemView represents one task-board item with optional wave and lease countdown metadata.
type BoardItemView struct {
	Number       int      `json:"number"`
	SliceID      string   `json:"slice_id,omitempty"`
	Wave         int      `json:"wave,omitempty"`
	Status       string   `json:"status"`
	Assignees    []string `json:"assignees"`
	Branch       string   `json:"branch,omitempty"`
	Title        string   `json:"title"`
	TTLRemaining string   `json:"ttl_remaining,omitempty"`
	Expired      bool     `json:"expired"`
	DependsOn    []int    `json:"depends_on,omitempty"`
}

// BoardCounts aggregates counts by task-board lane.
type BoardCounts struct {
	Ready       int `json:"ready"`
	InProgress  int `json:"in_progress"`
	PausedQuota int `json:"paused_quota"`
	Blocked     int `json:"blocked"`
	NeedsReview int `json:"needs_review"`
}

// WorktreeView represents an active git worktree or .slophound/worktrees entry.
type WorktreeView struct {
	Path            string `json:"path"`
	Branch          string `json:"branch,omitempty"`
	Head            string `json:"head,omitempty"`
	Detached        bool   `json:"detached,omitempty"`
	Prunable        bool   `json:"prunable,omitempty"`
	InSlophoundDir  bool   `json:"in_slophound_dir"`
}

// BoardResponse is returned by GET /api/board.
type BoardResponse struct {
	Mode      string          `json:"mode"`
	Repo      string          `json:"repo,omitempty"`
	Now       string          `json:"now"`
	Counts    BoardCounts     `json:"counts"`
	Items     []BoardItemView `json:"items"`
	Worktrees []WorktreeView  `json:"worktrees"`
	Notice    string          `json:"notice,omitempty"`
}

// ReviewPRView combines open PR metadata with bounded review-gate telemetry.
type ReviewPRView struct {
	Number               int      `json:"number"`
	Title                string   `json:"title"`
	Author               string   `json:"author"`
	HeadRefName          string   `json:"head_ref_name"`
	HeadRefOid           string   `json:"head_ref_oid,omitempty"`
	CheckedHead          string   `json:"checked_head,omitempty"`
	Status               string   `json:"status"`
	GateStatus           string   `json:"gate_status,omitempty"`
	Verdict              string   `json:"verdict,omitempty"`
	Rounds               int      `json:"rounds"`
	RequestChangesRounds int      `json:"request_changes_rounds"`
	MaxRounds            int      `json:"max_rounds"`
	Defects              int      `json:"defects"`
	NITs                 int      `json:"nits"`
	IsDraft              bool     `json:"is_draft"`
	URL                  string   `json:"url,omitempty"`
	Labels               []string `json:"labels,omitempty"`
	Errors               []string `json:"errors,omitempty"`
}

// ReviewsResponse is returned by GET /api/reviews.
type ReviewsResponse struct {
	Online       bool           `json:"online"`
	Repo         string         `json:"repo,omitempty"`
	PullRequests []ReviewPRView `json:"pull_requests"`
	Notice       string         `json:"notice,omitempty"`
}

func (s *appServer) handleBoard(w http.ResponseWriter, r *http.Request) {
	nowTime := s.now().UTC()
	deps := s.boardDeps(bytes.NewBuffer(nil), bytes.NewBuffer(nil))

	cfg, err := config.Load(s.repoDir)
	if err != nil {
		cfg = config.Default()
	}

	localBoard, hasLocal, localErr := board.LoadLocalBoard(s.repoDir)
	ghOnline := cfg.BoardMode != config.BoardModeLocal && board.IsGHOnline(deps)

	resp := BoardResponse{
		Mode:      "offline",
		Now:       nowTime.Format(time.RFC3339),
		Items:     []BoardItemView{},
		Worktrees: listWorktreesForUI(deps, s.repoDir),
	}

	if localErr != nil {
		resp.Notice = fmt.Sprintf("local board error: %v", localErr)
	}

	var statusRep board.StatusReport
	loadedStatus := false

	if ghOnline && cfg.BoardMode != config.BoardModeLocal {
		if rep, sErr := runBoardStatus(deps, false); sErr == nil {
			statusRep = rep
			resp.Mode = "github"
			resp.Repo = rep.Repo
			loadedStatus = true
		}
	}

	if !loadedStatus && hasLocal {
		if rep, sErr := runBoardStatus(deps, true); sErr == nil {
			statusRep = rep
			resp.Mode = "local"
			resp.Repo = rep.Repo
			loadedStatus = true
		}
	}

	if loadedStatus {
		localMeta := make(map[int]board.LocalBoardItem)
		if hasLocal {
			for _, it := range localBoard.Items {
				localMeta[it.Number] = it
			}
		}
		for _, iss := range statusRep.Issues {
			view := BoardItemView{
				Number:       iss.Number,
				Status:       iss.Status,
				Assignees:    iss.Assignees,
				Branch:       iss.Branch,
				Title:        iss.Title,
				TTLRemaining: iss.TTLRemaining,
				Expired:      iss.Expired,
			}
			if view.Assignees == nil {
				view.Assignees = []string{}
			}
			if lm, ok := localMeta[iss.Number]; ok {
				view.Wave = lm.Wave
				view.SliceID = lm.SliceID
				view.DependsOn = lm.DependsOn
			}
			incrementBoardCounts(&resp.Counts, iss.Status)
			resp.Items = append(resp.Items, view)
		}
	} else if resp.Notice == "" {
		resp.Notice = "Offline mode: gh CLI is not authenticated (or no GitHub remote) and no .slophound/board.json exists."
	}

	writeJSON(w, r, http.StatusOK, resp)
}

func (s *appServer) handleReviews(w http.ResponseWriter, r *http.Request) {
	deps := s.boardDeps(bytes.NewBuffer(nil), bytes.NewBuffer(nil))
	resp := ReviewsResponse{
		Online:       false,
		PullRequests: []ReviewPRView{},
	}

	if !board.IsGHOnline(deps) {
		resp.Notice = "GitHub reviews unavailable offline (gh CLI unauthenticated or missing)."
		writeJSON(w, r, http.StatusOK, resp)
		return
	}

	repo, err := board.ResolveRepo(deps, "")
	if err != nil {
		resp.Notice = fmt.Sprintf("GitHub repository remote not resolved (%v).", err)
		writeJSON(w, r, http.StatusOK, resp)
		return
	}

	resp.Online = true
	resp.Repo = repo

	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"pr", "list",
		"--repo", repo,
		"--state", "open",
		"--limit", "20",
		"--json", "number,title,author,headRefName,headRefOid,labels,isDraft,url",
	)
	if err != nil {
		resp.Online = false
		resp.Notice = fmt.Sprintf("Failed to query open PRs: %s", strings.TrimSpace(string(errOut)))
		writeJSON(w, r, http.StatusOK, resp)
		return
	}

	var rawPRs []struct {
		Number      int           `json:"number"`
		Title       string        `json:"title"`
		Author      board.User    `json:"author"`
		HeadRefName string        `json:"headRefName"`
		HeadRefOid  string        `json:"headRefOid"`
		Labels      []board.Label `json:"labels"`
		IsDraft     bool          `json:"isDraft"`
		URL         string        `json:"url"`
	}
	if len(bytes.TrimSpace(out)) > 0 {
		if uErr := json.Unmarshal(out, &rawPRs); uErr != nil {
			resp.Notice = fmt.Sprintf("Failed to parse open PR list: %v", uErr)
			writeJSON(w, r, http.StatusOK, resp)
			return
		}
	}

	for _, pr := range rawPRs {
		labels := make([]string, 0, len(pr.Labels))
		prStatus := "open"
		for _, l := range pr.Labels {
			if l.Name != "" {
				labels = append(labels, l.Name)
				if strings.HasPrefix(l.Name, "status:") {
					prStatus = l.Name
				}
			}
		}
		view := ReviewPRView{
			Number:      pr.Number,
			Title:       pr.Title,
			Author:      pr.Author.Login,
			HeadRefName: pr.HeadRefName,
			HeadRefOid:  pr.HeadRefOid,
			Status:      prStatus,
			MaxRounds:   3,
			IsDraft:     pr.IsDraft,
			URL:         pr.URL,
			Labels:      labels,
		}
		if gate, ok := evaluatePRGateJSON(s.boardDeps(nil, nil), repo, pr.Number); ok {
			view.GateStatus = gate.Status
			view.Verdict = gate.Verdict
			view.Rounds = gate.Rounds
			view.RequestChangesRounds = gate.RequestChangesRounds
			view.MaxRounds = gate.MaxRounds
			view.Defects = gate.Defects
			view.NITs = gate.NITs
			view.CheckedHead = gate.CheckedHead
			if gate.HeadRefOid != "" {
				view.HeadRefOid = gate.HeadRefOid
			}
			view.Errors = gate.Errors
		}
		resp.PullRequests = append(resp.PullRequests, view)
	}

	writeJSON(w, r, http.StatusOK, resp)
}

func (s *appServer) boardDeps(stdout, stderr *bytes.Buffer) board.Deps {
	if stdout == nil {
		stdout = bytes.NewBuffer(nil)
	}
	if stderr == nil {
		stderr = bytes.NewBuffer(nil)
	}
	return board.Deps{
		Runner:  s.runner,
		Stdout:  stdout,
		Stderr:  stderr,
		WorkDir: s.repoDir,
		Now:     s.now,
	}
}

func runBoardStatus(deps board.Deps, forceLocal bool) (board.StatusReport, error) {
	var out, errBuf bytes.Buffer
	d := deps
	d.Stdout = &out
	d.Stderr = &errBuf
	args := []string{"--format", "json"}
	if forceLocal {
		args = append(args, "--local")
	}
	if code := board.RunStatus(args, d); code != 0 {
		return board.StatusReport{}, fmt.Errorf("status exited %d: %s", code, strings.TrimSpace(errBuf.String()))
	}
	var rep board.StatusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		return board.StatusReport{}, err
	}
	return rep, nil
}

func evaluatePRGateJSON(deps board.Deps, repo string, prNum int) (prmeta.GateReport, bool) {
	var out, errBuf bytes.Buffer
	deps.Stdout = &out
	deps.Stderr = &errBuf
	_ = prmeta.RunReviewGate([]string{strconv.Itoa(prNum), "--repo", repo, "--format", "json"}, deps)
	if len(bytes.TrimSpace(out.Bytes())) == 0 {
		return prmeta.GateReport{}, false
	}
	var rep prmeta.GateReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		return prmeta.GateReport{}, false
	}
	return rep, true
}

func incrementBoardCounts(c *BoardCounts, status string) {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(status)), "status:")
	switch s {
	case "ready":
		c.Ready++
	case "in-progress":
		c.InProgress++
	case "paused-quota":
		c.PausedQuota++
	case "blocked", "blocked-human":
		c.Blocked++
	case "needs-review", "changes-requested", "approved":
		c.NeedsReview++
	}
}

func listWorktreesForUI(deps board.Deps, repoDir string) []WorktreeView {
	out := make([]WorktreeView, 0)
	seen := make(map[string]bool)

	wtDir := filepath.Join(repoDir, ".slophound", "worktrees")
	slopPrefix := filepath.ToSlash(filepath.Clean(wtDir))

	if entries, err := board.ListWorktrees(deps); err == nil {
		for _, wt := range entries {
			norm := filepath.ToSlash(filepath.Clean(wt.Path))
			seen[strings.ToLower(norm)] = true
			out = append(out, WorktreeView{
				Path:           norm,
				Branch:         strings.TrimPrefix(wt.Branch, "refs/heads/"),
				Head:           wt.Head,
				Detached:       wt.Detached,
				Prunable:       wt.Prunable,
				InSlophoundDir: strings.HasPrefix(strings.ToLower(norm), strings.ToLower(slopPrefix)+"/"),
			})
		}
	}

	if info, err := os.Lstat(wtDir); err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
		if dirEntries, rdErr := os.ReadDir(wtDir); rdErr == nil {
			for _, de := range dirEntries {
				if !de.IsDir() {
					continue
				}
				full := filepath.ToSlash(filepath.Clean(filepath.Join(wtDir, de.Name())))
				if seen[strings.ToLower(full)] {
					continue
				}
				out = append(out, WorktreeView{
					Path:           full,
					InSlophoundDir: true,
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out
}
