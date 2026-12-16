package board

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/fspath"
)

// WorktreeEntry describes a git worktree parsed from `git worktree list --porcelain`.
type WorktreeEntry struct {
	Path     string
	Head     string
	Branch   string
	Bare     bool
	Detached bool
	Prunable bool
}

// ResolveWorktreePath validates and confines a claim worktree target path inside repoDir.
// When customDir is empty, it defaults to <repoDir>/.slophound/worktrees/<issueNum>-<slug>.
func ResolveWorktreePath(repoDir, customDir string, issueNum int, slug string, resume bool) (string, error) {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	rootInfo, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("stat repo dir %s: %w", dir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink repo directory: %s", dir)
	}
	if !rootInfo.IsDir() {
		return "", fmt.Errorf("repo path is not a directory: %s", dir)
	}
	rootReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve repo dir %s: %w", dir, err)
	}

	var candidate string
	trimmedCustom := strings.TrimSpace(customDir)
	if trimmedCustom == "" {
		candidate = filepath.Join(dir, ".slophound", "worktrees", fmt.Sprintf("%d-%s", issueNum, slug))
	} else if filepath.IsAbs(trimmedCustom) {
		candidate = filepath.Clean(trimmedCustom)
	} else {
		candidate = filepath.Join(dir, trimmedCustom)
	}
	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("resolve worktree path %s: %w", candidate, err)
	}

	// Walk up from absCandidate to find the deepest existing ancestor and reject symlinks.
	cur := absCandidate
	var tail []string
	for {
		info, statErr := os.Lstat(cur)
		if statErr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("refusing symlink worktree path component: %s", cur)
			}
			curReal, evalErr := filepath.EvalSymlinks(cur)
			if evalErr != nil {
				return "", fmt.Errorf("resolve worktree ancestor %s: %w", cur, evalErr)
			}
			if !fspath.IsWithinRoot(rootReal, curReal) {
				return "", fmt.Errorf("worktree path %s resolves outside repository root", candidate)
			}
			// Also verify every intermediate component from cur up to dir is symlink-free.
			if err := verifyNoSymlinkBetween(dir, cur); err != nil {
				return "", err
			}
			finalTarget := curReal
			for i := len(tail) - 1; i >= 0; i-- {
				finalTarget = filepath.Join(finalTarget, tail[i])
			}
			finalTarget = filepath.Clean(finalTarget)
			if !fspath.IsWithinRoot(rootReal, finalTarget) || sameWorktreePath(rootReal, finalTarget) {
				return "", fmt.Errorf("worktree path %s must be strictly inside repository root", candidate)
			}
			if len(tail) == 0 {
				if info.Mode()&os.ModeSymlink != 0 {
					return "", fmt.Errorf("refusing symlink worktree path: %s", candidate)
				}
				if !info.IsDir() {
					return "", fmt.Errorf("worktree path %s exists and is not a directory", candidate)
				}
				if !resume {
					entries, rdErr := os.ReadDir(finalTarget)
					if rdErr != nil {
						return "", fmt.Errorf("read worktree path %s: %w", candidate, rdErr)
					}
					if len(entries) > 0 {
						return "", fmt.Errorf("worktree path %s already exists and is non-empty", candidate)
					}
				}
			}
			return finalTarget, nil
		}
		if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("stat worktree path %s: %w", cur, statErr)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("worktree path %s has no valid root ancestor", candidate)
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func verifyNoSymlinkBetween(rootDir, descendant string) error {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return err
	}
	absDesc, err := filepath.Abs(descendant)
	if err != nil {
		return err
	}
	cur := absDesc
	for !sameWorktreePath(absRoot, cur) {
		info, statErr := os.Lstat(cur)
		if statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink worktree ancestor: %s", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

func sameWorktreePath(a, b string) bool {
	ca := filepath.Clean(filepath.FromSlash(a))
	cb := filepath.Clean(filepath.FromSlash(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// CreateClaimWorktree creates (or resumes) an isolated git worktree at wtPath without modifying root HEAD.
func CreateClaimWorktree(deps Deps, wtPath, branchName, baseBranch string, isGitHub, resume bool) error {
	parent := filepath.Dir(wtPath)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create worktree parent %s: %w", parent, err)
	}

	if resume {
		existing, listErr := ListWorktrees(deps)
		if listErr == nil {
			wantRef := "refs/heads/" + branchName
			for _, wt := range existing {
				if wt.Branch == wantRef && sameWorktreePath(wt.Path, wtPath) {
					if _, statErr := os.Stat(wtPath); statErr == nil {
						return nil
					}
				}
			}
		}
		if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); err == nil {
			if _, errOut, err := runGit(deps, "worktree", "add", "--", wtPath, branchName); err != nil {
				return fmt.Errorf("git worktree add %s: %s", branchName, errMsg(err, errOut))
			}
			return nil
		}
		if isGitHub {
			brRefspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", branchName, branchName)
			_, _, _ = runGit(deps, "fetch", "origin", "--", brRefspec)
			if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branchName); err == nil {
				if _, errOut, err := runGit(deps, "worktree", "add", "-b", branchName, "--", wtPath, "origin/"+branchName); err != nil {
					return fmt.Errorf("git worktree add -b %s: %s", branchName, errMsg(err, errOut))
				}
				return nil
			}
		}
	}

	if isGitHub {
		if _, errOut, err := runGit(deps, "worktree", "add", "-b", branchName, "--", wtPath, "origin/"+baseBranch); err != nil {
			return fmt.Errorf("git worktree add -b %s: %s", branchName, errMsg(err, errOut))
		}
		return nil
	}

	if _, _, err := runGit(deps, "show-ref", "--verify", "--quiet", "refs/heads/"+baseBranch); err == nil {
		if _, errOut, err := runGit(deps, "worktree", "add", "-b", branchName, "--", wtPath, baseBranch); err != nil {
			return fmt.Errorf("git worktree add -b %s: %s", branchName, errMsg(err, errOut))
		}
		return nil
	}
	if _, errOut, err := runGit(deps, "worktree", "add", "-b", branchName, "--", wtPath); err != nil {
		return fmt.Errorf("git worktree add -b %s: %s", branchName, errMsg(err, errOut))
	}
	return nil
}

// ListWorktrees parses `git worktree list --porcelain` in deps.WorkDir.
func ListWorktrees(deps Deps) ([]WorktreeEntry, error) {
	out, errOut, err := runGit(deps, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("git worktree list: %s", errMsg(err, errOut))
	}
	norm := strings.ReplaceAll(string(out), "\r\n", "\n")
	blocks := strings.Split(strings.TrimSpace(norm), "\n\n")
	entries := make([]WorktreeEntry, 0, len(blocks))
	for _, blk := range blocks {
		blk = strings.TrimSpace(blk)
		if blk == "" {
			continue
		}
		var wt WorktreeEntry
		for _, line := range strings.Split(blk, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "worktree "):
				wt.Path = filepath.Clean(filepath.FromSlash(strings.TrimPrefix(line, "worktree ")))
			case strings.HasPrefix(line, "HEAD "):
				wt.Head = strings.TrimPrefix(line, "HEAD ")
			case strings.HasPrefix(line, "branch "):
				wt.Branch = strings.TrimPrefix(line, "branch ")
			case line == "bare":
				wt.Bare = true
			case line == "detached":
				wt.Detached = true
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				wt.Prunable = true
			}
		}
		if wt.Path != "" {
			entries = append(entries, wt)
		}
	}
	return entries, nil
}

// RunCleanupWorktrees prunes git worktrees whose linked GitHub or local issue is closed/done.
func RunCleanupWorktrees(args []string, deps Deps) int {
	deps = deps.withDefaults()
	var explicitRepo string
	dryRun := false
	localMode := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printCleanupWorktreesUsage(deps.Stdout)
			return 0
		case arg == "--dry-run":
			dryRun = true
		case arg == "--local":
			localMode = true
		case arg == "--repo" || arg == "-R":
			if i+1 >= len(args) {
				fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: %s requires a value\n", arg)
				return 2
			}
			explicitRepo = args[i+1]
			i++
		case strings.HasPrefix(arg, "--repo="):
			explicitRepo = strings.TrimPrefix(arg, "--repo=")
		default:
			fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: unknown option: %s\n", arg)
			return 2
		}
	}

	rootReal, err := filepath.EvalSymlinks(deps.WorkDir)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: resolve repo dir: %v\n", err)
		return 2
	}

	mode, _, err := ResolveBoardMode(deps, localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: %v\n", err)
		return 2
	}

	var lb LocalBoard
	var repo string
	if mode == config.BoardModeLocal {
		var found bool
		lb, found, err = LoadLocalBoard(deps.WorkDir)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: %v\n", err)
			return 2
		}
		if !found {
			fmt.Fprintln(deps.Stdout, "slophound board cleanup-worktrees: no closed worktrees to prune")
			return 0
		}
	} else {
		if err := requireGH(deps); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
			return 2
		}
		repo, err = resolveRepo(deps, explicitRepo)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
			return 2
		}
	}

	worktrees, err := ListWorktrees(deps)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: %v\n", err)
		return 1
	}

	stateCache := make(map[int]string)
	pruned := 0
	needPrune := false

	for idx, wt := range worktrees {
		if idx == 0 || sameWorktreePath(rootReal, wt.Path) {
			continue
		}
		wtCheckPath := wt.Path
		if resolved, evalErr := filepath.EvalSymlinks(wt.Path); evalErr == nil {
			wtCheckPath = resolved
		}
		if !fspath.IsWithinRoot(rootReal, wtCheckPath) {
			continue
		}

		if wt.Prunable {
			pruned++
			if dryRun {
				fmt.Fprintf(deps.Stdout, "[dry-run] would prune missing worktree %s\n", wt.Path)
			} else {
				needPrune = true
			}
			continue
		}

		issueNum := worktreeIssueNumber(wt)
		if issueNum <= 0 {
			continue
		}

		closed := false
		if mode == config.BoardModeLocal {
			_, it := lb.FindItem(issueNum)
			closed = it != nil && it.Status == LocalStatusDone
		} else {
			c, cErr := isIssueClosed(deps, repo, issueNum, stateCache)
			if cErr != nil {
				fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: warning: #%d: %v\n", issueNum, cErr)
				continue
			}
			closed = c
		}
		if !closed {
			continue
		}

		dirty, hasSlopUntracked := isWorktreeDirty(deps, wt.Path)
		if dirty {
			fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: skipping dirty worktree %s (#%d closed)\n", wt.Path, issueNum)
			continue
		}

		pruned++
		if dryRun {
			fmt.Fprintf(deps.Stdout, "[dry-run] would remove worktree %s (issue #%d closed)\n", wt.Path, issueNum)
			continue
		}
		if hasSlopUntracked {
			_ = os.Remove(filepath.Join(wt.Path, ".slophound", "active-task.json"))
			_ = os.Remove(filepath.Join(wt.Path, ".slophound"))
		}
		if _, errOut, rmErr := runGit(deps, "worktree", "remove", "--", wt.Path); rmErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: remove %s: %s\n", wt.Path, errMsg(rmErr, errOut))
			return 1
		}
		needPrune = true
		fmt.Fprintf(deps.Stdout, "slophound board cleanup-worktrees: removed %s (issue #%d closed)\n", wt.Path, issueNum)
	}

	if !dryRun && needPrune {
		if _, errOut, pErr := runGit(deps, "worktree", "prune"); pErr != nil {
			fmt.Fprintf(deps.Stderr, "slophound board cleanup-worktrees: git worktree prune: %s\n", errMsg(pErr, errOut))
			return 1
		}
	}
	if pruned == 0 {
		fmt.Fprintln(deps.Stdout, "slophound board cleanup-worktrees: no closed worktrees to prune")
	}
	return 0
}

func isWorktreeDirty(deps Deps, wtPath string) (dirty bool, hasSlopUntracked bool) {
	stOut, _, stErr := deps.Runner.Run(wtPath, nil, "git", "-C", wtPath, "status", "--porcelain", "-uall")
	if stErr != nil {
		return false, false
	}
	norm := strings.ReplaceAll(string(stOut), "\r\n", "\n")
	for _, rawLine := range strings.Split(norm, "\n") {
		line := strings.TrimRight(rawLine, " \t")
		if line == "" {
			continue
		}
		if len(line) >= 3 && line[:3] == "?? " {
			p := filepath.ToSlash(strings.TrimSpace(line[3:]))
			if p == ".slophound/" || p == ".slophound/active-task.json" || p == ".slophound/last-sweep.json" {
				hasSlopUntracked = true
				continue
			}
		}
		return true, hasSlopUntracked
	}
	return false, hasSlopUntracked
}

func worktreeIssueNumber(wt WorktreeEntry) int {
	if task, found, err := LoadActiveTask(wt.Path); err == nil && found && task.Issue > 0 {
		return task.Issue
	}
	br := strings.TrimPrefix(wt.Branch, "refs/heads/")
	if m := branchIssueRe.FindStringSubmatch(br); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func printCleanupWorktreesUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound board cleanup-worktrees [--dry-run] [--local] [--repo <owner/repo>]

Options:
  --dry-run            Report worktrees eligible for pruning without removing them
  --local              Check issue status against .slophound/board.json
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show cleanup-worktrees usage
`)
}
