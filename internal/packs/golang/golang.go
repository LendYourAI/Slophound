package golang

import (
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/slop"
)

// Pack implements Go anti-slop and security guardrails.
type Pack struct{}

// New returns a new Go pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier matching config.DetectStacks.
func (p *Pack) Name() string {
	return "go"
}

// Detect reports whether go.mod exists in repoDir.
func (p *Pack) Detect(repoDir string) bool {
	return packs.FileExists(repoDir, "go.mod")
}

var (
	goQueryCallRe   = regexp.MustCompile(`\b(Query|QueryRow|QueryContext|QueryRowContext|Exec|ExecContext)\s*\(`)
	goIdentRe       = regexp.MustCompile(`\b[A-Za-z_]\w*\b`)
	goSprintfCallRe = regexp.MustCompile(`\bfmt\.Sprintf\s*\(`)
	goSprintfAssign = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*:?=\s*fmt\.Sprintf\s*\(`)
	goPanicRe       = regexp.MustCompile(`\bpanic\s*\(`)
	goTodoCtxRe     = regexp.MustCompile(`\bcontext\.TODO\s*\(`)
	goDefaultHTTPRe = regexp.MustCompile(`\bhttp\.DefaultClient\b`)
)

// Check scans newly added Go lines for SQL formatting, production panics,
// context.TODO(), and http.DefaultClient usage.
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	if ctx.Diff == nil {
		return nil
	}
	astFindings, astHandled := inspectFilesAST(ctx)
	findings := append([]packs.Finding(nil), astFindings...)
	lines := ctx.Diff.AddedLines
	sprintfVars := make(map[string]map[string]bool)

	for i, al := range lines {
		if astHandled[al.Path] {
			continue
		}
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) {
			continue
		}
		base := path.Base(norm)
		lowBase := strings.ToLower(base)
		if !strings.HasSuffix(lowBase, ".go") {
			continue
		}

		isTest := strings.HasSuffix(lowBase, "_test.go")
		noComment := slop.StripSlashSlashComments(al.Text)
		noStr := slop.StripQuotedLiterals(noComment)

		// Track assigned fmt.Sprintf variables per file for GO-SQL-SPRINTF.
		if m := goSprintfAssign.FindStringSubmatch(noStr); m != nil {
			if sprintfVars[al.Path] == nil {
				sprintfVars[al.Path] = make(map[string]bool)
			}
			sprintfVars[al.Path][m[1]] = true
		}

		// 1. GO-SQL-SPRINTF (non-test and test SQL query calls).
		if goQueryCallRe.MatchString(noStr) {
			if hasSprintfInSQLQuery(lines, i, noStr, sprintfVars[al.Path]) {
				if !packs.IsSuppressed(ctx, i, "GO-SQL-SPRINTF") {
					findings = append(findings, packs.Finding{
						RuleID:   "GO-SQL-SPRINTF",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "fmt.Sprintf used to construct SQL query; use parameterized placeholders",
					})
				}
			}
		}

		if isTest {
			continue
		}

		// 2. GO-PROD-PANIC (outside cmd/, main.go, *_test.go).
		if base != "main.go" && !packs.HasPathSegment(norm, "cmd") {
			if goPanicRe.MatchString(noStr) {
				if !packs.IsSuppressed(ctx, i, "GO-PROD-PANIC") {
					findings = append(findings, packs.Finding{
						RuleID:   "GO-PROD-PANIC",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "panic() in non-cmd production package; return an explicit error",
					})
				}
			}
		}

		// 3. GO-TODO-CONTEXT.
		if goTodoCtxRe.MatchString(noStr) {
			if !packs.IsSuppressed(ctx, i, "GO-TODO-CONTEXT") {
				findings = append(findings, packs.Finding{
					RuleID:   "GO-TODO-CONTEXT",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "context.TODO() left in non-test Go code; propagate caller context",
				})
			}
		}

		// 4. GO-DEFAULT-HTTP.
		if goDefaultHTTPRe.MatchString(noStr) {
			if !packs.IsSuppressed(ctx, i, "GO-DEFAULT-HTTP") {
				findings = append(findings, packs.Finding{
					RuleID:   "GO-DEFAULT-HTTP",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "http.DefaultClient lacks request timeouts; use a configured *http.Client",
				})
			}
		}
	}

	return findings
}

func hasSprintfInSQLQuery(lines []gitdiff.AddedLine, startIdx int, noStr string, fileVars map[string]bool) bool {
	// Combine up to 6 contiguous added lines in the same file to handle multi-line calls.
	var combined strings.Builder
	cur := lines[startIdx]
	depth := 0
	started := false

	for j := startIdx; j < len(lines) && j < startIdx+6; j++ {
		if lines[j].Path != cur.Path {
			break
		}
		if j > startIdx && lines[j].Line != lines[j-1].Line+1 {
			break
		}
		part := noStr
		if j > startIdx {
			part = slop.StripQuotedLiterals(slop.StripSlashSlashComments(lines[j].Text))
		}
		combined.WriteString(part)
		combined.WriteByte(' ')

		for k := 0; k < len(part); k++ {
			if part[k] == '(' {
				depth++
				started = true
			} else if part[k] == ')' && started {
				depth--
				if depth <= 0 {
					goto checkCombined
				}
			}
		}
	}

checkCombined:
	callText := combined.String()
	queryArg, ok := extractSQLQueryArg(callText)
	if !ok {
		return false
	}
	if goSprintfCallRe.MatchString(queryArg) {
		return true
	}
	if len(fileVars) == 0 {
		return false
	}
	for _, ident := range goIdentRe.FindAllString(queryArg, -1) {
		if fileVars[ident] {
			return true
		}
	}
	return false
}

// extractSQLQueryArg returns the SQL query expression argument of a database/sql
// Query/Exec call: argument 0 for Query/QueryRow/Exec, or argument 1 for *Context.
func extractSQLQueryArg(callText string) (string, bool) {
	loc := goQueryCallRe.FindStringSubmatchIndex(callText)
	if loc == nil {
		return "", false
	}
	methodName := callText[loc[2]:loc[3]]
	targetIdx := 0
	if strings.HasSuffix(methodName, "Context") {
		targetIdx = 1
	}

	openParen := loc[1] - 1
	depth := 0
	argStart := openParen + 1
	argIdx := 0
	for i := openParen + 1; i < len(callText); i++ {
		switch callText[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				if argIdx == targetIdx {
					return strings.TrimSpace(callText[argStart:i]), true
				}
				return "", false
			}
			depth--
		case ',':
			if depth == 0 {
				if argIdx == targetIdx {
					return strings.TrimSpace(callText[argStart:i]), true
				}
				argIdx++
				argStart = i + 1
			}
		}
	}
	if argIdx == targetIdx && argStart < len(callText) {
		return strings.TrimSpace(callText[argStart:]), true
	}
	return "", false
}
