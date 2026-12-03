package golang

import (
	"os"
	"path/filepath"
	"strings"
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
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !p.Detect(dir) {
		t.Fatalf("expected Detect=true with go.mod")
	}
}

func TestGolangRulesPassFailAndIgnore(t *testing.T) {
	p := New()

	lines := []gitdiff.AddedLine{
		// GO-SQL-SPRINTF direct & assigned variable fail, parameterized pass
		{Path: "internal/store/user.go", Line: 1, Text: `db.Query(fmt.Sprintf("SELECT * FROM users WHERE id = %s", id))`},
		{Path: "internal/store/user.go", Line: 2, Text: `q := fmt.Sprintf("DELETE FROM users WHERE id = %s", id)`},
		{Path: "internal/store/user.go", Line: 3, Text: `db.ExecContext(ctx, q)`},
		{Path: "internal/store/user.go", Line: 4, Text: `db.QueryContext(ctx, "SELECT * FROM users WHERE id = $1", id)`},
		// GO-PROD-PANIC fail in internal/, exempt in cmd/, main.go, *_test.go, and suppressed with reason
		{Path: "internal/store/user.go", Line: 5, Text: `panic("boom")`},
		{Path: "cmd/app/main.go", Line: 1, Text: `panic("cli fatal")`},
		{Path: "main.go", Line: 1, Text: `panic("startup fatal")`},
		{Path: "internal/store/user_test.go", Line: 1, Text: `panic("test setup")`},
		{Path: "internal/store/user.go", Line: 6, Text: `panic("unreachable") // slophound-ignore: GO-PROD-PANIC exhaustive enum guard`},
		// GO-TODO-CONTEXT fail in prod, exempt in *_test.go
		{Path: "internal/store/user.go", Line: 7, Text: `ctx := context.TODO()`},
		{Path: "internal/store/user_test.go", Line: 2, Text: `ctx := context.TODO()`},
		// GO-DEFAULT-HTTP fail in prod, exempt in *_test.go
		{Path: "internal/client/api.go", Line: 1, Text: `resp, err := http.DefaultClient.Get(url)`},
		{Path: "internal/client/api.go", Line: 2, Text: `c := &http.Client{Timeout: 5 * time.Second}`},
		{Path: "internal/client/api_test.go", Line: 1, Text: `_, _ = http.DefaultClient.Get(srv.URL)`},
	}

	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{AddedLines: lines},
	})

	want := []struct {
		rule string
		path string
		line int
	}{
		{"GO-SQL-SPRINTF", "internal/store/user.go", 1},
		{"GO-SQL-SPRINTF", "internal/store/user.go", 3},
		{"GO-PROD-PANIC", "internal/store/user.go", 5},
		{"GO-TODO-CONTEXT", "internal/store/user.go", 7},
		{"GO-DEFAULT-HTTP", "internal/client/api.go", 1},
	}

	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Path != w.path || findings[i].Line != w.line {
			t.Fatalf("finding %d = %+v, want %+v", i, findings[i], w)
		}
	}
}

func TestGolangSQLSprintfChecksOnlyQueryArgument(t *testing.T) {
	p := New()
	lines := []gitdiff.AddedLine{
		{Path: "internal/store/audit.go", Line: 1, Text: `tag := fmt.Sprintf("actor:%s", id)`},
		{Path: "internal/store/audit.go", Line: 2, Text: `_, _ = db.ExecContext(ctx, "INSERT INTO audit(tag) VALUES ($1)", tag)`},
		{Path: "internal/store/audit.go", Line: 3, Text: `q := fmt.Sprintf("DELETE FROM audit WHERE tag = %s", tag)`},
		{Path: "internal/store/audit.go", Line: 4, Text: `_, _ = db.ExecContext(ctx, q)`},
	}

	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{AddedLines: lines},
	})
	if len(findings) != 1 || findings[0].RuleID != "GO-SQL-SPRINTF" || findings[0].Line != 4 {
		t.Fatalf("expected only line 4 to trigger GO-SQL-SPRINTF, got %+v", findings)
	}
}

func TestGolangASTDiskInspectionAndComments(t *testing.T) {
	dir := t.TempDir()
	srcRel := "internal/svc/repo.go"
	fullPath := filepath.Join(dir, filepath.FromSlash(srcRel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package svc

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
)

// Documenting examples in comments must never fail:
// panic("example"), context.TODO(), http.Get("https://example.com")
func LoadUser(db *sql.DB, id string) {
	msg := "db.Query(fmt.Sprintf(...)) http.DefaultClient panic(1) context.TODO()"
	_ = msg
	q := fmt.Sprintf("SELECT id FROM users WHERE id = %s", id)
	_, _ = db.QueryContext(
		context.Background(),
		q,
	)
	_ = http.ListenAndServe(
		":8080",
		nil,
	)
	_ = context.TODO()
	panic("unexpected")
}

func SafeHelper(db *sql.DB) {
	q := "SELECT COUNT(*) FROM users"
	_, _ = db.ExecContext(context.Background(), q)
}
`
	if err := os.WriteFile(fullPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var added []gitdiff.AddedLine
	for i, txt := range strings.Split(src, "\n") {
		added = append(added, gitdiff.AddedLine{Path: srcRel, Line: i + 1, Text: txt})
	}

	findings := New().Check(packs.CheckInput{
		RepoDir: dir,
		Diff:    &gitdiff.DiffResult{AddedLines: added},
	})

	want := []struct {
		rule string
		line int
	}{
		{"GO-SQL-SPRINTF", 16},
		{"GO-DEFAULT-HTTP", 20},
		{"GO-TODO-CONTEXT", 24},
		{"GO-PROD-PANIC", 25},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Line != w.line {
			t.Fatalf("finding[%d] = %+v, want %+v", i, findings[i], w)
		}
	}

	// Query-arg-only edit on an existing multi-line call, transitive taint, safe overwrite, and desynced disk fallback.
	transRel := "internal/svc/taint.go"
	transPath := filepath.Join(dir, filepath.FromSlash(transRel))
	transSrc := `package svc

import (
	"context"
	"database/sql"
	"fmt"
)

func TaintCases(db *sql.DB, id string) {
	q := fmt.Sprintf("SELECT id FROM t WHERE id = %s", id)
	q2 := q
	_, _ = db.QueryContext(
		context.Background(),
		q2,
	)
	q = "SELECT 1"
	_, _ = db.QueryContext(context.Background(), q)
	qAppend := "SELECT id FROM t WHERE id = "
	qAppend += id
	_, _ = db.QueryContext(context.Background(), qAppend)
	qSafeAppend := "SELECT 1"
	qSafeAppend += " FROM t"
	_, _ = db.QueryContext(context.Background(), qSafeAppend)
}
`
	if err := os.WriteFile(transPath, []byte(transSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	// Mark ONLY line 14 (query arg q2), line 17 (safe overwrite q), line 20 (qAppend += id), and line 23 (safe literal +=) as added.
	transFindings := New().Check(packs.CheckInput{
		RepoDir: dir,
		Diff: &gitdiff.DiffResult{AddedLines: []gitdiff.AddedLine{
			{Path: transRel, Line: 14, Text: "\t\tq2,"},
			{Path: transRel, Line: 17, Text: "\t_, _ = db.QueryContext(context.Background(), q)"},
			{Path: transRel, Line: 20, Text: "\t_, _ = db.QueryContext(context.Background(), qAppend)"},
			{Path: transRel, Line: 23, Text: "\t_, _ = db.QueryContext(context.Background(), qSafeAppend)"},
		}},
	})
	if len(transFindings) != 2 || transFindings[0].RuleID != "GO-SQL-SPRINTF" || transFindings[0].Line != 14 || transFindings[1].RuleID != "GO-SQL-SPRINTF" || transFindings[1].Line != 20 {
		t.Fatalf("expected lines 14 and 20 GO-SQL-SPRINTF only, got %+v", transFindings)
	}

	// If working tree differs from diff (e.g. --staged vs clean working tree), AST must fall back to line scanner.
	desyncFindings := New().Check(packs.CheckInput{
		RepoDir: dir,
		Diff: &gitdiff.DiffResult{AddedLines: []gitdiff.AddedLine{
			{Path: transRel, Line: 10, Text: `panic("staged_only_panic")`},
		}},
	})
	if len(desyncFindings) != 1 || desyncFindings[0].RuleID != "GO-PROD-PANIC" || desyncFindings[0].Line != 10 {
		t.Fatalf("expected fallback GO-PROD-PANIC on desynced working tree, got %+v", desyncFindings)
	}
}
