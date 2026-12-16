package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ResolveRepo determines the target GitHub owner/repo from explicit input, git origin remote, or `gh repo view`.
func ResolveRepo(deps Deps, explicit string) (string, error) {
	return resolveRepo(deps.withDefaults(), explicit)
}

func resolveRepo(deps Deps, explicit string) (string, error) {
	if explicit != "" {
		return validateOwnerRepo(explicit)
	}

	if out, _, err := runGit(deps, "remote", "get-url", "origin"); err == nil {
		u := strings.TrimSpace(string(out))
		if m := githubURLRe.FindStringSubmatch(u); m != nil {
			return m[1] + "/" + m[2], nil
		}
	}

	if out, _, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner"); err == nil {
		repo := strings.TrimSpace(string(out))
		if repo != "" {
			return repo, nil
		}
	}

	return "", errors.New("unable to determine GitHub repository; pass --repo <owner/repo>")
}

func requireGH(deps Deps) error {
	if _, ok := deps.Runner.(ExecRunner); ok {
		if _, err := exec.LookPath("gh"); err != nil {
			return errors.New("gh CLI is required for task-board commands")
		}
	}
	return nil
}

func runGit(deps Deps, args ...string) ([]byte, []byte, error) {
	fullArgs := append([]string{"-C", deps.WorkDir}, args...)
	return deps.Runner.Run(deps.WorkDir, nil, "git", fullArgs...)
}

func postIssueComment(deps Deps, repo string, issueNum int, body string) error {
	_, errOut, err := deps.Runner.Run(
		deps.WorkDir,
		[]byte(body+"\n"),
		"gh", "issue", "comment", strconv.Itoa(issueNum), "--repo", repo, "--body-file", "-",
	)
	if err != nil {
		return fmt.Errorf("failed to post comment on issue #%d: %s", issueNum, errMsg(err, errOut))
	}
	return nil
}

// APIComment models a GitHub REST issue or pull-request comment.
type APIComment struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	User      User   `json:"user"`
}

// PostIssueCommentREST creates an issue/PR comment via GitHub REST and returns the created comment with its numeric ID.
func PostIssueCommentREST(deps Deps, repo string, issueNum int, body string) (APIComment, error) {
	deps = deps.withDefaults()
	payload, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return APIComment{}, fmt.Errorf("encode comment payload: %w", err)
	}
	endpoint := fmt.Sprintf("repos/%s/issues/%d/comments", repo, issueNum)
	out, errOut, err := deps.Runner.Run(deps.WorkDir, payload, "gh", "api", "-X", "POST", endpoint, "--input", "-")
	if err != nil {
		return APIComment{}, fmt.Errorf("failed to post REST comment on #%d: %s", issueNum, errMsg(err, errOut))
	}
	var created APIComment
	if err := json.Unmarshal(out, &created); err != nil {
		return APIComment{}, fmt.Errorf("parse created comment JSON on #%d: %w", issueNum, err)
	}
	if created.ID <= 0 {
		return APIComment{}, fmt.Errorf("created comment on #%d returned invalid ID %d", issueNum, created.ID)
	}
	return created, nil
}

// FetchIssueCommentsPaginated fetches all comments on an issue/PR via REST pagination (100 per page).
func FetchIssueCommentsPaginated(deps Deps, repo string, issueNum int) ([]APIComment, error) {
	deps = deps.withDefaults()
	var all []APIComment
	const maxPages = 200
	for page := 1; page <= maxPages; page++ {
		endpoint := fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", repo, issueNum)
		if page > 1 {
			endpoint += "&page=" + strconv.Itoa(page)
		}
		out, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", endpoint)
		if err != nil {
			return nil, fmt.Errorf("fetch comments on #%d (page %d): %s", issueNum, page, errMsg(err, errOut))
		}
		if len(bytes.TrimSpace(out)) == 0 {
			break
		}
		var pageItems []APIComment
		if err := json.Unmarshal(out, &pageItems); err != nil {
			return nil, fmt.Errorf("parse comments on #%d (page %d): %w", issueNum, page, err)
		}
		all = append(all, pageItems...)
		if len(pageItems) < 100 {
			break
		}
	}
	return all, nil
}

// DeleteIssueCommentREST deletes an issue/PR comment by its numeric REST ID.
func DeleteIssueCommentREST(deps Deps, repo string, commentID int64) error {
	deps = deps.withDefaults()
	if commentID <= 0 {
		return fmt.Errorf("invalid comment ID %d", commentID)
	}
	endpoint := fmt.Sprintf("repos/%s/issues/comments/%d", repo, commentID)
	_, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "-X", "DELETE", endpoint)
	if err != nil {
		return fmt.Errorf("delete comment %d: %s", commentID, errMsg(err, errOut))
	}
	return nil
}

func fetchOpenIssues(deps Deps, repo string) ([]Issue, error) {
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "list",
		"--repo", repo,
		"--state", "open",
		"--limit", "200",
		"--json", "number,title,body,url,labels,assignees,updatedAt,comments",
	)
	if err != nil {
		return nil, fmt.Errorf("gh issue list: %s", errMsg(err, errOut))
	}
	var issues []Issue
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(out, &issues); err != nil {
		return nil, fmt.Errorf("parse gh issue list: %w", err)
	}
	return issues, nil
}

func fetchIssuesByLabel(deps Deps, repo, label string) ([]Issue, error) {
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "list",
		"--repo", repo,
		"--state", "open",
		"--label", label,
		"--limit", "100",
		"--json", "number,title,assignees,labels,comments",
	)
	if err != nil {
		return nil, fmt.Errorf("gh issue list (%s): %s", label, errMsg(err, errOut))
	}
	var issues []Issue
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(out, &issues); err != nil {
		return nil, fmt.Errorf("parse gh issue list (%s): %w", label, err)
	}
	return issues, nil
}

func collectIssueNumbers(groups ...[]Issue) map[int]bool {
	nums := make(map[int]bool)
	for _, g := range groups {
		for _, iss := range g {
			if iss.Number > 0 {
				nums[iss.Number] = true
			}
		}
	}
	return nums
}

type branchTimestamp struct {
	Name string
	Date *time.Time
}

func fetchActiveBranchDates(deps Deps, repo string, activeNums map[int]bool) (map[int][]branchTimestamp, error) {
	out, errOut, err := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "--paginate", "repos/"+repo+"/branches")
	if err != nil {
		return nil, fmt.Errorf("gh api branches: %s", errMsg(err, errOut))
	}
	branches, err := parsePaginatedBranches(out)
	if err != nil {
		return nil, err
	}

	result := make(map[int][]branchTimestamp)
	for _, br := range branches {
		m := branchIssueRe.FindStringSubmatch(br.Name)
		if m == nil {
			continue
		}
		num, convErr := strconv.Atoi(m[1])
		if convErr != nil || !activeNums[num] {
			continue
		}

		cdate := br.Commit.Commit.Committer.Date
		if cdate == "" {
			cdate = br.Commit.Committer.Date
		}
		if cdate == "" {
			encoded := encodeRefPath(br.Name)
			if cOut, _, cErr := deps.Runner.Run(deps.WorkDir, nil, "gh", "api", "repos/"+repo+"/commits/"+encoded); cErr == nil {
				cdate = extractCommitDate(cOut)
			}
		}
		var parsed *time.Time
		if dt, ok := parseISO8601(cdate); ok {
			parsed = &dt
		}
		result[num] = append(result[num], branchTimestamp{
			Name: br.Name,
			Date: parsed,
		})
	}
	return result, nil
}

func parsePaginatedBranches(raw []byte) ([]apiBranch, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var all []apiBranch
	for {
		var tok json.RawMessage
		err := dec.Decode(&tok)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse paginated branches: %w", err)
		}
		trimmed := bytes.TrimSpace(tok)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '[' {
			var page []apiBranch
			if err := json.Unmarshal(trimmed, &page); err != nil {
				return nil, fmt.Errorf("parse branch page: %w", err)
			}
			for _, b := range page {
				if b.Name != "" {
					all = append(all, b)
				}
			}
		} else if trimmed[0] == '{' {
			var b apiBranch
			if err := json.Unmarshal(trimmed, &b); err != nil {
				return nil, fmt.Errorf("parse branch object: %w", err)
			}
			if b.Name != "" {
				all = append(all, b)
			}
		}
	}
	return all, nil
}

func extractCommitDate(raw []byte) string {
	var payload struct {
		Commit struct {
			Committer struct {
				Date string `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(raw, &payload); err == nil {
		return payload.Commit.Committer.Date
	}
	return ""
}

func encodeRefPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func resolveNow(clock func() time.Time, raw string) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return clock().UTC(), nil
	}
	dt, ok := parseISO8601(raw)
	if !ok {
		return time.Time{}, fmt.Errorf("invalid timestamp %q", raw)
	}
	return dt, nil
}

func parseISO8601(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func parsePosInt(raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, errors.New("empty integer")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0, errors.New("non-digit")
		}
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n <= 0 {
		return 0, errors.New("must be positive")
	}
	return n, nil
}

func errMsg(err error, stderr []byte) string {
	s := strings.TrimSpace(string(stderr))
	if s != "" {
		return s
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
}
