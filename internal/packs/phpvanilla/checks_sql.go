package phpvanilla

import (
	"github.com/LendYourAI/slophound/internal/packs"
	"regexp"
	"strings"
)

var (
	sqlInsertRe     = regexp.MustCompile(`(?i)\bINSERT\s+INTO\s+[a-zA-Z_"` + "`" + `]`)
	sqlUpdateRe     = regexp.MustCompile(`(?i)\bUPDATE\s+[a-zA-Z_."` + "`" + `]+\s+SET\s+[a-zA-Z_."` + "`" + `]+\s*=`)
	sqlDeleteFromRe = regexp.MustCompile(`(?i)\bDELETE\s+FROM\s+([a-zA-Z_"` + "`" + `][a-zA-Z0-9_."` + "`" + `]*)(.*)$`)
	sqlSelectKwRe   = regexp.MustCompile(`(?i)\bSELECT\b`)
	sqlSelectFromRe = regexp.MustCompile(`(?is)^SELECT\s+(?:DISTINCT\s+)?(.+?)\s+\bFROM\s+([a-zA-Z_"` + "`" + `][a-zA-Z0-9_."` + "`" + `]*)(.*)$`)
	sqlAsKwRe       = regexp.MustCompile(`(?i)\bAS\b`)
	sqlSimpleColRe  = regexp.MustCompile(`^[a-zA-Z0-9_"` + "`" + `]+$`)
	sqlTailKwRe     = regexp.MustCompile(`(?i)\b(?:WHERE|JOIN|ORDER\s+BY|GROUP\s+BY|HAVING|LIMIT|OFFSET|RETURNING|FOR\s+UPDATE|UNION)\b`)
	sqlDeleteTailRe = regexp.MustCompile(`(?is)^\s*(?:$|;|\bWHERE\b|\bUSING\b|\bRETURNING\b|\bAS\b|\)|")`)
)

var englishProseTables = map[string]bool{
	"the":  true,
	"a":    true,
	"an":   true,
	"your": true,
	"this": true,
	"that": true,
	"our":  true,
	"my":   true,
}

func checkSQLOutsideData(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.Source, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		if isInsideDataLayer(relPath, cfg.DataDirs) {
			continue
		}
		for _, lit := range ExtractStringLiterals(sc.tokenize(relPath)) {
			if looksLikeSQLStatement(lit.Text) {
				findings = append(findings, packs.Finding{
					RuleID:   "sql-outside-data",
					Severity: "error",
					Path:     relPath,
					Line:     lit.Line,
					Message:  "SQL statements are permitted only in Data/ and Kernel/Database layers",
				})
			}
		}
	}
	return findings
}

func looksLikeSQLStatement(text string) bool {
	if sqlInsertRe.MatchString(text) {
		return true
	}
	if sqlUpdateRe.MatchString(text) {
		return true
	}
	if m := sqlDeleteFromRe.FindStringSubmatch(text); m != nil {
		tbl := strings.ToLower(strings.Trim(m[1], "`\""))
		if !englishProseTables[tbl] && tbl != "our" && sqlDeleteTailRe.MatchString(m[2]) {
			return true
		}
	}

	// Scan from each SELECT keyword so prose before a real query doesn't mask it.
	for _, loc := range sqlSelectKwRe.FindAllStringIndex(text, -1) {
		m := sqlSelectFromRe.FindStringSubmatch(text[loc[0]:])
		if m == nil {
			continue
		}
		cols := strings.TrimSpace(m[1])
		table := strings.ToLower(strings.Trim(m[2], "`\""))
		tail := m[3]
		if englishProseTables[table] {
			continue
		}
		hasSQLMarkers := strings.Contains(cols, "*") ||
			strings.Contains(cols, ",") ||
			strings.Contains(cols, ".") ||
			strings.Contains(cols, "(") ||
			sqlAsKwRe.MatchString(cols) ||
			sqlSimpleColRe.MatchString(cols) ||
			sqlTailKwRe.MatchString(tail)
		if hasSQLMarkers {
			return true
		}
	}
	return false
}

func isInsideDataLayer(relPath string, dataDirs []string) bool {
	norm := normalizeRelPath(relPath)
	for _, dir := range dataDirs {
		clean := strings.TrimRight(normalizeRelPath(dir), "/")
		if clean == "" {
			continue
		}
		if !strings.Contains(clean, "/") {
			if strings.Contains(norm, "/"+clean+"/") || strings.HasPrefix(norm, clean+"/") || norm == clean {
				return true
			}
		} else if norm == clean || strings.HasPrefix(norm, clean+"/") {
			return true
		}
	}
	return false
}

// 13. sql-interpolation
func checkSQLInterpolation(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.Source, []string{"php"}, false)
	var findings []packs.Finding

	for _, relPath := range files {
		if !isInsideDataLayer(relPath, cfg.DataDirs) {
			continue
		}
		tokens := sc.tokenize(relPath)

		for _, lit := range ExtractStringLiterals(tokens) {
			if lit.HasInterpolation && looksLikeSQLStatement(lit.Text) {
				findings = append(findings, packs.Finding{
					RuleID:   "sql-interpolation",
					Severity: "error",
					Path:     relPath,
					Line:     lit.Line,
					Message:  "Variable interpolation inside SQL string is forbidden; use bound parameters",
				})
			}
		}

		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if IsIgnorable(tok) {
				continue
			}

			if tok.Text == "." || tok.Kind == TokConcatEqual {
				if statementHasSQLLiteral(tokens, i) {
					findings = append(findings, packs.Finding{
						RuleID:   "sql-interpolation",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "Dynamic string concatenation in SQL query is forbidden; use bound parameters",
					})
				}
				continue
			}

			fn := GlobalFunctionName(tok)
			if (fn == "sprintf" || fn == "implode") && !IsMethodOrDeclarationName(tokens, i) {
				parenIdx := NextSignificantIndex(tokens, i)
				if parenIdx < 0 || tokens[parenIdx].Text != "(" {
					continue
				}
				if fn == "sprintf" {
					args, _, ok := ExtractCallArguments(tokens, parenIdx)
					if ok && len(args) > 0 && len(args[0]) == 1 && args[0][0].Kind == TokConstantString {
						fmtStr := UnquoteString(args[0][0].Text)
						if looksLikeSQLStatement(fmtStr) {
							findings = append(findings, packs.Finding{
								RuleID:   "sql-interpolation",
								Severity: "error",
								Path:     relPath,
								Line:     tok.Line,
								Message:  "sprintf() in SQL query construction is forbidden; use bound parameters",
							})
						}
					}
				} else if statementHasSQLLiteral(tokens, i) {
					findings = append(findings, packs.Finding{
						RuleID:   "sql-interpolation",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "implode() in SQL query construction is forbidden; use bound array parameters (= ANY(...))",
					})
				}
			}
		}
	}
	return findings
}

func statementHasSQLLiteral(tokens []Token, index int) bool {
	start := index
	for start > 0 {
		t := tokens[start-1].Text
		if t == ";" || t == "{" || t == "}" {
			break
		}
		start--
	}
	end := index
	for end+1 < len(tokens) {
		t := tokens[end+1].Text
		if t == ";" || t == "{" || t == "}" {
			break
		}
		end++
	}

	var combined strings.Builder
	for _, lit := range ExtractStringLiterals(tokens[start : end+1]) {
		combined.WriteString(lit.Text)
		combined.WriteByte(' ')
	}
	return looksLikeSQLStatement(combined.String())
}

// 14. select-star-offset
var (
	selectStarHeadRe  = regexp.MustCompile(`(?i)\bSELECT\s+(?:DISTINCT\s+)?(?:[a-zA-Z_][a-zA-Z0-9_]*\.\*|\*)(?:\s|,|\bFROM\b|$)`)
	selectStarCommaRe = regexp.MustCompile(`(?i)\bSELECT\b[^;]*,\s*(?:[a-zA-Z_][a-zA-Z0-9_]*\.\*|\*)(?:\s|,|\bFROM\b)`)
	selectOffsetRe    = regexp.MustCompile(`(?i)\bOFFSET\b`)
)

func checkSelectStarOffset(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.Source, []string{"php"}, false)
	var findings []packs.Finding

	for _, relPath := range files {
		for _, lit := range ExtractStringLiterals(sc.tokenize(relPath)) {
			if !looksLikeSQLStatement(lit.Text) {
				continue
			}
			if selectStarHeadRe.MatchString(lit.Text) || selectStarCommaRe.MatchString(lit.Text) {
				findings = append(findings, packs.Finding{
					RuleID:   "select-star-offset",
					Severity: "error",
					Path:     relPath,
					Line:     lit.Line,
					Message:  "SELECT * / alias.* is forbidden; list columns explicitly",
				})
			}
			if selectOffsetRe.MatchString(lit.Text) {
				findings = append(findings, packs.Finding{
					RuleID:   "select-star-offset",
					Severity: "error",
					Path:     relPath,
					Line:     lit.Line,
					Message:  "SQL OFFSET pagination is forbidden; use keyset pagination",
				})
			}
		}
	}
	return findings
}

// 15. migration-immutable
