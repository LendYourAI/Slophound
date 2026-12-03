package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
)

var depIssueNumRe = regexp.MustCompile(`^#?([1-9][0-9]*)$`)

// RunUnblock parses `slophound plan unblock` flags and promotes eligible `status:blocked` issues.
func RunUnblock(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var explicitRepo string
	dryRun := false
	localMode := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printUnblockUsage(deps.Stdout)
			return 0
		case arg == "--dry-run":
			dryRun = true
		case arg == "--local":
			localMode = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound plan unblock: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		default:
			fmt.Fprintf(deps.Stderr, "slophound plan unblock: unknown argument: %s\n", arg)
			return 2
		}
	}

	mode, _, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan unblock: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		unblocked, err := execLocalUnblock(deps, dryRun)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound plan unblock: %v\n", err)
			return 1
		}
		if len(unblocked) == 0 && !dryRun {
			fmt.Fprintln(deps.Stdout, "slophound plan unblock: no status:blocked issues ready to promote")
		}
		return 0
	}

	if err := requireGH(deps); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	repo, err := resolveRepo(deps, explicitRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}

	unblocked, err := ExecUnblock(deps, repo, dryRun)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound plan unblock: %v\n", err)
		return 1
	}
	if len(unblocked) == 0 && !dryRun {
		fmt.Fprintln(deps.Stdout, "slophound plan unblock: no status:blocked issues ready to promote")
	}
	return 0
}

// ExecUnblock inspects open `status:blocked` issues and promotes any whose `#N` prerequisites
// are all closed from `status:blocked` to `status:ready`.
func ExecUnblock(deps Deps, repo string, dryRun bool) ([]int, error) {
	deps = deps.withDefaults()
	blocked, err := fetchBlockedIssues(deps, repo)
	if err != nil {
		return nil, err
	}
	if len(blocked) == 0 {
		return nil, nil
	}

	stateCache := make(map[int]string)
	var unblocked []int

	for _, iss := range blocked {
		if iss.Number <= 0 {
			continue
		}
		depNums, hasNonIssueDep := ParseBlockedDepRefs(iss.Body, iss.Title, iss.Number)
		// Never auto-unblock manual blocks or issues that still carry symbolic/non-#N blockers.
		if len(depNums) == 0 || hasNonIssueDep {
			continue
		}

		allClosed := true
		for _, depNum := range depNums {
			closed, err := isIssueClosed(deps, repo, depNum, stateCache)
			if err != nil {
				return unblocked, err
			}
			if !closed {
				allClosed = false
				break
			}
		}
		if !allClosed {
			continue
		}

		depTags := formatIssueTags(depNums)
		if dryRun {
			fmt.Fprintf(deps.Stdout, "[dry-run] would unblock #%d (prerequisite task(s) %s closed)\n", iss.Number, depTags)
			unblocked = append(unblocked, iss.Number)
			continue
		}

		if _, errOut, err := deps.Runner.Run(
			deps.WorkDir, nil,
			"gh", "issue", "edit", strconv.Itoa(iss.Number),
			"--repo", repo,
			"--remove-label", "status:blocked",
			"--add-label", "status:ready",
		); err != nil {
			return unblocked, fmt.Errorf("gh issue edit #%d: %s", iss.Number, errMsg(err, errOut))
		}

		msg := fmt.Sprintf("Unblocked automatically: prerequisite task(s) %s closed.", depTags)
		if err := postIssueComment(deps, repo, iss.Number, msg); err != nil {
			return unblocked, err
		}
		fmt.Fprintf(deps.Stdout, "slophound unblock: #%d -> status:ready (%s closed)\n", iss.Number, depTags)
		unblocked = append(unblocked, iss.Number)
	}
	return unblocked, nil
}

// ExtractBlockedDepIssues parses `### Task Dependencies` from issue Markdown and returns sorted unique `#N` issue numbers.
func ExtractBlockedDepIssues(body, title string, selfNum int) []int {
	nums, _ := ParseBlockedDepRefs(body, title, selfNum)
	return nums
}

// ParseBlockedDepRefs parses `### Task Dependencies`, returning sorted unique `#N` issue numbers
// and whether any non-issue (symbolic or manual) dependency token was present.
func ParseBlockedDepRefs(body, title string, selfNum int) ([]int, bool) {
	if strings.TrimSpace(body) == "" {
		return nil, false
	}
	parsed := contract.ParseMarkdown(body, title, "")
	rawDeps, ok := parsed["task_dependencies"].([]any)
	if !ok || len(rawDeps) == 0 {
		return nil, false
	}
	seen := make(map[int]bool)
	var nums []int
	hasNonIssue := false
	for _, item := range rawDeps {
		tok := strings.TrimSpace(fmt.Sprintf("%v", item))
		if tok == "" {
			continue
		}
		m := depIssueNumRe.FindStringSubmatch(tok)
		if m == nil {
			hasNonIssue = true
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 || n == selfNum {
			hasNonIssue = true
			continue
		}
		if !seen[n] {
			seen[n] = true
			nums = append(nums, n)
		}
	}
	sort.Ints(nums)
	return nums, hasNonIssue
}

// FindOpenDepIssues returns prerequisite `#N` numbers for an issue that are not closed.
func FindOpenDepIssues(deps Deps, repo string, iss Issue) []int {
	deps = deps.withDefaults()
	depNums := ExtractBlockedDepIssues(iss.Body, iss.Title, iss.Number)
	if len(depNums) == 0 {
		return nil
	}
	cache := make(map[int]string, len(depNums))
	var open []int
	for _, n := range depNums {
		closed, err := isIssueClosed(deps, repo, n, cache)
		if err != nil || !closed {
			open = append(open, n)
		}
	}
	return open
}

func fetchBlockedIssues(deps Deps, repo string) ([]Issue, error) {
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "list",
		"--repo", repo,
		"--state", "open",
		"--label", "status:blocked",
		"--limit", "100",
		"--json", "number,title,body,labels",
	)
	if err != nil {
		return nil, fmt.Errorf("gh issue list (status:blocked): %s", errMsg(err, errOut))
	}
	var issues []Issue
	if len(bytes.TrimSpace(out)) == 0 {
		return issues, nil
	}
	if err := json.Unmarshal(out, &issues); err != nil {
		return nil, fmt.Errorf("parse status:blocked issues JSON: %w", err)
	}
	return issues, nil
}

func isIssueClosed(deps Deps, repo string, issueNum int, cache map[int]string) (bool, error) {
	if st, ok := cache[issueNum]; ok {
		return strings.EqualFold(st, "closed"), nil
	}
	out, errOut, err := deps.Runner.Run(
		deps.WorkDir, nil, "gh",
		"issue", "view", strconv.Itoa(issueNum),
		"--repo", repo,
		"--json", "number,state",
	)
	if err != nil {
		return false, fmt.Errorf("gh issue view #%d: %s", issueNum, errMsg(err, errOut))
	}
	var res struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return false, fmt.Errorf("parse issue #%d state JSON: %w", issueNum, err)
	}
	cache[issueNum] = res.State
	return strings.EqualFold(res.State, "closed"), nil
}

func formatIssueTags(nums []int) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(parts, ", ")
}

func printUnblockUsage(w io.Writer) {
	fmt.Fprint(w, "Usage: slophound plan unblock [--local] [--repo <owner/repo>] [--dry-run]\n")
}
