package board

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

type claimOptions struct {
	issueArg      string
	explicitSlug  string
	nowArg        string
	explicitRepo  string
	branchType    string
	agentName     string
	baseBranch    string
	noSweep       bool
	resume        bool
	localMode     bool
	nextMode      bool
	useWorktree   bool
	worktreeDir   string
	sweepCooldown time.Duration
}

// RunClaim parses `slophound claim` arguments and claims a status:ready issue via CAS.
func RunClaim(args []string, deps Deps) int {
	deps = deps.withDefaults()
	opts, rc := parseClaimArgs(args, deps)
	if rc >= 0 {
		return rc
	}

	var issueNum int
	var resolvedRepo string
	var err error
	if opts.nextMode {
		if opts.issueArg != "" {
			fmt.Fprintln(deps.Stderr, "slophound claim: cannot specify an issue reference with --next")
			return 2
		}
		if opts.explicitSlug != "" {
			fmt.Fprintln(deps.Stderr, "slophound claim: cannot specify --slug with --next")
			return 2
		}
		if strings.TrimSpace(opts.explicitRepo) != "" {
			resolvedRepo, err = validateOwnerRepo(opts.explicitRepo)
			if err != nil {
				fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
				return 2
			}
		}
	} else {
		issueNum, resolvedRepo, err = ParseRef(opts.issueArg, opts.explicitRepo)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
			return 2
		}
		if opts.explicitSlug != "" {
			candidate := fmt.Sprintf("%s/%d-%s", opts.branchType, issueNum, opts.explicitSlug)
			if !IsValidBranchName(candidate) {
				fmt.Fprintf(deps.Stderr, "slophound claim: invalid branch name %s (must be kebab-case and <=60 chars)\n", candidate)
				return 2
			}
		}
	}

	if !allowedBranchTypes[opts.branchType] {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --type: %s\n", opts.branchType)
		return 2
	}
	if strings.TrimSpace(opts.baseBranch) == "" {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --base branch: %s\n", opts.baseBranch)
		return 2
	}

	mode, cfg, err := ResolveBoardMode(deps, opts.localMode)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 2
	}
	if mode == config.BoardModeLocal {
		return runLocalClaim(deps, cfg, opts, issueNum)
	}

	if _, _, err := runGit(deps, "check-ref-format", "--branch", opts.baseBranch); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --base branch: %s\n", opts.baseBranch)
		return 2
	}
	if _, _, err := runGit(deps, "rev-parse", "--is-inside-work-tree"); err != nil {
		fmt.Fprintln(deps.Stderr, "slophound claim: must be run inside a git working tree")
		return 2
	}
	if err := requireGH(deps); err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	repo, err := resolveRepo(deps, resolvedRepo)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound: %v\n", err)
		return 2
	}
	nowTime, err := resolveNow(deps.Now, opts.nowArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: invalid --now timestamp: %s\n", opts.nowArg)
		return 2
	}

	if !opts.noSweep {
		if rc := execSweepWithCooldown(deps, repo, nowTime.UTC().Format(time.RFC3339), false, opts.sweepCooldown); rc != 0 {
			return rc
		}
	} else {
		if _, err := ExecUnblock(deps, repo, false); err != nil {
			fmt.Fprintf(deps.Stderr, "slophound claim: unblock check failed: %v\n", err)
			return 1
		}
	}

	if opts.nextMode {
		return claimGitHubNext(deps, cfg, repo, opts, nowTime)
	}

	iss, err := fetchIssueForClaim(deps, repo, issueNum)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return 1
	}
	if ok, reason := canClaimIssue(iss); !ok {
		if hasLabel(iss, "status:blocked") {
			if openDeps := FindOpenDepIssues(deps, repo, iss); len(openDeps) > 0 {
				reason = fmt.Sprintf("issue is still status:blocked by open prerequisite(s) %s", formatIssueTags(openDeps))
			} else {
				reason = "issue is status:blocked (manual block or unmet dependencies)"
			}
		}
		fmt.Fprintf(deps.Stderr, "slophound claim: cannot claim #%d (%s)\n", issueNum, reason)
		return 1
	}

	code, err := claimGitHubCandidate(deps, cfg, repo, iss, opts, nowTime, false)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
		return code
	}
	return 0
}

func parseClaimArgs(args []string, deps Deps) (claimOptions, int) {
	opts := claimOptions{
		branchType:    "feat",
		agentName:     "slophound",
		baseBranch:    "main",
		sweepCooldown: DefaultPreClaimSweepCooldown,
	}
	hasNextFlag := false
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if args[i] == "--next" {
			hasNextFlag = true
			break
		}
	}

	endOfOpts := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "--":
				endOfOpts = true
				continue
			case arg == "-h" || arg == "--help":
				printClaimUsage(deps.Stdout)
				return opts, 0
			case arg == "--next":
				opts.nextMode = true
				continue
			case arg == "--worktree":
				opts.useWorktree = true
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					_, _, refErr := ParseRef(args[i+1], "")
					if refErr != nil || hasNextFlag || opts.issueArg != "" {
						opts.worktreeDir = args[i+1]
						i++
					}
				}
				continue
			case strings.HasPrefix(arg, "--worktree="):
				val := strings.TrimPrefix(arg, "--worktree=")
				if strings.TrimSpace(val) == "" {
					fmt.Fprintln(deps.Stderr, "slophound claim: --worktree= requires a directory path")
					return opts, 2
				}
				opts.useWorktree = true
				opts.worktreeDir = val
				continue
			case arg == "--sweep-cooldown":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --sweep-cooldown requires a value")
					return opts, 2
				}
				d, err := parseSweepCooldown(args[i+1])
				if err != nil {
					fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
					return opts, 2
				}
				opts.sweepCooldown = d
				i++
				continue
			case strings.HasPrefix(arg, "--sweep-cooldown="):
				d, err := parseSweepCooldown(strings.TrimPrefix(arg, "--sweep-cooldown="))
				if err != nil {
					fmt.Fprintf(deps.Stderr, "slophound claim: %v\n", err)
					return opts, 2
				}
				opts.sweepCooldown = d
				continue
			case arg == "--no-sweep":
				opts.noSweep = true
				continue
			case arg == "--resume":
				opts.resume = true
				continue
			case arg == "--local":
				opts.localMode = true
				continue
			case arg == "--type":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --type requires a value")
					return opts, 2
				}
				opts.branchType = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--type="):
				opts.branchType = strings.TrimPrefix(arg, "--type=")
				continue
			case arg == "--slug":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --slug requires a value")
					return opts, 2
				}
				opts.explicitSlug = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--slug="):
				opts.explicitSlug = strings.TrimPrefix(arg, "--slug=")
				continue
			case arg == "--agent":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --agent requires a value")
					return opts, 2
				}
				opts.agentName = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--agent="):
				opts.agentName = strings.TrimPrefix(arg, "--agent=")
				continue
			case arg == "--base":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --base requires a value")
					return opts, 2
				}
				opts.baseBranch = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--base="):
				opts.baseBranch = strings.TrimPrefix(arg, "--base=")
				continue
			case arg == "--now":
				if i+1 >= len(args) {
					fmt.Fprintln(deps.Stderr, "slophound claim: --now requires a value")
					return opts, 2
				}
				opts.nowArg = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--now="):
				opts.nowArg = strings.TrimPrefix(arg, "--now=")
				continue
			case arg == "--repo" || arg == "-R":
				if i+1 >= len(args) {
					fmt.Fprintf(deps.Stderr, "slophound claim: %s requires a value\n", arg)
					return opts, 2
				}
				opts.explicitRepo = args[i+1]
				i++
				continue
			case strings.HasPrefix(arg, "--repo="):
				opts.explicitRepo = strings.TrimPrefix(arg, "--repo=")
				continue
			case strings.HasPrefix(arg, "-"):
				fmt.Fprintf(deps.Stderr, "slophound claim: unknown option: %s\n", arg)
				return opts, 2
			}
		}

		if opts.issueArg == "" {
			opts.issueArg = arg
		} else {
			fmt.Fprintf(deps.Stderr, "slophound claim: unexpected argument: %s\n", arg)
			return opts, 2
		}
	}
	return opts, -1
}

func canClaimIssue(iss Issue) (bool, string) {
	var assignees []string
	for _, a := range iss.Assignees {
		if a.Login != "" {
			assignees = append(assignees, a.Login)
		}
	}
	if len(assignees) > 0 {
		return false, "already assigned to " + strings.Join(assignees, ", ")
	}
	var labels []string
	hasReady := false
	for _, l := range iss.Labels {
		if l.Name != "" {
			labels = append(labels, l.Name)
			if l.Name == "status:ready" {
				hasReady = true
			}
		}
	}
	if !hasReady {
		lblStr := "none"
		if len(labels) > 0 {
			lblStr = strings.Join(labels, ", ")
		}
		return false, "missing status:ready label (labels: " + lblStr + ")"
	}
	return true, "ok"
}

func hasLabel(iss Issue, name string) bool {
	for _, l := range iss.Labels {
		if l.Name == name {
			return true
		}
	}
	return false
}

func deriveSlug(title, branchType string, issueNum int) (string, error) {
	prefix := fmt.Sprintf("%s/%d-", branchType, issueNum)
	maxSlugLen := 60 - len(prefix)
	if maxSlugLen < 1 {
		return "", fmt.Errorf("branch prefix %s exceeds 60 chars", prefix)
	}

	stripped := titlePrefixRe.ReplaceAllString(strings.TrimSpace(title), "")
	slug := nonSlugRe.ReplaceAllString(strings.ToLower(stripped), "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > maxSlugLen {
		slug = strings.TrimRight(slug[:maxSlugLen], "-")
	}
	if slug == "" {
		fallback := "task"
		if len(fallback) > maxSlugLen {
			fallback = strings.TrimRight(fallback[:maxSlugLen], "-")
		}
		if fallback == "" {
			fallback = "t"
		}
		slug = fallback
	}
	return slug, nil
}

func printClaimUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound claim (<N> | --next) [options]

Options:
  --next                       Pick highest-priority unassigned status:ready issue (shuffled within tier)
  --worktree [<dir>]           Create isolated git worktree (.slophound/worktrees/<N>-<slug> or <dir>)
  --sweep-cooldown <duration>  Skip pre-claim sweep within cooldown (default 5m)
  --type <type>                Branch prefix (feat|fix|refactor|perf|test|docs|build|ci|chore|revert; default feat)
  --slug <slug>                Explicit kebab-case branch slug (derived from issue title if omitted)
  --agent <name>               Agent label recorded in Claimed-By comment (default slophound)
  --base <branch>              Base branch to branch from (default main)
  --no-sweep                   Skip initial stale-lease sweep
  --resume                     Check out existing local/remote branch instead of creating a new one
  --local                      Force local .slophound/board.json mode
  --now <ISO8601>              Override current UTC timestamp
  --repo <owner/repo>          Target GitHub repository (defaults to origin remote)
  -h, --help                   Show claim usage
`)
}
