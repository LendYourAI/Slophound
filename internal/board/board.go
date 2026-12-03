package board

import (
	"bytes"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Runner executes external commands (git, gh) without shell interpolation.
type Runner interface {
	Run(dir string, stdin []byte, name string, args ...string) (stdout []byte, stderr []byte, err error)
}

// ExecRunner executes commands via os/exec.Command.
type ExecRunner struct{}

// Run executes name with args in dir, optionally passing stdin.
func (ExecRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.Command(name, args...)
	if strings.TrimSpace(dir) != "" {
		cmd.Dir = dir
	}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

// Deps holds injectable dependencies for deterministic testing.
type Deps struct {
	Runner   Runner
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	WorkDir  string
	Now      func() time.Time
	NextHint func(StatusReport) string
}

func (d Deps) withDefaults() Deps {
	if d.Runner == nil {
		d.Runner = ExecRunner{}
	}
	if d.Stdout == nil {
		d.Stdout = io.Discard
	}
	if d.Stderr == nil {
		d.Stderr = io.Discard
	}
	if strings.TrimSpace(d.WorkDir) == "" {
		d.WorkDir = "."
	}
	if d.Now == nil {
		d.Now = func() time.Time { return time.Now().UTC() }
	}
	return d
}

// Issue models the subset of GitHub issue fields returned by `gh issue list/view`.
type Issue struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	State     string    `json:"state,omitempty"`
	Body      string    `json:"body,omitempty"`
	Assignees []User    `json:"assignees"`
	Labels    []Label   `json:"labels"`
	Comments  []Comment `json:"comments"`
}

// User models a GitHub user object.
type User struct {
	Login string `json:"login"`
}

// Label models a GitHub label object.
type Label struct {
	Name string `json:"name"`
}

// Comment models a GitHub issue comment.
type Comment struct {
	CreatedAt string `json:"createdAt"`
	Body      string `json:"body"`
}

type apiBranch struct {
	Name   string `json:"name"`
	Commit struct {
		Commit struct {
			Committer struct {
				Date string `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

var (
	branchIssueRe = regexp.MustCompile(`^[^/]+/([0-9]+)-`)
	branchNameRe  = regexp.MustCompile(`^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$`)
	titlePrefixRe = regexp.MustCompile(`(?i)^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)(\([^)]*\))?:\s*`)
	nonSlugRe     = regexp.MustCompile(`[^a-z0-9]+`)
	githubURLRe   = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(?:\.git)?/?$`)
)

var allowedBranchTypes = map[string]bool{
	"feat":     true,
	"fix":      true,
	"refactor": true,
	"perf":     true,
	"test":     true,
	"docs":     true,
	"build":    true,
	"ci":       true,
	"chore":    true,
	"revert":   true,
}

var heartbeatMarkers = []string{
	"Claimed-By:",
	"/ping",
	"Status: status:paused-quota",
}
