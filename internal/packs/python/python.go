package python

import (
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/slop"
)

// Pack implements Python anti-slop and security guardrails.
type Pack struct{}

// New returns a new Python pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier.
func (p *Pack) Name() string {
	return "python"
}

// Detect reports whether Python project marker files exist in repoDir.
func (p *Pack) Detect(repoDir string) bool {
	return packs.FileExists(repoDir, "pyproject.toml") ||
		packs.FileExists(repoDir, "setup.py") ||
		packs.FileExists(repoDir, "requirements.txt")
}

var (
	pySubprocessCallRe = regexp.MustCompile(`\bsubprocess\.(?:run|Popen|call|check_call|check_output|getoutput|getstatusoutput)\s*\(`)
	pyShellTrueRe      = regexp.MustCompile(`\bshell\s*=\s*True\b`)
	pyEvalRe           = regexp.MustCompile(`(?:^|[^.\w])eval\s*\(`)
	pyExecRe           = regexp.MustCompile(`(?:^|[^.\w])exec\s*\(`)
	pyPickleLoadsRe    = regexp.MustCompile(`\bpickle\.loads?\s*\(`)
	pyYamlLoadRe       = regexp.MustCompile(`\byaml\.load\s*\(`)
	pySafeLoaderRe     = regexp.MustCompile(`\bLoader\s*=\s*(?:yaml\.)?C?SafeLoader\b`)
	pyDefStartRe       = regexp.MustCompile(`^\s*(?:async\s+)?def\s+[A-Za-z_]\w*\s*\(`)
	pyMutableDefaultRe = regexp.MustCompile(`=\s*(?:\[\s*\]|\{\s*\})`)
	pyWildcardImportRe = regexp.MustCompile(`^\s*from\s+[A-Za-z0-9_.]+\s+import\s+\*(?:\s|$|#)`)
	pyExecuteOpenRe    = regexp.MustCompile(`\.execute(?:many)?\s*\(`)
	pyFstringSQLRe     = regexp.MustCompile(`(?i)\.execute(?:many)?\s*\(\s*f["']{1,3}\s*(?:SELECT|INSERT|UPDATE|DELETE)\b`)
	pyFstringSQLArgRe  = regexp.MustCompile(`(?i)^\s*f["']{1,3}\s*(?:SELECT|INSERT|UPDATE|DELETE)\b`)
)

// Check scans newly added Python lines for security and correctness issues.
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	if ctx.Diff == nil {
		return nil
	}
	var findings []packs.Finding
	lines := ctx.Diff.AddedLines
	inDefSig := false
	defPath := ""
	defLastLine := 0

	for i, al := range lines {
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) {
			continue
		}
		base := path.Base(norm)
		if !strings.HasSuffix(strings.ToLower(base), ".py") {
			inDefSig = false
			continue
		}

		noComment := slop.StripHashComments(al.Text)
		noStr := slop.StripQuotedLiterals(noComment)

		// Track multi-line `def` parameter signatures in the same file.
		if al.Path != defPath || al.Line != defLastLine+1 {
			inDefSig = false
		}
		if pyDefStartRe.MatchString(noComment) {
			inDefSig = true
			defPath = al.Path
			defLastLine = al.Line
		} else if inDefSig {
			defLastLine = al.Line
		}

		// 1. PY-SHELL-INJECT.
		if pySubprocessCallRe.MatchString(noComment) {
			if hasArgInCall(ctx.RepoDir, lines, i, pySubprocessCallRe, pyShellTrueRe, 20) {
				if !packs.IsSuppressed(ctx, i, "PY-SHELL-INJECT") {
					findings = append(findings, packs.Finding{
						RuleID:   "PY-SHELL-INJECT",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "subprocess call with shell=True enables shell injection",
					})
				}
			}
		}

		// 2. PY-UNSAFE-EVAL.
		if msg := matchUnsafeEval(ctx.RepoDir, lines, i, noStr); msg != "" {
			if !packs.IsSuppressed(ctx, i, "PY-UNSAFE-EVAL") {
				findings = append(findings, packs.Finding{
					RuleID:   "PY-UNSAFE-EVAL",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  msg,
				})
			}
		}

		// 3. PY-MUTABLE-DEFAULT.
		if inDefSig {
			sigPart := noStr
			if idx := strings.Index(sigPart, "):"); idx >= 0 {
				sigPart = sigPart[:idx+1]
				inDefSig = false
			} else if idx := strings.Index(sigPart, ")->"); idx >= 0 {
				sigPart = sigPart[:idx+1]
				inDefSig = false
			} else if idx := strings.Index(sigPart, ") ->"); idx >= 0 {
				sigPart = sigPart[:idx+1]
				inDefSig = false
			}
			if pyMutableDefaultRe.MatchString(sigPart) {
				if !packs.IsSuppressed(ctx, i, "PY-MUTABLE-DEFAULT") {
					findings = append(findings, packs.Finding{
						RuleID:   "PY-MUTABLE-DEFAULT",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "mutable default argument ([] or {}) is shared across calls; use None",
					})
				}
			}
			if strings.Contains(noStr, "):") || strings.Contains(noStr, ") ->") || strings.Contains(noStr, ")->") {
				inDefSig = false
			}
		}

		// 4. PY-WILDCARD-IMPORT (non-__init__.py).
		if base != "__init__.py" && pyWildcardImportRe.MatchString(noComment) {
			if !packs.IsSuppressed(ctx, i, "PY-WILDCARD-IMPORT") {
				findings = append(findings, packs.Finding{
					RuleID:   "PY-WILDCARD-IMPORT",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "wildcard import obscures module namespace; import explicit names",
				})
			}
		}

		// 5. PY-FSTRING-SQL.
		if isFstringSQL(lines, i, noComment) {
			if !packs.IsSuppressed(ctx, i, "PY-FSTRING-SQL") {
				findings = append(findings, packs.Finding{
					RuleID:   "PY-FSTRING-SQL",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "f-string SQL passed to execute() enables SQL injection; use bound parameters",
				})
			}
		}
	}

	return findings
}

func matchUnsafeEval(repoDir string, lines []gitdiff.AddedLine, idx int, noStr string) string {
	switch {
	case pyEvalRe.MatchString(noStr):
		return "unsafe eval() call on dynamic input"
	case pyExecRe.MatchString(noStr):
		return "unsafe exec() call on dynamic input"
	case pyPickleLoadsRe.MatchString(noStr):
		return "unsafe pickle deserialization can execute arbitrary code"
	case pyYamlLoadRe.MatchString(noStr):
		if !hasArgInCall(repoDir, lines, idx, pyYamlLoadRe, pySafeLoaderRe, 12) {
			return "yaml.load() without Loader=SafeLoader allows arbitrary code execution"
		}
	}
	return ""
}

func hasArgInCall(repoDir string, lines []gitdiff.AddedLine, startIdx int, callRe, argRe *regexp.Regexp, maxLookahead int) bool {
	cur := lines[startIdx]
	line0NoStr := slop.StripQuotedLiterals(slop.StripHashComments(cur.Text))
	loc := callRe.FindStringIndex(line0NoStr)
	startOffset := 0
	if loc != nil && loc[1] > 0 {
		startOffset = loc[1] - 1
	}

	scanCallWindow := func(fetchLine func(idx int) (string, bool), firstIdx, limitIdx int) (matched bool, sawEnd bool) {
		depth := 0
		started := false
		for idx := firstIdx; idx < limitIdx; idx++ {
			raw, ok := fetchLine(idx)
			if !ok {
				break
			}
			noStr := slop.StripQuotedLiterals(slop.StripHashComments(raw))
			scanFrom := 0
			if idx == firstIdx && startOffset < len(noStr) {
				scanFrom = startOffset
			}
			slice := noStr[scanFrom:]
			bound := len(slice)
			sawClose := false
			for k := 0; k < len(slice); k++ {
				if slice[k] == '(' {
					depth++
					started = true
				} else if slice[k] == ')' && started {
					depth--
					if depth <= 0 {
						bound = k
						sawClose = true
						break
					}
				}
			}
			if argRe.MatchString(slice[:bound]) {
				return true, true
			}
			if sawClose {
				return false, true
			}
		}
		return false, false
	}

	limit := startIdx + maxLookahead
	if limit > len(lines) {
		limit = len(lines)
	}
	if matched, sawEnd := scanCallWindow(func(idx int) (string, bool) {
		if lines[idx].Path != cur.Path {
			return "", false
		}
		if idx > startIdx && lines[idx].Line != lines[idx-1].Line+1 {
			return "", false
		}
		return lines[idx].Text, true
	}, startIdx, limit); matched || sawEnd {
		return matched
	}

	if fileLines, ok := slop.ReadRepoLines(repoDir, cur.Path); ok && cur.Line >= 1 && cur.Line <= len(fileLines) {
		dLimit := cur.Line - 1 + maxLookahead
		if dLimit > len(fileLines) {
			dLimit = len(fileLines)
		}
		matched, _ := scanCallWindow(func(idx int) (string, bool) {
			return fileLines[idx], true
		}, cur.Line-1, dLimit)
		return matched
	}
	return false
}

func isFstringSQL(lines []gitdiff.AddedLine, idx int, noComment string) bool {
	if pyFstringSQLRe.MatchString(noComment) {
		return true
	}
	if !pyExecuteOpenRe.MatchString(noComment) {
		return false
	}
	if idx+1 < len(lines) {
		next := lines[idx+1]
		if next.Path == lines[idx].Path && next.Line == lines[idx].Line+1 {
			nextNoComment := slop.StripHashComments(next.Text)
			if pyFstringSQLArgRe.MatchString(nextNoComment) {
				return true
			}
		}
	}
	return false
}
