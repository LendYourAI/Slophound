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
			if hasArgInCall(ctx.RepoDir, lines, i, pyShellTrueRe, 20) {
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
		if !hasArgInCall(repoDir, lines, idx, pySafeLoaderRe, 12) {
			return "yaml.load() without Loader=SafeLoader allows arbitrary code execution"
		}
	}
	return ""
}

func hasArgInCall(repoDir string, lines []gitdiff.AddedLine, startIdx int, re *regexp.Regexp, maxLookahead int) bool {
	cur := lines[startIdx]
	depth := 0
	started := false
	for j := startIdx; j < len(lines) && j < startIdx+maxLookahead; j++ {
		if lines[j].Path != cur.Path {
			break
		}
		if j > startIdx && lines[j].Line != lines[j-1].Line+1 {
			break
		}
		txt := slop.StripHashComments(lines[j].Text)
		if re.MatchString(txt) {
			return true
		}
		noStr := slop.StripQuotedLiterals(txt)
		for k := 0; k < len(noStr); k++ {
			if noStr[k] == '(' {
				depth++
				started = true
			} else if noStr[k] == ')' && started {
				depth--
				if depth <= 0 {
					return false
				}
			}
		}
	}
	// Fallback to disk file context if call spans unchanged context lines on disk.
	if fileLines, ok := slop.ReadRepoLines(repoDir, cur.Path); ok && cur.Line >= 1 && cur.Line <= len(fileLines) {
		depth = 0
		started = false
		limit := cur.Line - 1 + maxLookahead
		if limit > len(fileLines) {
			limit = len(fileLines)
		}
		for ln := cur.Line - 1; ln < limit; ln++ {
			txt := slop.StripHashComments(fileLines[ln])
			if re.MatchString(txt) {
				return true
			}
			noStr := slop.StripQuotedLiterals(txt)
			for k := 0; k < len(noStr); k++ {
				if noStr[k] == '(' {
					depth++
					started = true
				} else if noStr[k] == ')' && started {
					depth--
					if depth <= 0 {
						return false
					}
				}
			}
		}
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
