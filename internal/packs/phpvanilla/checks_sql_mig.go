package phpvanilla

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

// 12. sql-outside-data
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
	norm := strings.TrimLeft(strings.ReplaceAll(relPath, "\\", "/"), "./")
	for _, dir := range dataDirs {
		clean := strings.Trim(strings.ReplaceAll(dir, "\\", "/"), "/")
		if clean == "" {
			continue
		}
		if !strings.Contains(clean, "/") {
			if strings.Contains(norm, "/"+clean+"/") || strings.HasPrefix(norm, clean+"/") {
				return true
			}
		} else if strings.HasPrefix(norm, clean+"/") || norm == clean {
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
func checkMigrationImmutable(sc *repoScanner, cfg Config, opts RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.Migrations, []string{"sql"}, false)
	pat, err := compileMigrationPattern(cfg.Migration.FilenamePattern)
	if err != nil {
		return nil
	}

	var findings []packs.Finding
	for _, relPath := range files {
		base := filepath.Base(filepath.FromSlash(relPath))
		if !pat.MatchString(base) {
			findings = append(findings, packs.Finding{
				RuleID:   "migration-immutable",
				Severity: "error",
				Path:     relPath,
				Line:     1,
				Message:  fmt.Sprintf("Migration filename '%s' must match YYYYMMDDHHMMSS_description.sql", base),
			})
		}
	}

	// Check git immutability via provided DiffResult or explicit RunOptions git refs.
	if opts.Diff != nil {
		collectImmutableDiffFindings(opts.Diff.Entries, cfg.Paths.Migrations, &findings)
		return findings
	}

	diffArgs := resolveMigrationGitDiffArgs(sc.repoDir, opts)
	if len(diffArgs) > 0 && len(cfg.Paths.Migrations) > 0 {
		entries := runMigrationGitDiff(sc.repoDir, cfg.Paths.Migrations, diffArgs)
		collectImmutableDiffFindings(entries, cfg.Paths.Migrations, &findings)
	}
	return findings
}

func collectImmutableDiffFindings(entries []gitdiff.Entry, migrationDirs []string, findings *[]packs.Finding) {
	for _, e := range entries {
		if strings.HasPrefix(e.Status, "R") {
			oldPath := strings.ReplaceAll(e.PreviousPath, "\\", "/")
			if strings.HasSuffix(oldPath, ".sql") && pathMatchesAnyPrefix(oldPath, migrationDirs) {
				*findings = append(*findings, packs.Finding{
					RuleID:   "migration-immutable",
					Severity: "error",
					Path:     oldPath,
					Line:     1,
					Message:  fmt.Sprintf("Existing migration %s must not be renamed", oldPath),
				})
			}
			continue
		}

		p := strings.ReplaceAll(e.Path, "\\", "/")
		if !strings.HasSuffix(p, ".sql") || !pathMatchesAnyPrefix(p, migrationDirs) {
			continue
		}
		if len(e.Status) > 0 && (e.Status[0] == 'M' || e.Status[0] == 'D' || e.Status[0] == 'T') {
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-immutable",
				Severity: "error",
				Path:     p,
				Line:     1,
				Message:  fmt.Sprintf("Existing migration %s must not be modified or deleted (status %s)", p, e.Status),
			})
		}
	}
}

func resolveMigrationGitDiffArgs(repoDir string, opts RunOptions) []string {
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return nil
	}
	if opts.Staged {
		return []string{"--cached"}
	}
	if opts.RangeSpec != "" && !strings.HasPrefix(opts.RangeSpec, "-") {
		return []string{opts.RangeSpec}
	}
	if opts.BaseRef != "" && !strings.HasPrefix(opts.BaseRef, "-") {
		head := opts.HeadRef
		if head == "" {
			head = "HEAD"
		}
		if strings.HasPrefix(head, "-") {
			return nil
		}
		sep := ".."
		mb := exec.Command("git", "-C", repoDir, "merge-base", "--", opts.BaseRef, head)
		if mb.Run() == nil {
			sep = "..."
		}
		return []string{opts.BaseRef + sep + head}
	}
	return nil
}

func runMigrationGitDiff(repoDir string, migrationDirs, diffArgs []string) []gitdiff.Entry {
	args := []string{"-C", repoDir, "diff", "--raw", "-M", "-z"}
	args = append(args, diffArgs...)
	args = append(args, "--")
	args = append(args, migrationDirs...)

	cmd := exec.Command("git", args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil || stdout.Len() == 0 {
		return nil
	}
	return gitdiff.ParseRawDiff(stdout.Bytes())
}

// 16. migration-safety
var (
	migLockTimeoutRe   = regexp.MustCompile(`(?i)\bSET\s+(?:LOCAL\s+)?lock_timeout\s*=`)
	migStmtTimeoutRe   = regexp.MustCompile(`(?i)\bSET\s+(?:LOCAL\s+)?statement_timeout\s*=`)
	migCreateTableRe   = regexp.MustCompile(`(?i)\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z0-9_."]+)`)
	migDMLRe           = regexp.MustCompile(`(?i)^(SELECT|INSERT|UPDATE|DELETE)\b`)
	migRenameRe        = regexp.MustCompile(`(?i)\bALTER\s+TABLE\b[^;]*\bRENAME\b|\bRENAME\s+(?:COLUMN|TO)\b`)
	migAlterColTypeRe  = regexp.MustCompile(`(?i)\bALTER\s+COLUMN\s+\S+\s+(?:SET\s+DATA\s+)?TYPE\b`)
	migBadColTypeRe    = regexp.MustCompile(`(?i)\b(serial|bigserial|smallserial|float|float4|float8|double\s+precision|real|money)\b`)
	migEnumTypeRe      = regexp.MustCompile(`(?i)\bCREATE\s+TYPE\b[^;]*\bAS\s+ENUM\b`)
	migCreateIndexRe   = regexp.MustCompile(`(?i)\bCREATE\s+(?:UNIQUE\s+)?INDEX\b(?:\s+(CONCURRENTLY)\b)?[^;]*\bON\s+([a-zA-Z0-9_."]+)`)
	migVacuumFullRe    = regexp.MustCompile(`(?i)\bVACUUM\s+FULL\b`)
	migWhitespaceRunRe = regexp.MustCompile(`\s+`)
)

func checkMigrationSafety(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.Migrations, []string{"sql"}, false)
	var findings []packs.Finding

	for _, relPath := range files {
		raw := sc.readFile(relPath)
		inspectMigration(relPath, raw, cfg.Migration.RequireTimeouts, cfg.Migration.NoTransactionMarker, &findings)
	}
	return findings
}

func inspectMigration(relPath, raw string, requireTimeouts bool, noTxMarker string, findings *[]packs.Finding) {
	isNoTx := startsWithSQLMarker(raw, noTxMarker)
	cleaned := stripSQLCommentsAndStrings(raw)

	if requireTimeouts && !isNoTx {
		if !migLockTimeoutRe.MatchString(cleaned) || !migStmtTimeoutRe.MatchString(cleaned) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     1,
				Message:  "Transactional migration must set lock_timeout and statement_timeout",
			})
		}
	}

	createdTables := make(map[string]bool)
	for _, m := range migCreateTableRe.FindAllStringSubmatch(cleaned, -1) {
		tbl := strings.ToLower(strings.ReplaceAll(m[1], `"`, ""))
		createdTables[tbl] = true
	}

	for _, stmt := range splitSQLStatementsWithLines(cleaned) {
		trimmed := strings.TrimLeft(stmt.sql, " \t\r\n")
		if trimmed == "" {
			continue
		}

		if m := migDMLRe.FindStringSubmatch(trimmed); m != nil {
			kw := strings.ToUpper(m[1])
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     stmt.line,
				Message:  fmt.Sprintf("Data manipulation statement (%s) is forbidden inside schema migrations", kw),
			})
		}
		if migRenameRe.MatchString(trimmed) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     stmt.line,
				Message:  "In-place RENAME in migration breaks zero-downtime deploys; use expand-and-contract",
			})
		}
		if migAlterColTypeRe.MatchString(trimmed) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     stmt.line,
				Message:  "ALTER COLUMN ... TYPE locks table; use expand-and-contract",
			})
		}
		if m := migBadColTypeRe.FindStringSubmatch(trimmed); m != nil {
			badType := strings.ToLower(migWhitespaceRunRe.ReplaceAllString(m[1], " "))
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     stmt.line,
				Message:  fmt.Sprintf("Column type '%s' is forbidden; use uuid/bigint identity/integer minor units", badType),
			})
		}
		if migEnumTypeRe.MatchString(trimmed) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     stmt.line,
				Message:  "CREATE TYPE ... AS ENUM is forbidden; use text with CHECK constraint",
			})
		}
		if m := migCreateIndexRe.FindStringSubmatch(trimmed); m != nil {
			concurrent := strings.ToUpper(m[1])
			targetTable := strings.ToLower(strings.ReplaceAll(m[2], `"`, ""))
			if concurrent != "CONCURRENTLY" && !createdTables[targetTable] {
				*findings = append(*findings, packs.Finding{
					RuleID:   "migration-safety",
					Severity: "error",
					Path:     relPath,
					Line:     stmt.line,
					Message:  fmt.Sprintf("CREATE INDEX on existing table '%s' must use CONCURRENTLY", targetTable),
				})
			}
		}
		if migVacuumFullRe.MatchString(trimmed) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "migration-safety",
				Severity: "error",
				Path:     relPath,
				Line:     stmt.line,
				Message:  "VACUUM FULL takes an exclusive lock and is forbidden in migrations",
			})
		}
	}
}

func startsWithSQLMarker(raw, marker string) bool {
	if marker == "" {
		return false
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	for _, line := range strings.Split(norm, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		return len(t) >= len(marker) && strings.EqualFold(t[:len(marker)], marker)
	}
	return false
}

func stripSQLCommentsAndStrings(sql string) string {
	var out strings.Builder
	n := len(sql)
	for i := 0; i < n; {
		ch := sql[i]
		var next byte
		if i+1 < n {
			next = sql[i+1]
		}
		if ch == '-' && next == '-' {
			for i < n && sql[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && next == '*' {
			i += 2
			for i < n {
				if sql[i] == '\n' {
					out.WriteByte('\n')
				}
				if sql[i] == '*' && i+1 < n && sql[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			continue
		}
		if ch == '\'' {
			out.WriteString("''")
			i++
			for i < n {
				if sql[i] == '\n' {
					out.WriteByte('\n')
				}
				if sql[i] == '\'' {
					if i+1 < n && sql[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.String()
}

type sqlStmt struct {
	sql  string
	line int
}

func splitSQLStatementsWithLines(cleaned string) []sqlStmt {
	parts := strings.Split(cleaned, ";")
	out := make([]sqlStmt, 0, len(parts))
	currentLine := 1

	for _, part := range parts {
		trimmedLeft := strings.TrimLeft(part, " \t\r\n")
		leadingWs := part[:len(part)-len(trimmedLeft)]
		stmtStartLine := currentLine + strings.Count(leadingWs, "\n")
		if strings.TrimSpace(part) != "" {
			out = append(out, sqlStmt{sql: part, line: stmtStartLine})
		}
		currentLine += strings.Count(part, "\n")
	}
	return out
}
