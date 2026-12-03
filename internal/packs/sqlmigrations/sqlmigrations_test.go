package sqlmigrations

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

func TestDetect(t *testing.T) {
	p := New()
	if p.Detect(t.TempDir()) {
		t.Fatalf("expected Detect=false on empty dir")
	}
	dir := t.TempDir()
	mig := filepath.Join(dir, "db", "migrations", "0001_init.sql")
	if err := os.MkdirAll(filepath.Dir(mig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mig, []byte("CREATE TABLE users (id BIGINT);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !p.Detect(dir) {
		t.Fatalf("expected Detect=true for db/migrations/*.sql")
	}
}

func TestSQLMigrationsRulesAndIgnores(t *testing.T) {
	p := New()
	diff := &gitdiff.DiffResult{
		Entries: []gitdiff.Entry{
			{Path: "migrations/0001_init.sql", Status: "M"},
			{Path: "archive/0000_base.sql", PreviousPath: "migrations/0000_base.sql", Status: "R"},
			{Path: "testdata/moved.sql", PreviousPath: "migrations/0000_secret.sql", Status: "R100"},
			{Path: "migrations/0003_copy.sql", PreviousPath: "queries/template.sql", Status: "C100"},
			{Path: "migrations/0004_copied_from_mig.sql", PreviousPath: "migrations/0001_init.sql", Status: "C100"},
			{Path: "migrations/0002_next.sql", Status: "A"},
		},
		AddedLines: []gitdiff.AddedLine{
			{Path: "migrations/0002_next.sql", Line: 1, Text: `CREATE TABLE items (id BIGINT PRIMARY KEY);`},
			{Path: "migrations/0002_next.sql", Line: 2, Text: `-- DROP TABLE old_items should be ignored in comment`},
			{Path: "migrations/0002_next.sql", Line: 3, Text: `DROP TABLE legacy_items;`},
			{Path: "migrations/0002_next.sql", Line: 4, Text: `ALTER TABLE accounts`},
			{Path: "migrations/0002_next.sql", Line: 5, Text: `  DROP COLUMN deprecated_flag;`},
			{Path: "migrations/0002_next.sql", Line: 6, Text: `DROP COLUMN temp_col; -- slophound-ignore: SQL-DESTRUCTIVE-DDL backfill completed`},
			{Path: "migrations/0002_next.sql", Line: 7, Text: `CREATE INDEX idx_items_name ON items (id);`},
			{Path: "migrations/0002_next.sql", Line: 8, Text: `TRUNCATE TABLE users;`},
			{Path: "migrations/0002_next.sql", Line: 9, Text: `TRUNCATE "audit_log";`},
			{Path: "queries/list_users.sql", Line: 1, Text: `SELECT COUNT(*) FROM users;`},
			{Path: "queries/list_users.sql", Line: 2, Text: `SELECT * FROM users WHERE id > $1 OFFSET 20;`},
			{Path: "queries/list_users.sql", Line: 3, Text: `SELECT *`},
			{Path: "queries/list_users.sql", Line: 4, Text: `  FROM accounts WHERE active = true;`},
		},
	}

	findings := p.Check(packs.CheckInput{Diff: diff})
	want := []struct {
		rule string
		path string
		line int
	}{
		{"SQL-MIGRATION-IMMUTABLE", "migrations/0001_init.sql", 1},
		{"SQL-MIGRATION-IMMUTABLE", "archive/0000_base.sql", 1},
		{"SQL-MIGRATION-IMMUTABLE", "testdata/moved.sql", 1},
		{"SQL-DESTRUCTIVE-DDL", "migrations/0002_next.sql", 3},
		{"SQL-DESTRUCTIVE-DDL", "migrations/0002_next.sql", 5},
		{"SQL-DESTRUCTIVE-DDL", "migrations/0002_next.sql", 8},
		{"SQL-DESTRUCTIVE-DDL", "migrations/0002_next.sql", 9},
		{"SQL-SELECT-STAR", "queries/list_users.sql", 2},
		{"SQL-OFFSET-PAGINATION", "queries/list_users.sql", 2},
		{"SQL-SELECT-STAR", "queries/list_users.sql", 3},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Path != w.path || findings[i].Line != w.line {
			t.Fatalf("finding[%d] = %+v, want %+v", i, findings[i], w)
		}
	}
}
