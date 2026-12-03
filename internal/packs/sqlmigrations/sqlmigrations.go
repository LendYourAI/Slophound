package sqlmigrations

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

// Pack enforces immutability and safety guardrails on SQL migrations and SQL queries.
type Pack struct{}

// New returns a new sql-migrations pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier.
func (p *Pack) Name() string {
	return "sql-migrations"
}

// Detect reports whether the repository contains SQL migration files.
func (p *Pack) Detect(repoDir string) bool {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	roots := []string{
		filepath.Join(repoDir, "migrations"),
		filepath.Join(repoDir, "db", "migrations"),
		filepath.Join(repoDir, "sql", "migrations"),
		filepath.Join(repoDir, "prisma", "migrations"),
	}
	for _, root := range roots {
		if hasSQLFileDepth2(root) {
			return true
		}
	}
	return false
}

func hasSQLFileDepth2(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			subEntries, err := os.ReadDir(filepath.Join(root, e.Name()))
			if err != nil {
				continue
			}
			for _, se := range subEntries {
				if !se.IsDir() && strings.HasSuffix(strings.ToLower(se.Name()), ".sql") {
					return true
				}
			}
			continue
		}
		if strings.HasSuffix(strings.ToLower(e.Name()), ".sql") {
			return true
		}
	}
	return false
}

var (
	sqlDestructiveRe  = regexp.MustCompile(`(?i)\b(?:DROP\s+(?:TABLE|COLUMN|SCHEMA|DATABASE)\b|TRUNCATE\s+(?:TABLE\s+)?(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*\b))`)
	sqlSelectStarRe   = regexp.MustCompile(`(?i)\bSELECT\s+\*\s+FROM\b`)
	sqlSelectStarOpen = regexp.MustCompile(`(?i)\bSELECT\s+\*\s*$`)
	sqlFromLineRe     = regexp.MustCompile(`(?i)^\s*FROM\b`)
	sqlOffsetRe       = regexp.MustCompile(`(?i)\bOFFSET\s+(?:\d+|\$\d+|\?|:[A-Za-z_]\w*)\b`)
)

// Check enforces forward-only migration immutability, destructive DDL guards,
// and SQL query anti-slop patterns.
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	if ctx.Diff == nil {
		return nil
	}
	var findings []packs.Finding

	// Build fast lookup for line 1 suppression on modified files.
	line1Idx := make(map[string]int)
	for i, al := range ctx.Diff.AddedLines {
		if al.Line == 1 {
			line1Idx[packs.NormalizePath(al.Path)] = i
		}
	}

	// 1. SQL-MIGRATION-IMMUTABLE: forward-only migrations may only be added (or copied cleanly), never modified/deleted/renamed.
	for _, entry := range ctx.Diff.Entries {
		norm := packs.NormalizePath(entry.Path)
		prevNorm := packs.NormalizePath(entry.PreviousPath)
		inRealMig := isMigrationSQL(norm) && !packs.IsTestdata(norm)
		fromRealMig := prevNorm != "" && isMigrationSQL(prevNorm) && !packs.IsTestdata(prevNorm)
		if !inRealMig && !fromRealMig {
			continue
		}
		isAddedOrCopy := entry.Status == "" || entry.Status == "A" || (strings.HasPrefix(entry.Status, "C") && !fromRealMig)
		if !isAddedOrCopy {
			if idx, ok := line1Idx[norm]; ok && packs.IsSuppressed(ctx, idx, "SQL-MIGRATION-IMMUTABLE") {
				continue
			}
			reportPath := entry.Path
			if reportPath == "" {
				reportPath = entry.PreviousPath
			}
			findings = append(findings, packs.Finding{
				RuleID:   "SQL-MIGRATION-IMMUTABLE",
				Severity: "error",
				Path:     reportPath,
				Line:     1,
				Message:  "existing SQL migration modified, renamed, or deleted; migrations must be immutable and forward-only",
			})
		}
	}

	lines := ctx.Diff.AddedLines
	for i, al := range lines {
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(norm), ".sql") {
			continue
		}

		clean := stripSQLLineNoise(al.Text)
		if strings.TrimSpace(clean) == "" {
			continue
		}

		if isMigrationSQL(norm) {
			// 2. SQL-DESTRUCTIVE-DDL (catches DROP TABLE/COLUMN/SCHEMA/DATABASE and TRUNCATE cleanly on the offending line).
			if sqlDestructiveRe.MatchString(clean) {
				if !packs.IsSuppressed(ctx, i, "SQL-DESTRUCTIVE-DDL") {
					findings = append(findings, packs.Finding{
						RuleID:   "SQL-DESTRUCTIVE-DDL",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "destructive DDL (DROP/TRUNCATE) in migration SQL risks data loss without explicit override",
					})
				}
			}
		}

		// 3. SQL-SELECT-STAR.
		if sqlSelectStarRe.MatchString(clean) || isMultilineSelectStar(lines, i, clean) {
			if !packs.IsSuppressed(ctx, i, "SQL-SELECT-STAR") {
				findings = append(findings, packs.Finding{
					RuleID:   "SQL-SELECT-STAR",
					Severity: "warning",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "avoid SELECT *; enumerate explicit columns for schema evolution safety",
				})
			}
		}

		// 4. SQL-OFFSET-PAGINATION.
		if sqlOffsetRe.MatchString(clean) {
			if !packs.IsSuppressed(ctx, i, "SQL-OFFSET-PAGINATION") {
				findings = append(findings, packs.Finding{
					RuleID:   "SQL-OFFSET-PAGINATION",
					Severity: "warning",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "prefer keyset/cursor pagination over OFFSET on large tables",
				})
			}
		}
	}

	return findings
}

func isMultilineSelectStar(lines []gitdiff.AddedLine, idx int, clean string) bool {
	if !sqlSelectStarOpen.MatchString(clean) {
		return false
	}
	cur := lines[idx]
	for j := idx + 1; j < len(lines) && j <= idx+2; j++ {
		next := lines[j]
		if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
			break
		}
		nextClean := stripSQLLineNoise(next.Text)
		if strings.TrimSpace(nextClean) == "" {
			continue
		}
		return sqlFromLineRe.MatchString(nextClean)
	}
	return false
}

func isMigrationSQL(norm string) bool {
	low := strings.ToLower(norm)
	if !strings.HasSuffix(low, ".sql") {
		return false
	}
	return strings.HasPrefix(low, "migrations/") ||
		strings.HasPrefix(low, "db/migrations/") ||
		strings.HasPrefix(low, "sql/migrations/") ||
		strings.HasPrefix(low, "prisma/migrations/")
}

func stripSQLLineNoise(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSingle := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' {
			if inSingle && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			inSingle = !inSingle
			b.WriteByte(' ')
			continue
		}
		if !inSingle && ch == '-' && i+1 < len(s) && s[i+1] == '-' {
			break
		}
		if !inSingle && ch == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			b.WriteByte(' ')
			i += 2 + end + 1
			continue
		}
		if inSingle {
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}
