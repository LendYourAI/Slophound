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
		// Non-test fit() calls in ML/math code must not false-positive.
		{Path: "src/model.ts", Line: 1, Text: `const trained = model.fit(samples);`},
		{Path: "src/model.ts", Line: 2, Text: `const res = fit(samples, weights);`},
	}
	if got := ScanLines(clean); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-TEST-SKIP findings for justified skips and non-test fit(), got %+v", got)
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
