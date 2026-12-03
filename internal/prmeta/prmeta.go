package prmeta

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	prTitleRe       = regexp.MustCompile(`^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)(\([a-z0-9._/-]+\))?: (.+)$`)
	issueLinkRe     = regexp.MustCompile(`(?im)\b(?:Closes|Refs)\s+#[0-9]+\b`)
	htmlCommentRe   = regexp.MustCompile(`(?s)<!--.*?-->`)
	onlyIssueLinkRe = regexp.MustCompile(`(?i)^\s*(?:Closes|Refs)\s+#[0-9]+\s*$`)
	placeholderRe   = regexp.MustCompile(`<[^>\n]+>`)
)

var requiredVerificationKeys = []string{
	"RAN",
	"RESULT",
	"TESTS",
	"SEEDS",
	"NOT RUN",
}

// Options configures a `pr-meta` validation run.
type Options struct {
	Title       string
	Branch      string
	Body        string
	BaseRef     string
	HeadRef     string
	RangeSpec   string
	RepoDir     string
	CheckOwners bool
}

// CodeownersHit represents a changed path matching a CODEOWNERS rule.
type CodeownersHit struct {
	Path   string
	Rule   string
	Owners string
}

// RunPRMeta parses `slophound pr-meta` arguments and validates PR metadata.
func RunPRMeta(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var title, branch, bodyFile, bodyText, baseRef, headRef, rangeSpec string
	hasBodyArg := 0
	repoDir := "."
	repoDirSet := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printPRMetaUsage(stdout)
			return 0
		case arg == "--title":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --title requires a value")
				return 2
			}
			title = args[i+1]
			i++
		case strings.HasPrefix(arg, "--title="):
			title = strings.TrimPrefix(arg, "--title=")
		case arg == "--branch":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --branch requires a value")
				return 2
			}
			branch = args[i+1]
			i++
		case strings.HasPrefix(arg, "--branch="):
			branch = strings.TrimPrefix(arg, "--branch=")
		case arg == "--body-file":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --body-file requires a value")
				return 2
			}
			bodyFile = args[i+1]
			hasBodyArg = 1
			i++
		case strings.HasPrefix(arg, "--body-file="):
			bodyFile = strings.TrimPrefix(arg, "--body-file=")
			hasBodyArg = 1
		case arg == "--body":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --body requires a value")
				return 2
			}
			bodyText = args[i+1]
			hasBodyArg = 2
			i++
		case strings.HasPrefix(arg, "--body="):
			bodyText = strings.TrimPrefix(arg, "--body=")
			hasBodyArg = 2
		case arg == "--base":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --base requires a value")
				return 2
			}
			baseRef = args[i+1]
			i++
		case strings.HasPrefix(arg, "--base="):
			baseRef = strings.TrimPrefix(arg, "--base=")
		case arg == "--head":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --head requires a value")
				return 2
			}
			headRef = args[i+1]
			i++
		case strings.HasPrefix(arg, "--head="):
			headRef = strings.TrimPrefix(arg, "--head=")
		case arg == "--range":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --range requires a value")
				return 2
			}
			rangeSpec = args[i+1]
			i++
		case strings.HasPrefix(arg, "--range="):
			rangeSpec = strings.TrimPrefix(arg, "--range=")
		case arg == "--repo-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "slophound pr-meta: --repo-dir requires a value")
				return 2
			}
			repoDir = args[i+1]
			repoDirSet = true
			i++
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
			repoDirSet = true
		default:
			fmt.Fprintf(stderr, "slophound pr-meta: unknown option: %s\n", arg)
			return 2
		}
	}

	if title == "" {
		fmt.Fprintln(stderr, "slophound pr-meta: --title is required")
		return 2
	}
	if branch == "" {
		fmt.Fprintln(stderr, "slophound pr-meta: --branch is required")
		return 2
	}

	var body string
	switch hasBodyArg {
	case 1:
		if bodyFile == "-" {
			if stdin == nil {
				stdin = os.Stdin
			}
			b, err := io.ReadAll(stdin)
			if err != nil {
				fmt.Fprintf(stderr, "slophound pr-meta: read stdin: %v\n", err)
				return 2
			}
			body = string(b)
		} else {
			info, err := os.Stat(bodyFile)
			if err != nil || info.IsDir() {
				fmt.Fprintf(stderr, "slophound pr-meta: --body-file not found: %s\n", bodyFile)
				return 2
			}
			b, err := os.ReadFile(bodyFile)
			if err != nil {
				fmt.Fprintf(stderr, "slophound pr-meta: read %s: %v\n", bodyFile, err)
				return 2
			}
			body = string(b)
		}
	case 2:
		body = bodyText
	default:
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "slophound pr-meta: read stdin: %v\n", err)
			return 2
		}
		body = string(b)
	}

	errs := ValidateMetadata(title, branch, body)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(stderr, "slophound pr-meta: %s\n", e)
		}
		return 1
	}

	if baseRef != "" || headRef != "" || rangeSpec != "" || repoDirSet {
		diffOpts := gitdiff.Options{
			RepoDir:   repoDir,
			BaseRef:   baseRef,
			HeadRef:   headRef,
			RangeSpec: rangeSpec,
		}
		cfg, cfgErr := config.Load(repoDir)
		if cfgErr != nil {
			fmt.Fprintf(stderr, "slophound pr-meta: load config: %v\n", cfgErr)
			return 2
		}
		if cfg.RequireUIEvidence && len(cfg.UIPaths) > 0 {
			diffRes, err := gitdiff.Inspect(diffOpts)
			if err != nil {
				fmt.Fprintf(stderr, "slophound pr-meta: inspect diff for ui_paths: %v\n", err)
				return 2
			}
			var changed []string
			seenChanged := make(map[string]bool)
			for _, e := range diffRes.Entries {
				if e.Path != "" && !seenChanged[e.Path] {
					seenChanged[e.Path] = true
					changed = append(changed, e.Path)
				}
				if e.PreviousPath != "" && !seenChanged[e.PreviousPath] {
					seenChanged[e.PreviousPath] = true
					changed = append(changed, e.PreviousPath)
				}
			}
			if uiErrs := ValidateUIEvidence(body, changed, cfg); len(uiErrs) > 0 {
				for _, e := range uiErrs {
					fmt.Fprintf(stderr, "slophound pr-meta: %s\n", e)
				}
				return 1
			}
		}
		hits := FindCodeownersHits(diffOpts)
		for _, hit := range hits {
			fmt.Fprintf(stdout, "slophound pr-meta: NOTE: CODEOWNERS review required for %s (rule: %s, owners: %s)\n", hit.Path, hit.Rule, hit.Owners)
		}
	}

	fmt.Fprintln(stdout, "slophound pr-meta: validation passed")
	return 0
}

// ValidateMetadata checks PR branch, conventional title, issue links, summary, and verification block.
func ValidateMetadata(title, branch, body string) []string {
	body = strings.TrimPrefix(body, "\xef\xbb\xbf")
	var errs []string

	if !board.IsValidBranchName(branch) {
		errs = append(errs, "branch must match <type>/[N-]<kebab-slug> and be <= 60 characters")
	}

	mTitle := prTitleRe.FindStringSubmatch(title)
	if mTitle == nil {
		errs = append(errs, "title must follow conventional format: <type>[(scope)]: <subject>")
	} else {
		if utf8.RuneCountInString(title) > 72 {
			errs = append(errs, fmt.Sprintf("title length %d exceeds 72 characters", utf8.RuneCountInString(title)))
		}
		if strings.HasSuffix(title, ".") {
			errs = append(errs, "title must not end with a trailing period")
		}
		if strings.TrimSpace(mTitle[3]) == "" {
			errs = append(errs, "title subject must not be empty")
		}
		if mTitle[1] == "feat" || mTitle[1] == "fix" {
			if !issueLinkRe.MatchString(body) {
				errs = append(errs, fmt.Sprintf("%s PR must link an issue with Closes #<N> or Refs #<N>", mTitle[1]))
			}
		}
	}

	summarySec, hasSummary := extractH2Section(body, "Summary")
	if !hasSummary {
		errs = append(errs, "PR body must contain a ## Summary section")
	} else {
		cleaned := htmlCommentRe.ReplaceAllString(summarySec, "")
		hasContent := false
		for _, ln := range strings.Split(cleaned, "\n") {
			st := strings.TrimSpace(ln)
			if st != "" && !onlyIssueLinkRe.MatchString(st) {
				hasContent = true
				break
			}
		}
		if !hasContent {
			errs = append(errs, "## Summary must contain non-empty description text (not only placeholders)")
		}
	}

	verifSec, hasVerif := extractH2Section(body, "Verification")
	if !hasVerif {
		errs = append(errs, "PR body must contain a ## Verification section")
	} else {
		found := make(map[string]string, len(requiredVerificationKeys))
		for _, rawLn := range strings.Split(verifSec, "\n") {
			stripped := strings.TrimSpace(rawLn)
			for _, key := range requiredVerificationKeys {
				prefix := key + ":"
				if strings.HasPrefix(stripped, prefix) {
					found[key] = strings.TrimSpace(strings.TrimPrefix(stripped, prefix))
				}
			}
		}
		for _, key := range requiredVerificationKeys {
			val, ok := found[key]
			if !ok {
				errs = append(errs, fmt.Sprintf("## Verification missing %s: line", key))
			} else if val == "" {
				errs = append(errs, fmt.Sprintf("## Verification %s: value must not be empty", key))
			} else if placeholderRe.MatchString(val) {
				errs = append(errs, fmt.Sprintf("## Verification %s: contains unfilled <...> placeholder", key))
			}
		}
	}

	return errs
}

func extractH2Section(md, headingName string) (string, bool) {
	target := regexp.MustCompile(`^##\s+` + regexp.QuoteMeta(headingName) + `\s*$`)
	nextH2 := regexp.MustCompile(`^##\s+`)
	inSection := false
	var collected []string
	for _, raw := range strings.Split(md, "\n") {
		ln := strings.TrimRight(raw, "\r")
		if !inSection {
			if target.MatchString(strings.TrimSpace(ln)) {
				inSection = true
			}
			continue
		}
		if nextH2.MatchString(ln) {
			break
		}
		collected = append(collected, ln)
	}
	if !inSection {
		return "", false
	}
	return strings.Join(collected, "\n"), true
}

func printPRMetaUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound pr-meta --title <title> --branch <branch> [--body-file <file> | --body <text>] [options]

Options:
  --title <title>      Pull request title (required)
  --branch <branch>    Source branch name (required)
  --body-file <file>   Path to PR body markdown file, or '-' for stdin
  --body <text>        Inline PR body markdown text
  --base <ref>         Base ref for CODEOWNERS path check
  --head <ref>         Head ref for CODEOWNERS path check
  --range <range>      Explicit git diff range for CODEOWNERS path check
  --repo-dir <dir>     Repository directory (default '.')
  -h, --help           Show pr-meta usage
`)
}
