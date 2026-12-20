package slop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

func TestSlopTestSkipReasonsAndFocusedMarkers(t *testing.T) {
	clean := []gitdiff.AddedLine{
		{Path: "crates/core/src/db.rs", Line: 1, Text: `#[ignore = "requires live Postgres"]`},
		{Path: "crates/core/src/db.rs", Line: 2, Text: `#[ignore = r#"needs [docker] daemon"#]`},
		{Path: "tests/test_env.py", Line: 1, Text: `@pytest.mark.skip(reason="requires docker")`},
		{Path: "tests/test_env.py", Line: 2, Text: `@unittest.skip("requires posix perms")`},
		{Path: "tests/test_env.py", Line: 3, Text: `@pytest.mark.skipif(sys.platform == "win32", reason="posix only")`},
		{Path: "pkg/store_test.go", Line: 1, Text: `t.Skip("requires external redis")`},
		{Path: "pkg/store_test.go", Line: 2, Text: `t.Skipf("unsupported on %s", runtime.GOOS)`},
		{Path: "tests/StoreTest.php", Line: 1, Text: `$this->markTestSkipped('requires pdo_pgsql');`},
		// Non-test fit() calls (including with string literals) across stacks must not false-positive.
		{Path: "src/model.ts", Line: 1, Text: `const trained = model.fit(samples);`},
		{Path: "src/model.ts", Line: 2, Text: `const res = fit(samples, weights);`},
		{Path: "src/layout.ts", Line: 1, Text: `export const box = fit("contain", 100, 200);`},
		{Path: "src/ml.py", Line: 1, Text: `model = fit("linear", x, y)`},
		{Path: "pkg/img.go", Line: 3, Text: `var _ = fit("cover", 10, 20)`},
		// Multi-kwarg pytest skip with valid reason must be allowed.
		{Path: "tests/test_env.py", Line: 4, Text: `@pytest.mark.skip(allow_module_level=True, reason="requires docker")`},
	}
	if got := ScanLines(clean); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-TEST-SKIP findings for justified skips and non-test fit(), got %+v", got)
	}

	// Regression: second bare skip on same line and pytest skip with non-reason kwargs must be flagged.
	bypassBad := []gitdiff.AddedLine{
		{Path: "pkg/store_test.go", Line: 1, Text: `if false { t.Skip("valid reason") }; t.Skip()`},
		{Path: "tests/StoreTest.php", Line: 1, Text: `$a->markTestSkipped('ok'); $b->markTestSkipped();`},
		{Path: "tests/test_env.py", Line: 1, Text: `@pytest.mark.skip(allow_module_level=True)`},
		{Path: "tests/test_env.py", Line: 2, Text: `@pytest.mark.skip(reason="", allow_module_level=True)`},
	}
	bypassFindings := ScanLines(bypassBad)
	if len(bypassFindings) != len(bypassBad) {
		t.Fatalf("got %d SLOP-TEST-SKIP findings for bypass cases, want %d: %+v", len(bypassFindings), len(bypassBad), bypassFindings)
	}
	for i, f := range bypassFindings {
		if f.RuleID != "SLOP-TEST-SKIP" {
			t.Fatalf("finding %d = %+v, want SLOP-TEST-SKIP", i, f)
		}
	}

	// Ensure string literals containing skip/only markers do not self-trigger.
	literalOnly := []gitdiff.AddedLine{
		{Path: "src/docs.ts", Line: 1, Text: `const example = "it.only('x', () => {})";`},
		{Path: "crates/core/src/lib.rs", Line: 1, Text: `let msg = "#[ignore]";`},
	}
	if got := ScanLines(literalOnly); len(got) != 0 {
		t.Fatalf("expected 0 findings for quoted skip markers, got %+v", got)
	}
}

func TestSlopTestEmptyMultiStack(t *testing.T) {
	bad := []gitdiff.AddedLine{
		// JS/TS single-line & multi-line
		{Path: "src/auth.test.ts", Line: 1, Text: `it("validates token", () => {});`},
		{Path: "src/auth.test.ts", Line: 2, Text: `test("handles (parens)", async () => {`},
		{Path: "src/auth.test.ts", Line: 3, Text: `  // TODO: add assertions`},
		{Path: "src/auth.test.ts", Line: 4, Text: `});`},
		// Go top-level & subtest
		{Path: "internal/auth/auth_test.go", Line: 1, Text: `func TestEmpty(t *testing.T) {}`},
		{Path: "internal/auth/auth_test.go", Line: 2, Text: `func TestEmptyMulti(t *testing.T) {`},
		{Path: "internal/auth/auth_test.go", Line: 3, Text: `	// placeholder`},
		{Path: "internal/auth/auth_test.go", Line: 4, Text: `}`},
		{Path: "internal/auth/auth_test.go", Line: 5, Text: `	t.Run("sub", func(t *testing.T) {})`},
		// Rust inline & async test
		{Path: "crates/core/src/lib.rs", Line: 1, Text: `#[test]`},
		{Path: "crates/core/src/lib.rs", Line: 2, Text: `fn empty_sync() {}`},
		{Path: "crates/core/src/lib.rs", Line: 3, Text: `#[tokio::test]`},
		{Path: "crates/core/src/lib.rs", Line: 4, Text: `async fn empty_async() {`},
		{Path: "crates/core/src/lib.rs", Line: 5, Text: `    // nothing here`},
		{Path: "crates/core/src/lib.rs", Line: 6, Text: `}`},
		// Python single-line & multi-line
		{Path: "tests/test_auth.py", Line: 1, Text: `def test_single(): pass`},
		{Path: "tests/test_auth.py", Line: 2, Text: `def test_multi():`},
		{Path: "tests/test_auth.py", Line: 3, Text: `    # pending`},
		{Path: "tests/test_auth.py", Line: 4, Text: `    ...`},
		// Backtick template/raw strings containing // must not hide empty tests.
		{Path: "src/url.test.ts", Line: 1, Text: "it(`handles https://example.com`, () => {});"},
		{Path: "internal/http/route_test.go", Line: 1, Text: "\tt.Run(`GET //path`, func(t *testing.T) {})"},
		// PHP
		{Path: "tests/AuthTest.php", Line: 1, Text: `public function testEmpty(): void {}`},
		{Path: "tests/AuthTest.php", Line: 2, Text: `public function testEmptyMulti(): void {`},
		{Path: "tests/AuthTest.php", Line: 3, Text: `}`},
	}

	findings := ScanLines(bad)
	want := []struct {
		path string
		line int
	}{
		{"src/auth.test.ts", 1},
		{"src/auth.test.ts", 2},
		{"internal/auth/auth_test.go", 1},
		{"internal/auth/auth_test.go", 2},
		{"internal/auth/auth_test.go", 5},
		{"crates/core/src/lib.rs", 1},
		{"crates/core/src/lib.rs", 3},
		{"tests/test_auth.py", 1},
		{"tests/test_auth.py", 2},
		{"src/url.test.ts", 1},
		{"internal/http/route_test.go", 1},
		{"tests/AuthTest.php", 1},
		{"tests/AuthTest.php", 2},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d: %+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != "SLOP-TEST-EMPTY" || findings[i].Path != w.path || findings[i].Line != w.line {
			t.Fatalf("finding %d = %+v, want SLOP-TEST-EMPTY at %s:%d", i, findings[i], w.path, w.line)
		}
	}
}

func TestSlopTestEmptyCleanSuppressedAndFastMode(t *testing.T) {
	dir := t.TempDir()
	// Python test where pass is followed on disk by real assertions must not trigger.
	pyPath := filepath.Join(dir, "tests", "test_real.py")
	if err := os.MkdirAll(filepath.Dir(pyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	pySrc := "def test_with_body():\n    pass\n    assert 1 == 1\n"
	if err := os.WriteFile(pyPath, []byte(pySrc), 0o644); err != nil {
		t.Fatal(err)
	}

	clean := []gitdiff.AddedLine{
		// Non-empty tests across stacks
		{Path: "src/auth.test.ts", Line: 1, Text: `it("works", () => { expect(1).toBe(1); });`},
		{Path: "src/auth.test.ts", Line: 2, Text: `test("multiline", () => {`},
		{Path: "src/auth.test.ts", Line: 3, Text: `  assertHelper();`},
		{Path: "src/auth.test.ts", Line: 4, Text: `});`},
		{Path: "internal/auth/auth_test.go", Line: 1, Text: `func TestReal(t *testing.T) { check(t) }`},
		{Path: "crates/core/src/lib.rs", Line: 1, Text: `#[test]`},
		{Path: "crates/core/src/lib.rs", Line: 2, Text: `fn real_test() { assert_eq!(2, 1 + 1); }`},
		// Pointer deref lines starting with * and code after closing */ must not false-positive.
		{Path: "internal/auth/ptr_test.go", Line: 1, Text: `func TestSetFlag(t *testing.T) {`},
		{Path: "internal/auth/ptr_test.go", Line: 2, Text: `	*enabled = true`},
		{Path: "internal/auth/ptr_test.go", Line: 3, Text: `}`},
		{Path: "src/after_block.test.ts", Line: 1, Text: `it("checks value", () => { /* setup`},
		{Path: "src/after_block.test.ts", Line: 2, Text: ` */ expect(1).toBe(1); });`},
		// Non-test file calling a function named test() must not trigger
		{Path: "src/regex.ts", Line: 1, Text: `test("abc", () => {});`},
		// Suppressed empty test
		{Path: "src/suppressed.test.ts", Line: 1, Text: `// slophound-ignore: SLOP-TEST-EMPTY compile-time type test`},
		{Path: "src/suppressed.test.ts", Line: 2, Text: `it("typechecks", () => {});`},
		// Partial diff on disk-backed Python test with real assertion below
		{Path: "tests/test_real.py", Line: 1, Text: `def test_with_body():`},
		{Path: "tests/test_real.py", Line: 2, Text: `    pass`},
	}
	if got := ScanLinesWithRepo(clean, dir); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-TEST-EMPTY findings on clean/suppressed tests, got %+v", got)
	}

	// Fast mode must skip SLOP-TEST-EMPTY.
	empty := []gitdiff.AddedLine{
		{Path: "src/auth.test.ts", Line: 1, Text: `it("empty", () => {});`},
	}
	if got := ScanWithOptions(&gitdiff.DiffResult{AddedLines: empty}, Options{Fast: true}); len(got) != 0 {
		t.Fatalf("expected Fast mode to skip SLOP-TEST-EMPTY, got %+v", got)
	}
}
