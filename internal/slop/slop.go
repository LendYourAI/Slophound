package slop

import (
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"regexp"
	"strings"
)

// Finding represents a single universal anti-slop rule violation.
type Finding struct {
	RuleID   string
	Severity string
	Path     string
	Line     int
	Message  string
}

// DefaultMaxFunctionLines is the default maximum line count for a newly added function.
const DefaultMaxFunctionLines = 150

// DefaultMaxJSXComponentLines is the default maximum line count for newly added
// functions/components in .tsx, .jsx, and .svelte files.
const DefaultMaxJSXComponentLines = 250

// Options configures ScanWithOptions behavior.
type Options struct {
	RepoDir     string
	CustomRules []CustomRuleSpec
	GlobMatcher func(glob, path string) bool
	// MaxFunctionLines sets the SLOP-MEGA-FUNC threshold; values <= 0 default to 150
	// unless DisableMaxFunctionLines is true.
	MaxFunctionLines        int
	DisableMaxFunctionLines bool
	// MaxJSXComponentLines sets the SLOP-MEGA-FUNC threshold for .tsx, .jsx, and
	// .svelte files; values <= 0 default to 250 unless DisableMaxJSXComponentLines is true.
	MaxJSXComponentLines        int
	DisableMaxJSXComponentLines bool
	// Fast runs only SLOP-CONFLICT, SLOP-STUB, SLOP-SILENCE, and SLOP-DEBUG
	// while skipping clone, mega-function, config-tamper, custom, and dependency checks.
	Fast bool
}

var (
	// Construct conflict regexes without literal 7-char markers so self-scans stay clean.
	conflictStartRe = regexp.MustCompile("^<{7}(?:\\s|$)")
	conflictMidRe   = regexp.MustCompile("^={7}$")
	conflictEndRe   = regexp.MustCompile("^>{7}(?:\\s|$)")

	stubSlashOmitRe       = regexp.MustCompile(`(?i)(?:^|\s)//\s*\.{3,}\s*(?:existing|rest\s+of)\b`)
	stubHashOmitRe        = regexp.MustCompile(`(?i)(?:^|\s)#\s*\.{3,}\s*(?:existing|rest\s+of)\b`)
	stubBlockOmitRe       = regexp.MustCompile(`(?i)/\*\s*\.{3,}(?:\s+(?:existing|rest\s+of|omitted|unchanged|more|code|file|methods?|functions?)[^*]*)?\s*\*/`)
	stubTodoImplRe        = regexp.MustCompile(`(?i)(?://|#|/\*\*?|\*)\s*(?:TODO|FIXME)\s*:\s*implement\b`)
	stubPassPlaceholderRe = regexp.MustCompile(`(?i)^\s*pass\s+#.*\bplaceholder\b`)
	stubThrowNotImplRe    = regexp.MustCompile(`(?i)\bthrow\s+new\s+Error\s*\(\s*["'\x60]not\s+implemented[^"'\x60]*["'\x60]\s*\)`)
	stubPyNotImplRe       = regexp.MustCompile(`\braise\s+NotImplementedError(?:\s*\([^)]*\))?(?:\s|$|#)`)

	pyAbstractDecRe = regexp.MustCompile(`^\s*@(?:abc\.)?abstractmethod\b`)
	pyDefRe         = regexp.MustCompile(`^\s*(?:async\s+)?def\s+`)
	pyClassRe       = regexp.MustCompile(`^\s*class\s+([A-Za-z_]\w*)(?:\s*\(([^)]*)\))?\s*:`)

	silenceTSRe       = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*@(ts-ignore|ts-nocheck)\b(.*)$`)
	silenceESLintRe   = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*(eslint-disable(?:-next-line|-line)?)\b(.*)$`)
	silenceBiomeRe    = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*biome-ignore\b(.*)$`)
	silenceTypeIgnRe  = regexp.MustCompile(`(?i)(?:^|\s)#\s*type:\s*ignore\b(.*)$`)
	silenceNoqaRe     = regexp.MustCompile(`(?i)(?:^|\s)#\s*noqa\b(.*)$`)
	silenceNolintRe   = regexp.MustCompile(`(?i)(?:^|\s)//\s*nolint\b(.*)$`)
	silenceRustAllRe  = regexp.MustCompile(`#\[allow\(warnings\)\](.*)$`)
	silencePHPIgnRe   = regexp.MustCompile(`(?i)(?:^|\s)(?://|/\*\*?|\*)\s*@(phpstan-ignore(?:-next-line|-line)?|psalm-suppress)\b(.*)$`)
	silenceReasonWord = regexp.MustCompile(`[A-Za-z0-9]`)
	eslintReasonRe    = regexp.MustCompile(`--\s*\S+`)
	biomeReasonRe     = regexp.MustCompile(`(?::|--)\s*[A-Za-z0-9]`)
	typeIgnCodeRe     = regexp.MustCompile(`^\s*\[[^\]]*\S[^\]]*\]`)
	noqaCodeRe        = regexp.MustCompile(`^\s*(?::\s*)?[A-Za-z][A-Za-z0-9_,-]*`)
	nolintJustifyRe   = regexp.MustCompile(`(?://|--)\s*\S+|/\*.*\S.*\*/`)
	rustJustifyRe     = regexp.MustCompile(`(?://|--)\s*\S+|/\*.*\S.*\*/`)
	phpJustifyRe      = regexp.MustCompile(`(?:--|//)\s*\S+|\([^)]*\S[^)]*\)`)

	testSkipJSRe   = regexp.MustCompile(`\b(?:it|test|describe)\.skip\s*\(|\b(?:xit|xdescribe)\s*\(`)
	testSkipPyRe   = regexp.MustCompile(`@(?:pytest\.mark\.skip|unittest\.skip)(?:\b|\()`)
	testSkipGoRe   = regexp.MustCompile(`\bt\.Skip\s*\(`)
	testSkipRustRe = regexp.MustCompile(`#\[ignore(?:\s*\]|\s*=)`)
	testSkipPHPRe  = regexp.MustCompile(`->markTestSkipped\s*\(`)

	swallowCatchSingleRe  = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\)\s*)?\{\s*\}`)
	swallowCatchOpenRe    = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\)\s*)?\{\s*(?://.*)?$`)
	swallowCloseBraceRe   = regexp.MustCompile(`^\s*\}\s*;?\s*(?://.*)?$`)
	swallowExceptSingleRe = regexp.MustCompile(`^\s*except(?:\s+[^:#\n]+)?\s*:\s*(?:pass|\.\.\.)\s*(?:#.*)?$`)
	swallowExceptOpenRe   = regexp.MustCompile(`^\s*except(?:\s+[^:#\n]+)?\s*:\s*(?:#.*)?$`)
	swallowPassOnlyRe     = regexp.MustCompile(`^\s*(?:pass|\.\.\.)\s*(?:#.*)?$`)

	debugDebuggerRe   = regexp.MustCompile(`\bdebugger\s*;|^\s*debugger\s*$`)
	debugBreakpointRe = regexp.MustCompile(`\bbreakpoint\s*\(`)
	debugPdbRe        = regexp.MustCompile(`\bpdb\.set_trace\s*\(`)
	debugPryRe        = regexp.MustCompile(`\bbinding\.pry\b`)
	debugVarDumpRe    = regexp.MustCompile(`\bvar_dump\s*\(`)
	debugDDRe         = regexp.MustCompile(`(?:^|[^.\w$])dd\s*\(`)

	narrationRe = regexp.MustCompile(`(?i)(?:^|\s)(?://|#|\*)\s*(?:added\s+(?:in\s+pr|for\s+(?:issue\s*)?#)|removed\s+(?:old|unused|legacy|in\s+pr)|updated\s+(?:for\s+(?:issue\s*)?#|in\s+pr)|fixed\s+(?:old\s+bug|bug\s*#|in\s+pr)|previously\s+(?:did|was|used|returned|had)|changed\s+(?:in\s+pr|from\s+old))\b`)
)

// Scan inspects newly added diff lines for universal anti-slop patterns.
func Scan(res *gitdiff.DiffResult) []Finding {
	return ScanWithOptions(res, Options{})
}

// ScanWithOptions inspects newly added diff lines with optional repository context.
func ScanWithOptions(res *gitdiff.DiffResult, opts Options) []Finding {
	if res == nil {
		return nil
	}
	findings := scanLinesWithRepo(res.AddedLines, opts.RepoDir, opts.Fast)
	if opts.Fast {
		return findings
	}
	findings = append(findings, scanConfigTamper(res.AddedLines, opts.RepoDir)...)
	findings = append(findings, scanCustomRules(res.AddedLines, opts)...)
	findings = append(findings, scanDuplicateBlocks(res.AddedLines, opts.RepoDir)...)
	findings = append(findings, scanMegaFunctions(res.AddedLines, opts)...)
	findings = append(findings, scanLockfileDrift(res, opts.RepoDir)...)
	findings = append(findings, scanUntrustedDepSources(res.AddedLines, opts.RepoDir)...)
	return findings
}

// ScanLines inspects a slice of AddedLine records without disk context.
func ScanLines(lines []gitdiff.AddedLine) []Finding {
	return ScanLinesWithRepo(lines, "")
}

// ScanLinesWithRepo inspects AddedLine records, consulting repoDir when needed
// for preceding-line ignore comments or abstract Python class context.
func ScanLinesWithRepo(lines []gitdiff.AddedLine, repoDir string) []Finding {
	return scanLinesWithRepo(lines, repoDir, false)
}

func scanLinesWithRepo(lines []gitdiff.AddedLine, repoDir string, fast bool) []Finding {
	var findings []Finding

	for i := 0; i < len(lines); i++ {
		al := lines[i]
		norm := normalizePath(al.Path)
		if isTestdataPath(norm) {
			continue
		}

		// 1. SLOP-CONFLICT (unsuppressible).
		trimmedCR := strings.TrimRight(al.Text, "\r")
		if conflictStartRe.MatchString(trimmedCR) || conflictMidRe.MatchString(trimmedCR) || conflictEndRe.MatchString(trimmedCR) {
			findings = append(findings, Finding{
				RuleID:   "SLOP-CONFLICT",
				Severity: "error",
				Path:     al.Path,
				Line:     al.Line,
				Message:  "leftover merge conflict marker",
			})
		}

		// 2. SLOP-STUB (production paths only).
		if !isNonProdPathForStub(norm) {
			if msg := matchStub(al.Text, repoDir, lines, i); msg != "" {
				if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-STUB") {
					findings = append(findings, Finding{
						RuleID:   "SLOP-STUB",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  msg,
					})
				}
			}
		}

		// Skip prose/docs for code-oriented rules below.
		if isDocsPath(norm) {
			continue
		}

		// 3. SLOP-SILENCE.
		if msg := matchSilence(norm, al.Text); msg != "" {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-SILENCE") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-SILENCE",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  msg,
				})
			}
		}

		// 4. SLOP-TEST-SKIP.
		if !fast {
			if msg := matchTestSkip(norm, al.Text); msg != "" {
				if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-TEST-SKIP") {
					findings = append(findings, Finding{
						RuleID:   "SLOP-TEST-SKIP",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  msg,
					})
				}
			}
		}

		// 5. SLOP-SWALLOW (single-line and adjacent added-line pairs).
		if !fast {
			if msg := matchSwallow(lines, i); msg != "" {
				if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-SWALLOW") {
					findings = append(findings, Finding{
						RuleID:   "SLOP-SWALLOW",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  msg,
					})
				}
			}
		}

		// 6. SLOP-DEBUG (excluding fixtures and docs).
		if !isFixturesPath(norm) {
			if msg := matchDebug(norm, al.Text); msg != "" {
				if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-DEBUG") {
					findings = append(findings, Finding{
						RuleID:   "SLOP-DEBUG",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  msg,
					})
				}
			}
		}

		// 7. SLOP-NARRATION.
		if !fast && narrationRe.MatchString(al.Text) {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-NARRATION") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-NARRATION",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "commit-history narration comment; explain why in code instead",
				})
			}
		}
	}

	return findings
}

func matchStub(text, repoDir string, lines []gitdiff.AddedLine, idx int) string {
	if stubSlashOmitRe.MatchString(text) || stubHashOmitRe.MatchString(text) || stubBlockOmitRe.MatchString(text) {
		return "omission placeholder comment in production code"
	}
	if stubTodoImplRe.MatchString(text) {
		return "unfinished TODO/FIXME implement stub in production code"
	}
	if stubPassPlaceholderRe.MatchString(text) {
		return "placeholder pass statement in production code"
	}
	stripped := StripQuotedLiterals(text)
	if stubThrowNotImplRe.MatchString(text) {
		// Ensure throw new Error("Not implemented") is actual code, not inside a comment.
		noComment := StripLineComments(text)
		if stubThrowNotImplRe.MatchString(noComment) {
			return "unimplemented Error stub in production code"
		}
	}
	if stubPyNotImplRe.MatchString(stripped) {
		noComment := StripLineComments(text)
		if stubPyNotImplRe.MatchString(noComment) && !isPythonAbstractContext(repoDir, lines, idx) {
			return "raise NotImplementedError stub outside abstract base class or interface"
		}
	}
	return ""
}
