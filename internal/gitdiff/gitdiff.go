package gitdiff

import (
	"bytes"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
)

// Options controls which git diff target Inspect evaluates.
type Options struct {
	RepoDir   string
	Staged    bool
	BaseRef   string
	HeadRef   string
	RangeSpec string
}

// Entry represents a single changed path from git diff --raw -M -C -z.
type Entry struct {
	OldMode      string
	NewMode      string
	Status       string
	PreviousPath string
	Path         string
}

// AddedLine represents a single added line parsed from a unified diff hunk.
type AddedLine struct {
	Path string
	Line int
	Text string
}

// Violation represents a single deterministic diff or path-tier guardrail failure.
type Violation struct {
	RuleID  string
	Path    string
	Line    int
	Message string
}

// DiffResult holds the parsed diff metadata, tracked files, and added lines.
type DiffResult struct {
	DiffSpec          string
	Entries           []Entry
	TrackedPaths      []string
	TotalAdded        int
	TotalDeleted      int
	TotalChangedLines int
	AddedLines        []AddedLine
}

var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Inspect runs git diff commands (without shell interpolation) and parses raw, numstat, and hunk data.
func Inspect(opts Options) (*DiffResult, error) {
	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}

	diffArgs, treeRef, specLabel, err := resolveDiffSpec(repoDir, opts)
	if err != nil {
		return nil, err
	}

	rawArgs := append([]string{"diff", "--raw", "-M", "-C", "--find-copies-harder", "-z"}, diffArgs...)
	rawArgs = append(rawArgs, "--")
	rawOut, err := runGit(repoDir, rawArgs...)
	if err != nil {
		return nil, err
	}
	entries := ParseRawDiff(rawOut)

	var lsOut []byte
	if treeRef != "" {
		lsOut, err = runGit(repoDir, "ls-tree", "-r", "--name-only", "-z", "--", treeRef)
	} else {
		lsOut, err = runGit(repoDir, "ls-files", "-z")
	}
	if err != nil {
		return nil, err
	}
	tracked := parseNulStrings(lsOut)

	numArgs := append([]string{"diff", "--numstat", "-M", "-z"}, diffArgs...)
	numArgs = append(numArgs, "--")
	numOut, err := runGit(repoDir, numArgs...)
	if err != nil {
		return nil, err
	}
	addedCount, deletedCount := ParseNumstat(numOut)

	patchArgs := append([]string{"-c", "core.quotePath=false", "diff", "-U0", "-M", "-C", "--find-copies-harder", "--no-color", "--no-ext-diff", "-z"}, diffArgs...)
	patchArgs = append(patchArgs, "--")
	patchOut, err := runGit(repoDir, patchArgs...)
	if err != nil {
		return nil, err
	}

	knownPaths := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !strings.HasPrefix(e.Status, "D") && e.OldMode != "120000" && e.OldMode != "160000" && e.NewMode != "120000" && e.NewMode != "160000" {
			knownPaths[e.Path] = true
		}
	}
	addedLines := ParseUnifiedHunks("", patchOut, knownPaths)

	return &DiffResult{
		DiffSpec:          specLabel,
		Entries:           entries,
		TrackedPaths:      tracked,
		TotalAdded:        addedCount,
		TotalDeleted:      deletedCount,
		TotalChangedLines: addedCount + deletedCount,
		AddedLines:        addedLines,
	}, nil
}

// Evaluate checks diff entries, tracked paths, and change volume against cfg.
func Evaluate(res *DiffResult, cfg config.Config) []Violation {
	if res == nil {
		return nil
	}
	var violations []Violation

	seenNode := make(map[string]bool)
	if cfg.NoNodeEnabled() {
		for _, p := range res.TrackedPaths {
			if IsNodePath(p) && !seenNode[p] {
				seenNode[p] = true
				violations = append(violations, Violation{
					RuleID:  "no-node",
					Path:    p,
					Message: fmt.Sprintf("tracked Node/npm path forbidden: %s", p),
				})
			}
		}
	}

	for _, e := range res.Entries {
		if e.OldMode == "120000" || e.NewMode == "120000" {
			violations = append(violations, Violation{
				RuleID:  "git-symlink",
				Path:    e.Path,
				Message: fmt.Sprintf("mode 120000: git symlink forbidden: %s", e.Path),
			})
		}
		if e.OldMode == "160000" || e.NewMode == "160000" {
			violations = append(violations, Violation{
				RuleID:  "git-submodule",
				Path:    e.Path,
				Message: fmt.Sprintf("mode 160000: git submodule forbidden: %s", e.Path),
			})
		}

		if cfg.NoNodeEnabled() && !strings.HasPrefix(e.Status, "D") && IsNodePath(e.Path) && !seenNode[e.Path] {
			seenNode[e.Path] = true
			violations = append(violations, Violation{
				RuleID:  "no-node",
				Path:    e.Path,
				Message: fmt.Sprintf("Node/npm path forbidden: %s", e.Path),
			})
		}

		checkTargets := []struct {
			role string
			path string
		}{
			{role: "path", path: e.Path},
		}
		if e.PreviousPath != "" && e.PreviousPath != e.Path {
			checkTargets = append(checkTargets, struct {
				role string
				path string
			}{role: "previous_filename", path: e.PreviousPath})
		}

		for _, target := range checkTargets {
			p := target.path
			if hasTraversalOrAbs(p) {
				violations = append(violations, Violation{
					RuleID:  "path-safety",
					Path:    p,
					Message: fmt.Sprintf("invalid %s traversal or root anchor: %s", target.role, p),
				})
				continue
			}
			if pat, matched := matchesAny(p, cfg.ProtectedPaths); matched {
				violations = append(violations, Violation{
					RuleID:  "protected-path",
					Path:    p,
					Message: fmt.Sprintf("protected_paths (%s): %s %s requires protected-path approval", pat, target.role, p),
				})
				continue
			}
			if pat, matched := matchesAny(p, cfg.HeldPaths); matched {
				violations = append(violations, Violation{
					RuleID:  "held-path",
					Path:    p,
					Message: fmt.Sprintf("held_paths (%s): %s %s is held", pat, target.role, p),
				})
				continue
			}
			if _, matched := matchesAny(p, cfg.AllowedPaths); !matched {
				violations = append(violations, Violation{
					RuleID:  "allowed-path",
					Path:    p,
					Message: fmt.Sprintf("allowed_paths: %s %s is outside allowed_paths", target.role, p),
				})
			}
		}
	}

	if cfg.MaxFiles > 0 && len(res.Entries) > cfg.MaxFiles {
		violations = append(violations, Violation{
			RuleID:  "max-files",
			Message: fmt.Sprintf("%d changed files exceeds limit %d", len(res.Entries), cfg.MaxFiles),
		})
	}
	if cfg.MaxChangedLines > 0 && res.TotalChangedLines > cfg.MaxChangedLines {
		violations = append(violations, Violation{
			RuleID:  "max-changed-lines",
			Message: fmt.Sprintf("%d changed lines exceeds limit %d", res.TotalChangedLines, cfg.MaxChangedLines),
		})
	}

	return violations
}

// ParseRawDiff parses NUL-delimited output from `git diff --raw -M -C -z`.
func ParseRawDiff(raw []byte) []Entry {
	tokens := bytes.Split(raw, []byte{0})
	var entries []Entry
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		i++
		if len(tok) == 0 || tok[0] != ':' {
			continue
		}
		fields := strings.Fields(string(tok[1:]))
		if len(fields) < 5 {
			continue
		}
		oldMode, newMode, status := fields[0], fields[1], fields[4]
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if i+1 >= len(tokens) {
				break
			}
			oldPath := string(tokens[i])
			newPath := string(tokens[i+1])
			i += 2
			entries = append(entries, Entry{
				OldMode:      oldMode,
				NewMode:      newMode,
				Status:       status,
				PreviousPath: oldPath,
				Path:         newPath,
			})
		} else {
			if i >= len(tokens) {
				break
			}
			newPath := string(tokens[i])
			i++
			entries = append(entries, Entry{
				OldMode: oldMode,
				NewMode: newMode,
				Status:  status,
				Path:    newPath,
			})
		}
	}
	return entries
}

// ParseNumstat parses NUL-delimited output from `git diff --numstat -M -z`.
func ParseNumstat(raw []byte) (added int, deleted int) {
	tokens := bytes.Split(raw, []byte{0})
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		i++
		if len(tok) == 0 {
			continue
		}
		parts := strings.SplitN(string(tok), "\t", 3)
		if len(parts) < 3 {
			continue
		}
		if parts[2] == "" {
			// Rename/copy in numstat -z emits two extra NUL-separated path tokens.
			i += 2
		}
		if n, err := strconv.Atoi(parts[0]); err == nil {
			added += n
		}
		if n, err := strconv.Atoi(parts[1]); err == nil {
			deleted += n
		}
	}
	return added, deleted
}

// ParseUnifiedHunks extracts added lines from a unified diff (`git diff -U0 --no-color`).
// Lines are split strictly on '\n' so embedded '\r' bytes cannot strip '+' prefixes, and
// old/new hunk counters are tracked so '+++' lines inside active hunks are never skipped.
func ParseUnifiedHunks(defaultPath string, patch []byte, knownPaths map[string]bool) []AddedLine {
	if len(patch) == 0 {
		return nil
	}
	lines := strings.Split(string(patch), "\n")
	var out []AddedLine

	currentPath := defaultPath
	inHunk := false
	oldRem := 0
	newRem := 0
	curLine := 0

	for _, rawLine := range lines {
		if !inHunk {
			if strings.HasPrefix(rawLine, "diff --git ") {
				if defaultPath == "" {
					currentPath = ""
				}
				continue
			}
			if strings.HasPrefix(rawLine, "rename to ") {
				cand := strings.TrimPrefix(rawLine, "rename to ")
				if p, ok := resolveHeaderPath(cand, knownPaths); ok {
					currentPath = p
				}
				continue
			}
			if strings.HasPrefix(rawLine, "copy to ") {
				cand := strings.TrimPrefix(rawLine, "copy to ")
				if p, ok := resolveHeaderPath(cand, knownPaths); ok {
					currentPath = p
				}
				continue
			}
			if strings.HasPrefix(rawLine, "+++ ") {
				target := strings.TrimPrefix(rawLine, "+++ ")
				if target == "/dev/null" {
					currentPath = ""
				} else if strings.HasPrefix(target, "b/") {
					cand := strings.TrimPrefix(target, "b/")
					if p, ok := resolveHeaderPath(cand, knownPaths); ok {
						currentPath = p
					}
				}
				continue
			}
			if m := hunkHeaderRe.FindStringSubmatch(rawLine); m != nil {
				oldRem = 1
				if m[2] != "" {
					oldRem, _ = strconv.Atoi(m[2])
				}
				newRem = 1
				if m[4] != "" {
					newRem, _ = strconv.Atoi(m[4])
				}
				curLine, _ = strconv.Atoi(m[3])
				inHunk = oldRem > 0 || newRem > 0
			}
			continue
		}

		if rawLine == "" {
			continue
		}

		switch rawLine[0] {
		case '+':
			newRem--
			if currentPath != "" {
				text := strings.TrimSuffix(rawLine[1:], "\r")
				out = append(out, AddedLine{
					Path: currentPath,
					Line: curLine,
					Text: text,
				})
			}
			curLine++
			if oldRem <= 0 && newRem <= 0 {
				inHunk = false
			}
		case '-':
			oldRem--
			if oldRem <= 0 && newRem <= 0 {
				inHunk = false
			}
		case ' ':
			oldRem--
			newRem--
			curLine++
			if oldRem <= 0 && newRem <= 0 {
				inHunk = false
			}
		case '\\':
			// "\ No newline at end of file" belongs to the active hunk without consuming line counts.
			continue
		}
	}

	return out
}

func resolveHeaderPath(cand string, knownPaths map[string]bool) (string, bool) {
	if len(knownPaths) == 0 {
		return strings.TrimSuffix(cand, "\t"), true
	}
	if knownPaths[cand] {
		return cand, true
	}
	if strings.HasSuffix(cand, "\t") {
		trimmed := strings.TrimSuffix(cand, "\t")
		if knownPaths[trimmed] {
			return trimmed, true
		}
	}
	return "", false
}

// MatchGlob matches a repo-relative path against a Slophound glob pattern without regex compilation.
// Supported wildcards: **/, **, *, ?, and trailing /.
func MatchGlob(pattern, target string) bool {
	pat := strings.TrimPrefix(pattern, "./")
	if strings.HasSuffix(pat, "/") {
		pat += "**"
	}

	pn := len(pat)
	sn := len(target)
	// Memoize states: 0=unknown, 1=false, 2=true.
	memo := make([]uint8, (pn+1)*(sn+1))
	var match func(pi, si int) bool
	match = func(pi, si int) bool {
		idx := pi*(sn+1) + si
		if memo[idx] != 0 {
			return memo[idx] == 2
		}

		res := false
		switch {
		case pi == pn:
			res = si == sn
		case strings.HasPrefix(pat[pi:], "**/"):
			if match(pi+3, si) {
				res = true
			} else {
				for k := si; k < sn; k++ {
					if target[k] == '/' && k > si {
						if match(pi+3, k+1) {
							res = true
							break
						}
					}
				}
			}
		case strings.HasPrefix(pat[pi:], "**"):
			for k := si; k <= sn; k++ {
				if match(pi+2, k) {
					res = true
					break
				}
			}
		case pat[pi] == '*':
			for k := si; k <= sn; k++ {
				if match(pi+1, k) {
					res = true
					break
				}
				if k < sn && target[k] == '/' {
					break
				}
			}
		case pat[pi] == '?':
			if si < sn && target[si] != '/' {
				res = match(pi+1, si+1)
			}
		default:
			if si < sn && pat[pi] == target[si] {
				res = match(pi+1, si+1)
			}
		}

		if res {
			memo[idx] = 2
		} else {
			memo[idx] = 1
		}
		return res
	}

	return match(0, 0)
}

// IsNodePath reports whether path is a forbidden Node/npm manifest, lockfile, or node_modules entry.
func IsNodePath(p string) bool {
	norm := strings.ReplaceAll(p, "\\", "/")
	parts := strings.Split(norm, "/")
	base := parts[len(parts)-1]
	switch base {
	case "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock":
		return true
	}
	for _, seg := range parts {
		if seg == "node_modules" {
			return true
		}
	}
	return false
}

func matchesAny(path string, patterns []string) (string, bool) {
	for _, pat := range patterns {
		if MatchGlob(pat, path) {
			return pat, true
		}
	}
	return "", false
}

func hasTraversalOrAbs(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return true
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func resolveDiffSpec(repoDir string, opts Options) (diffArgs []string, treeRef string, specLabel string, err error) {
	if _, err := runGit(repoDir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return nil, "", "", fmt.Errorf("gitdiff: not a git repository: %s", repoDir)
	}

	if opts.Staged {
		return []string{"--cached"}, "", "staged", nil
	}

	if opts.RangeSpec != "" {
		if err := validateRefArg(opts.RangeSpec, "--range"); err != nil {
			return nil, "", "", err
		}
		return []string{opts.RangeSpec}, extractRangeHead(opts.RangeSpec), "range:" + opts.RangeSpec, nil
	}

	if opts.BaseRef != "" || opts.HeadRef != "" {
		baseRef := opts.BaseRef
		headRef := opts.HeadRef
		if headRef == "" {
			headRef = "HEAD"
		}
		if baseRef == "" {
			if gitRefExists(repoDir, "origin/main^{commit}") {
				baseRef = "origin/main"
			} else if gitRefExists(repoDir, "main^{commit}") {
				baseRef = "main"
			} else {
				return nil, "", "", fmt.Errorf("gitdiff: unable to infer --base ref (no origin/main or main)")
			}
		}
		if err := validateRefArg(baseRef, "--base"); err != nil {
			return nil, "", "", err
		}
		if err := validateRefArg(headRef, "--head"); err != nil {
			return nil, "", "", err
		}
		if !gitRefExists(repoDir, baseRef+"^{commit}") {
			return nil, "", "", fmt.Errorf("gitdiff: invalid --base ref: %s", baseRef)
		}
		if !gitRefExists(repoDir, headRef+"^{commit}") {
			return nil, "", "", fmt.Errorf("gitdiff: invalid --head ref: %s", headRef)
		}

		expr := baseRef + ".." + headRef
		if _, mbErr := runGit(repoDir, "merge-base", "--", baseRef, headRef); mbErr == nil {
			expr = baseRef + "..." + headRef
		}
		return []string{expr}, headRef, "range:" + expr, nil
	}

	if headSHA, ok := gitRevParse(repoDir, "HEAD^{commit}"); ok {
		for _, candidate := range []string{"origin/main", "main"} {
			if baseSHA, exists := gitRevParse(repoDir, candidate+"^{commit}"); exists && baseSHA != headSHA {
				if _, mbErr := runGit(repoDir, "merge-base", "--", candidate, "HEAD"); mbErr == nil {
					expr := candidate + "...HEAD"
					return []string{expr}, "HEAD", "range:" + expr, nil
				}
			}
		}
		return []string{"HEAD"}, "", "worktree:HEAD", nil
	}

	return []string{"--cached"}, "", "staged", nil
}

func extractRangeHead(rangeExpr string) string {
	if idx := strings.Index(rangeExpr, "..."); idx >= 0 {
		return rangeExpr[idx+3:]
	}
	if idx := strings.Index(rangeExpr, ".."); idx >= 0 {
		return rangeExpr[idx+2:]
	}
	return rangeExpr
}

func validateRefArg(val, flagName string) error {
	if strings.TrimSpace(val) == "" {
		return fmt.Errorf("gitdiff: %s requires a non-empty value", flagName)
	}
	if strings.HasPrefix(val, "-") {
		return fmt.Errorf("gitdiff: %s must not start with -: %s", flagName, val)
	}
	return nil
}

func gitRefExists(repoDir, ref string) bool {
	_, err := runGit(repoDir, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

func gitRevParse(repoDir, ref string) (string, bool) {
	out, err := runGit(repoDir, "rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func runGit(repoDir string, args ...string) ([]byte, error) {
	fullArgs := append([]string{"-C", repoDir}, args...)
	cmd := exec.Command("git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.Bytes(), nil
}

func parseNulStrings(raw []byte) []string {
	tokens := bytes.Split(raw, []byte{0})
	var out []string
	for _, tok := range tokens {
		if len(tok) > 0 {
			out = append(out, string(tok))
		}
	}
	return out
}
