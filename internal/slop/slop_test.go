package slop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

func loadFixtureLines(t *testing.T, fixtureName, targetPath string) []gitdiff.AddedLine {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", fixtureName))
	if err != nil {
		t.Fatalf("read fixture %s: %v", fixtureName, err)
	}
	rawLines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	out := make([]gitdiff.AddedLine, 0, len(rawLines))
	for i, text := range rawLines {
		out = append(out, gitdiff.AddedLine{
			Path: targetPath,
			Line: i + 1,
			Text: text,
		})
	}
	return out
}

func TestSlopStubRulesAndExemptions(t *testing.T) {
	badLines := loadFixtureLines(t, "stubs_bad.txt", "src/service.py")
	findings := ScanLines(badLines)
	if len(findings) != len(badLines) {
		t.Fatalf("got %d SLOP-STUB findings, want %d: %+v", len(findings), len(badLines), findings)
	}
	for i, f := range findings {
		if f.RuleID != "SLOP-STUB" || f.Line != i+1 || f.Path != "src/service.py" {
			t.Fatalf("finding %d = %+v, want SLOP-STUB at src/service.py:%d", i, f, i+1)
		}
	}

	cleanLines := loadFixtureLines(t, "stubs_clean.txt", "src/service.go")
	if got := ScanLines(cleanLines); len(got) != 0 {
		t.Fatalf("expected 0 findings on stubs_clean.txt, got %+v", got)
	}

	// Non-production paths must be exempted from SLOP-STUB.
	exemptPaths := []string{
		"tests/helper.py",
		"test/stub.ts",
		"__tests__/mock.ts",
		"testdata/sample.go",
		"examples/demo.py",
		"README.md",
		"internal/foo/bar_test.go",
		"src/app.test.ts",
		"src/app.spec.ts",
		"tests/test_auth.py",
		"pkg/auth_test.py",
	}
	for _, p := range exemptPaths {
		lines := loadFixtureLines(t, "stubs_bad.txt", p)
		for _, f := range ScanLines(lines) {
			if f.RuleID == "SLOP-STUB" {
				t.Fatalf("path %q should be exempted from SLOP-STUB, got %+v", p, f)
			}
		}
	}
}

func TestSlopStubPythonAbstractContext(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "src/ports.py", Line: 1, Text: "from abc import ABC, abstractmethod"},
		{Path: "src/ports.py", Line: 2, Text: "class Port(ABC):"},
		{Path: "src/ports.py", Line: 3, Text: "    def send(self, payload: bytes) -> None:"},
		{Path: "src/ports.py", Line: 4, Text: "        raise NotImplementedError"},
		{Path: "src/ports.py", Line: 5, Text: "class Concrete:"},
		{Path: "src/ports.py", Line: 6, Text: "    @abstractmethod"},
		{Path: "src/ports.py", Line: 7, Text: "    def hook(self) -> None:"},
		{Path: "src/ports.py", Line: 8, Text: "        raise NotImplementedError"},
		{Path: "src/ports.py", Line: 9, Text: "    def missing(self) -> None:"},
		{Path: "src/ports.py", Line: 10, Text: "        raise NotImplementedError"},
	}
	findings := ScanLines(lines)
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1 (only Concrete.missing): %+v", len(findings), findings)
	}
	if findings[0].RuleID != "SLOP-STUB" || findings[0].Line != 10 {
		t.Fatalf("unexpected finding: %+v", findings[0])
	}
}

func TestSlopSilenceDistinguishesJustifiedVsBare(t *testing.T) {
	bad := loadFixtureLines(t, "silence_bad.txt", "src/handler.ts")
	findings := ScanLines(bad)
	if len(findings) != len(bad) {
		t.Fatalf("got %d SLOP-SILENCE findings, want %d: %+v", len(findings), len(bad), findings)
	}
	for i, f := range findings {
		if f.RuleID != "SLOP-SILENCE" || f.Line != i+1 {
			t.Fatalf("finding %d = %+v, want SLOP-SILENCE line %d", i, f, i+1)
		}
	}

	clean := loadFixtureLines(t, "silence_clean.txt", "src/handler.ts")
	if got := ScanLines(clean); len(got) != 0 {
		t.Fatalf("expected 0 findings on justified suppressions, got %+v", got)
	}

	// Regression: odd Rust lifetime quote must not mask #[allow(warnings)],
	// quoted fake reasons must not bypass it, and Go/JS raw strings must not false-positive.
	rustBad := []gitdiff.AddedLine{
		{Path: "src/lib.rs", Line: 1, Text: `fn f<'a>(s: &'a str) {} #[allow(warnings)]`},
		{Path: "src/lib.rs", Line: 2, Text: `#[allow(warnings)] fn g<'static>(s: &'static str) {}`},
		{Path: "src/lib.rs", Line: 3, Text: `let _ = "#[allow(warnings)] // fake"; #[allow(warnings)]`},
		{Path: "src/slop_test.go", Line: 4, Text: "let _ = `#[allow(warnings)]`"},
	}
	rustFindings := ScanLines(rustBad)
	if len(rustFindings) != 3 {
		t.Fatalf("expected 3 SLOP-SILENCE findings on Rust lifetimes/fake-string with #[allow(warnings)], got %+v", rustFindings)
	}
}

func TestSlopTestSkip(t *testing.T) {
	bad := loadFixtureLines(t, "test_skip_bad.txt", "tests/suite.test.ts")
	findings := ScanLines(bad)
	if len(findings) != len(bad) {
		t.Fatalf("got %d SLOP-TEST-SKIP findings, want %d: %+v", len(findings), len(bad), findings)
	}
	for i, f := range findings {
		if f.RuleID != "SLOP-TEST-SKIP" || f.Line != i+1 {
			t.Fatalf("finding %d = %+v, want SLOP-TEST-SKIP line %d", i, f, i+1)
		}
	}

	// Conditional skipif should not trigger bare skip rule.
	clean := []gitdiff.AddedLine{
		{Path: "tests/test_env.py", Line: 1, Text: "@pytest.mark.skipif(sys.platform == 'win32', reason='posix only')"},
		{Path: "tests/test_env.py", Line: 2, Text: "def test_posix_perms():"},
		{Path: "tests/test_env.py", Line: 3, Text: "    assert True"},
	}
	if got := ScanLines(clean); len(got) != 0 {
		t.Fatalf("expected 0 findings for conditional skipif, got %+v", got)
	}
}

func TestSlopSwallow(t *testing.T) {
	bad := loadFixtureLines(t, "swallow_bad.txt", "src/worker.ts")
	findings := ScanLines(bad)
	wantLines := []int{1, 4, 8, 11}
	if len(findings) != len(wantLines) {
		t.Fatalf("got %d SLOP-SWALLOW findings, want %d: %+v", len(findings), len(wantLines), findings)
	}
	for i, wantLine := range wantLines {
		if findings[i].RuleID != "SLOP-SWALLOW" || findings[i].Line != wantLine {
			t.Fatalf("finding %d = %+v, want SLOP-SWALLOW line %d", i, findings[i], wantLine)
		}
	}

	clean := []gitdiff.AddedLine{
		{Path: "src/worker.ts", Line: 1, Text: "try { work(); } catch (err) { logError(err); }"},
		{Path: "src/worker.py", Line: 1, Text: "try:"},
		{Path: "src/worker.py", Line: 2, Text: "    work()"},
		{Path: "src/worker.py", Line: 3, Text: "except ValueError as exc:"},
		{Path: "src/worker.py", Line: 4, Text: "    logger.warning(exc)"},
	}
	if got := ScanLines(clean); len(got) != 0 {
		t.Fatalf("expected 0 findings on handled catch/except, got %+v", got)
	}
}

func TestSlopConflictIsUnsuppressibleAndDebugExclusions(t *testing.T) {
	conflictLines := []gitdiff.AddedLine{
		{Path: "src/app.go", Line: 1, Text: "// slophound-ignore: SLOP-CONFLICT resolving in next commit"},
		{Path: "src/app.go", Line: 2, Text: strings.Repeat("<", 7) + " HEAD"},
		{Path: "src/app.go", Line: 3, Text: strings.Repeat("=", 7)},
		{Path: "src/app.go", Line: 4, Text: strings.Repeat(">", 7) + " origin/main"},
	}
	findings := ScanLines(conflictLines)
	if len(findings) != 3 {
		t.Fatalf("expected 3 unsuppressible SLOP-CONFLICT findings, got %+v", findings)
	}
	for i, f := range findings {
		if f.RuleID != "SLOP-CONFLICT" || f.Line != i+2 {
			t.Fatalf("finding %d = %+v, want SLOP-CONFLICT at line %d", i, f, i+2)
		}
	}

	debugLines := loadFixtureLines(t, "debug_bad.txt", "src/debug.php")
	debugFindings := ScanLines(debugLines)
	if len(debugFindings) != len(debugLines) {
		t.Fatalf("got %d SLOP-DEBUG findings, want %d: %+v", len(debugFindings), len(debugLines), debugFindings)
	}
	for i, f := range debugFindings {
		if f.RuleID != "SLOP-DEBUG" {
			t.Fatalf("finding %d = %+v, want SLOP-DEBUG", i, f)
		}
	}

	// Ensure non-debug identifiers like add() and docs/fixtures are excluded.
	cleanDebug := []gitdiff.AddedLine{
		{Path: "src/math.php", Line: 1, Text: "$sum = add(1, 2);"},
		{Path: "docs/guide.md", Line: 1, Text: "Run `pdb.set_trace()` locally."},
		{Path: "tests/fixtures/debug.py", Line: 1, Text: "breakpoint()"},
	}
	if got := ScanLines(cleanDebug); len(got) != 0 {
		t.Fatalf("expected 0 findings on add()/docs/fixtures, got %+v", got)
	}
}

func TestSlopNarration(t *testing.T) {
	bad := loadFixtureLines(t, "narration_bad.txt", "src/parser.go")
	findings := ScanLines(bad)
	if len(findings) != len(bad) {
		t.Fatalf("got %d SLOP-NARRATION findings, want %d: %+v", len(findings), len(bad), findings)
	}

	clean := []gitdiff.AddedLine{
		{Path: "src/parser.go", Line: 1, Text: "// Parse fixed header length before reading payload"},
		{Path: "src/parser.go", Line: 2, Text: "// Validate newly added entries against allowlist"},
	}
	if got := ScanLines(clean); len(got) != 0 {
		t.Fatalf("expected 0 findings on non-narration comments, got %+v", got)
	}
}

func TestSlopIgnoreReasonEnforcement(t *testing.T) {
	lines := loadFixtureLines(t, "ignore_cases.txt", "src/adapter.ts")
	findings := ScanLines(lines)
	// Lines 2, 4 (missing/empty ignore reason for SLOP-STUB), line 9 (missing ignore reason for SLOP-SILENCE) should fail.
	want := []struct {
		rule string
		line int
	}{
		{rule: "SLOP-STUB", line: 2},
		{rule: "SLOP-STUB", line: 4},
		{rule: "SLOP-SILENCE", line: 9},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d: %+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Line != w.line {
			t.Fatalf("finding %d = %+v, want %s at line %d", i, findings[i], w.rule, w.line)
		}
	}
}

func TestSlopTestdataSkippedByDefault(t *testing.T) {
	lines := loadFixtureLines(t, "stubs_bad.txt", "internal/slop/testdata/stubs_bad.txt")
	if got := ScanLines(lines); len(got) != 0 {
		t.Fatalf("expected testdata/ path to be skipped, got %+v", got)
	}
}

func TestSlopIgnoreSameLineBlockCommentDoesNotTreatTrailingCodeAsReason(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "src/stub.ts", Line: 1, Text: `/* slophound-ignore: SLOP-STUB */ throw new Error("Not implemented");`},
		{Path: "src/stub.ts", Line: 2, Text: `/* slophound-ignore: SLOP-STUB intentional stub */ throw new Error("Not implemented");`},
		{Path: "src/spec.rs", Line: 1, Text: "fn f(s: &'static str) { #[ignore] }"},
	}
	findings := ScanLines(lines)
	if len(findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(findings), findings)
	}
	if findings[0].RuleID != "SLOP-STUB" || findings[0].Line != 1 {
		t.Fatalf("finding 0 = %+v, want SLOP-STUB line 1", findings[0])
	}
	if findings[1].RuleID != "SLOP-TEST-SKIP" || findings[1].Line != 1 {
		t.Fatalf("finding 1 = %+v, want SLOP-TEST-SKIP line 1", findings[1])
	}
}

func TestSlopFastModeFiltersToConflictStubSilenceDebug(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "src/app.ts", Line: 1, Text: strings.Repeat("<", 7) + " HEAD"},
		{Path: "src/app.ts", Line: 2, Text: `throw new Error("not implemented");`},
		{Path: "src/app.ts", Line: 3, Text: "// @ts-ignore"},
		{Path: "src/app.ts", Line: 4, Text: "debugger;"},
		{Path: "src/app.ts", Line: 5, Text: "try { work(); } catch (e) {}"},
		{Path: "src/app.ts", Line: 6, Text: "// added in pr #12"},
		{Path: "tests/app.test.ts", Line: 1, Text: `it.skip("x", () => {});`},
		{Path: "tsconfig.json", Line: 1, Text: `{"compilerOptions":{"strict":false}}`},
		{Path: "src/custom.ts", Line: 1, Text: "forbiddenHelper();"},
	}
	// Add 20 duplicated lines and a 160-line Go function that must be skipped in Fast mode.
	for i := 0; i < 20; i++ {
		lines = append(lines, gitdiff.AddedLine{Path: "src/dupA.ts", Line: i + 1, Text: fmt.Sprintf("const step_%02d = run(%d);", i, i)})
	}
	for i := 0; i < 20; i++ {
		lines = append(lines, gitdiff.AddedLine{Path: "src/dupB.ts", Line: i + 1, Text: fmt.Sprintf("const step_%02d = run(%d);", i, i)})
	}
	lines = append(lines, gitdiff.AddedLine{Path: "src/big.go", Line: 1, Text: "func hugeFastSkip() {"})
	for i := 0; i < 160; i++ {
		lines = append(lines, gitdiff.AddedLine{Path: "src/big.go", Line: i + 2, Text: fmt.Sprintf("\t_ = %d", i)})
	}
	lines = append(lines, gitdiff.AddedLine{Path: "src/big.go", Line: 162, Text: "}"})

	opts := Options{
		Fast: true,
		CustomRules: []CustomRuleSpec{
			{ID: "CUSTOM-FORBID", Message: "no forbiddenHelper", Pattern: `forbiddenHelper`},
		},
	}
	fastFindings := ScanWithOptions(&gitdiff.DiffResult{AddedLines: lines}, opts)
	seen := make(map[string]int)
	for _, f := range fastFindings {
		seen[f.RuleID]++
	}
	for _, want := range []string{"SLOP-CONFLICT", "SLOP-STUB", "SLOP-SILENCE", "SLOP-DEBUG"} {
		if seen[want] != 1 {
			t.Fatalf("expected 1 %s in fast mode, got %+v", want, fastFindings)
		}
	}
	if len(fastFindings) != 4 {
		t.Fatalf("expected strictly 4 findings in fast mode (no test-skip/swallow/narration/config-weaken/custom/dup/mega-func), got %+v", fastFindings)
	}

	opts.Fast = false
	fullFindings := ScanWithOptions(&gitdiff.DiffResult{AddedLines: lines}, opts)
	fullSeen := make(map[string]bool)
	for _, f := range fullFindings {
		fullSeen[f.RuleID] = true
	}
	for _, wantFull := range []string{"SLOP-TEST-SKIP", "SLOP-SWALLOW", "SLOP-NARRATION", "SLOP-CONFIG-WEAKEN", "CUSTOM-FORBID", "SLOP-DUP-BLOCK", "SLOP-MEGA-FUNC"} {
		if !fullSeen[wantFull] {
			t.Fatalf("expected %s in full mode, got %+v", wantFull, fullFindings)
		}
	}
}
