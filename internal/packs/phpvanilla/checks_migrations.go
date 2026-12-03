package phpvanilla

import (
	"bytes"
	"fmt"
	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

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
