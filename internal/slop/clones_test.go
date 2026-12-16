package slop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

func makeAddedLines(path string, startLine int, texts []string) []gitdiff.AddedLine {
	out := make([]gitdiff.AddedLine, 0, len(texts))
	for i := 0; i < len(texts); i++ {
		out = append(out, gitdiff.AddedLine{
			Path: path,
			Line: startLine + i,
			Text: texts[i],
		})
	}
	return out
}

func filterFindingsByRule(findings []Finding, ruleID string) []Finding {
	var out []Finding
	for i := 0; i < len(findings); i++ {
		if findings[i].RuleID == ruleID {
			out = append(out, findings[i])
		}
	}
	return out
}

func uniqueBlockLines(prefix string, count int) []string {
	lines := make([]string, 0, count)
	for i := 0; i < count; i++ {
		lines = append(lines, fmt.Sprintf("    %s_step_%02d = process(%q, %d)", prefix, i, prefix, i))
	}
	return lines
}

func TestDupBlockAcrossAndWithinFiles(t *testing.T) {
	block := make([]string, 0, 26)
	for i := 0; i < 20; i++ {
		block = append(block, fmt.Sprintf("  val_%02d := computeStep(%d, input)", i, i))
		if i == 5 {
			block = append(block, "", "  // blank and comment lines must be ignored", "  {", "  }")
		}
	}
	// Re-formatted spacing copy (tabs vs spaces, different comment, extra braces)
	// should normalize to the same 20 non-trivial lines and trigger once (no window spam).
	copyBlock := make([]string, 0, 22)
	for i := 0; i < 20; i++ {
		copyBlock = append(copyBlock, fmt.Sprintf("\tval_%02d   :=   computeStep(%d,   input)", i, i))
		if i == 10 {
			copyBlock = append(copyBlock, "\t// different comment here", "")
		}
	}

	var added []gitdiff.AddedLine
	added = append(added, makeAddedLines("internal/svc/alpha.go", 10, block)...)
	added = append(added, makeAddedLines("internal/svc/beta.go", 20, copyBlock)...)

	findings := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: added}), "SLOP-DUP-BLOCK")
	if len(findings) != 1 {
		t.Fatalf("got %d SLOP-DUP-BLOCK findings across files, want 1 (no overlapping spam): %+v", len(findings), findings)
	}
	if findings[0].Path != "internal/svc/beta.go" || findings[0].Line != 20 {
		t.Fatalf("unexpected finding location: %+v", findings[0])
	}

	// Within the same file separated by a few unique lines.
	var intra []gitdiff.AddedLine
	intraLines := append([]string{}, block...)
	intraLines = append(intraLines, "  uniqueSeparatorA()", "  uniqueSeparatorB()")
	intraLines = append(intraLines, copyBlock...)
	intra = append(intra, makeAddedLines("internal/svc/gamma.go", 1, intraLines)...)

	intraFindings := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: intra}), "SLOP-DUP-BLOCK")
	if len(intraFindings) != 1 {
		t.Fatalf("got %d intra-file SLOP-DUP-BLOCK findings, want 1: %+v", len(intraFindings), intraFindings)
	}
}

func TestDupBlockNegativeAndSuppression(t *testing.T) {
	// 17 non-trivial lines + comments/braces (< 18 threshold) must not trigger.
	shortBlock := make([]string, 0, 24)
	for i := 0; i < 17; i++ {
		shortBlock = append(shortBlock, fmt.Sprintf("  item_%02d := build(%d)", i, i))
	}
	shortBlock = append(shortBlock, "  // trailing comment", "  }", "  {", "")

	var shortDiff []gitdiff.AddedLine
	shortDiff = append(shortDiff, makeAddedLines("src/a.go", 1, shortBlock)...)
	shortDiff = append(shortDiff, makeAddedLines("src/b.go", 1, shortBlock)...)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: shortDiff}), "SLOP-DUP-BLOCK"); len(got) != 0 {
		t.Fatalf("expected 0 findings for 17-line block, got %+v", got)
	}

	// Non-prod paths (tests, testdata, docs) must be excluded.
	block20 := uniqueBlockLines("dup", 20)
	var nonProd []gitdiff.AddedLine
	nonProd = append(nonProd, makeAddedLines("internal/svc/a_test.go", 1, block20)...)
	nonProd = append(nonProd, makeAddedLines("internal/svc/b_test.go", 1, block20)...)
	nonProd = append(nonProd, makeAddedLines("docs/guide.md", 1, block20)...)
	nonProd = append(nonProd, makeAddedLines("internal/slop/testdata/sample.go", 1, block20)...)
	nonProd = append(nonProd, makeAddedLines("tests/ServiceTest.php", 1, block20)...)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: nonProd}), "SLOP-DUP-BLOCK"); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-DUP-BLOCK findings in tests/docs/testdata, got %+v", got)
	}

	// Suppression via slophound-ignore on preceding line.
	var suppressed []gitdiff.AddedLine
	suppressed = append(suppressed, makeAddedLines("src/one.go", 1, block20)...)
	copyWithIgnore := append([]string{"// slophound-ignore: SLOP-DUP-BLOCK intentional generated adapter"}, block20...)
	suppressed = append(suppressed, makeAddedLines("src/two.go", 1, copyWithIgnore)...)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: suppressed}), "SLOP-DUP-BLOCK"); len(got) != 0 {
		t.Fatalf("expected 0 findings when suppressed via slophound-ignore, got %+v", got)
	}
}

func TestMegaFuncAllLanguagesPositive(t *testing.T) {
	makeBody := func(line string, n int) []string {
		out := make([]string, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, line)
		}
		return out
	}

	t.Run("go_mega_func", func(t *testing.T) {
		lines := []string{"func hugeGoHandler(x int) int {"}
		lines = append(lines, makeBody("    x++", 150)...)
		lines = append(lines, "    return x", "}")
		added := makeAddedLines("internal/app/handler.go", 1, lines)
		got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: added}), "SLOP-MEGA-FUNC")
		if len(got) != 1 || got[0].Line != 1 {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC at line 1, got %+v", got)
		}
	})

	t.Run("ts_arrow_and_method", func(t *testing.T) {
		arrow := []string{"export const hugeArrow = async (req: Request): Promise<void> => {"}
		arrow = append(arrow, makeBody("  const a = req.url;", 151)...)
		arrow = append(arrow, "};")
		added := makeAddedLines("src/routes/handler.ts", 10, arrow)
		got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: added}), "SLOP-MEGA-FUNC")
		if len(got) != 1 || got[0].Line != 10 {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC on TS arrow at line 10, got %+v", got)
		}

		method := []string{"class Controller {", "  async hugeMethod(id: string): Promise<void> {"}
		method = append(method, makeBody("    this.step();", 151)...)
		method = append(method, "  }", "}")
		addedM := makeAddedLines("src/routes/ctrl.ts", 1, method)
		gotM := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: addedM}), "SLOP-MEGA-FUNC")
		if len(gotM) != 1 || gotM[0].Line != 2 {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC on TS method at line 2, got %+v", gotM)
		}
	})

	t.Run("python_mega_func", func(t *testing.T) {
		py := []string{
			"async def huge_pipeline(ctx):",
			`    """multi-line`,
			"docstring at col 0 must not prematurely close",
			`    """`,
		}
		py = append(py, makeBody("    ctx.step()", 150)...)
		py = append(py, "def tiny_helper():", "    return 1")
		added := makeAddedLines("src/worker.py", 1, py)
		got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: added}), "SLOP-MEGA-FUNC")
		if len(got) != 1 || got[0].Line != 1 {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC on Python def at line 1, got %+v", got)
		}
	})

	t.Run("rust_and_php_mega_func", func(t *testing.T) {
		rs := []string{"pub async fn huge_rust<'a>(s: &'a str) -> &'a str {"}
		rs = append(rs, makeBody("    let _x = s.len();", 150)...)
		rs = append(rs, "    s", "}")
		gotRs := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/lib.rs", 5, rs)}), "SLOP-MEGA-FUNC")
		if len(gotRs) != 1 || gotRs[0].Line != 5 {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC on Rust fn at line 5, got %+v", gotRs)
		}

		php := []string{"class Service {", "    public function hugeAction(array $in): array {"}
		php = append(php, makeBody("        $in[] = 1;", 150)...)
		php = append(php, "        return $in;", "    }", "}")
		gotPHP := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Service.php", 1, php)}), "SLOP-MEGA-FUNC")
		if len(gotPHP) != 1 || gotPHP[0].Line != 2 {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC on PHP method at line 2, got %+v", gotPHP)
		}
	})
}

func TestMegaFuncSmallHelpersCommentsAndConfig(t *testing.T) {
	// 25 small helper functions with braces in comments/strings/regexes/lifetimes
	// totaling > 200 lines must NOT false-trigger.
	var lines []string
	for i := 0; i < 25; i++ {
		lines = append(lines,
			fmt.Sprintf("func helper_%02d(s string) string {", i),
			`    // comment with unmatched { { {`,
			`    /* block comment with } */`,
			`    raw := `+"`unmatched { in raw literal`",
			`    quoted := "}}}"`,
			`    if len(s) > 0 { return s + quoted + raw }`,
			`    return ""`,
			`}`,
		)
	}
	goAdded := makeAddedLines("internal/app/helpers.go", 1, lines)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: goAdded}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-MEGA-FUNC findings on 25 small Go helpers, got %+v", got)
	}

	// TS class with many small methods, template strings `${x}`, regex `/{/`, and calls.
	var tsLines []string
	tsLines = append(tsLines, "export class SmallMethods {")
	for i := 0; i < 25; i++ {
		tsLines = append(tsLines,
			fmt.Sprintf("  async method%02d(id: string): Promise<string> {", i),
			"    const msg = `item ${id} {raw}`;",
			"    const re = /{+/;",
			"    this.helperCall(",
			"      msg",
			"    );",
			"    if (re.test(msg)) {",
			"      return msg;",
			"    }",
			"    return id;",
			"  }",
		)
	}
	tsLines = append(tsLines, "}")
	tsAdded := makeAddedLines("src/small_methods.ts", 1, tsLines)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: tsAdded}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-MEGA-FUNC findings on 25 small TS methods, got %+v", got)
	}

	// Custom MaxFunctionLines, DisableMaxFunctionLines, test exclusion, and ignore directive.
	func40 := []string{"func fortyLines() {"}
	for i := 0; i < 38; i++ {
		func40 = append(func40, fmt.Sprintf("    _ = %d", i))
	}
	func40 = append(func40, "}")

	res40 := &gitdiff.DiffResult{AddedLines: makeAddedLines("src/forty.go", 1, func40)}
	if got := filterFindingsByRule(ScanWithOptions(res40, Options{MaxFunctionLines: 30}), "SLOP-MEGA-FUNC"); len(got) != 1 {
		t.Fatalf("expected 1 finding with MaxFunctionLines=30, got %+v", got)
	}
	if got := filterFindingsByRule(ScanWithOptions(res40, Options{DisableMaxFunctionLines: true}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 findings when DisableMaxFunctionLines=true, got %+v", got)
	}

	// Test files and suppressed functions must not trigger.
	testRes := &gitdiff.DiffResult{AddedLines: makeAddedLines("src/forty_test.go", 1, func40)}
	if got := filterFindingsByRule(ScanWithOptions(testRes, Options{MaxFunctionLines: 30}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 findings on *_test.go, got %+v", got)
	}

	suppressedFunc := append([]string{"// slophound-ignore: SLOP-MEGA-FUNC generated state machine"}, func40...)
	supRes := &gitdiff.DiffResult{AddedLines: makeAddedLines("src/gen.go", 1, suppressedFunc)}
	if got := filterFindingsByRule(ScanWithOptions(supRes, Options{MaxFunctionLines: 30}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 findings when suppressed, got %+v", got)
	}

	// Exact threshold (150 lines) must not trigger; 151 lines must trigger.
	exact150 := []string{"func exactBoundary() {"}
	for i := 0; i < 148; i++ {
		exact150 = append(exact150, "    x := 1; _ = x")
	}
	exact150 = append(exact150, "}")
	if len(exact150) != 150 {
		t.Fatalf("test setup error: len=%d, want 150", len(exact150))
	}
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/boundary.go", 1, exact150)}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 findings at exact 150-line boundary, got %+v", got)
	}

	// Verify return type object literal in TS arrow doesn't prematurely end header before =>.
	tsObjRet := []string{
		"export const build = (x: number): { ok: boolean } => {",
		"  return { ok: x > 0 };",
		"};",
	}
	if got := filterFindingsByRule(ScanWithOptions(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/arrow.ts", 1, tsObjRet)}, Options{MaxFunctionLines: 2}), "SLOP-MEGA-FUNC"); len(got) != 1 || !strings.Contains(got[0].Message, "(3 lines)") {
		t.Fatalf("expected 3-line finding on TS arrow with object return type, got %+v", got)
	}
}

func TestDupBlockFrontendExemptionsAndSvelteScriptExtraction(t *testing.T) {
	// .css, .scss, .html, and .svg must be exempted from SLOP-DUP-BLOCK.
	cssLines := make([]string, 0, 22)
	for i := 0; i < 22; i++ {
		cssLines = append(cssLines, fmt.Sprintf("  .card-%02d { display: grid; gap: %dpx; padding: %dpx; }", i, i+1, i+2))
	}
	htmlLines := make([]string, 0, 22)
	for i := 0; i < 22; i++ {
		htmlLines = append(htmlLines, fmt.Sprintf(`<div class="row-%02d"><span>Item %d</span></div>`, i, i))
	}
	svgLines := make([]string, 0, 22)
	for i := 0; i < 22; i++ {
		svgLines = append(svgLines, fmt.Sprintf(`<path d="M %d %d L %d %d" stroke="#111" fill="none" />`, i, i+1, i+2, i+3))
	}

	var exemptAdded []gitdiff.AddedLine
	exemptAdded = append(exemptAdded, makeAddedLines("src/styles/a.css", 1, cssLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/styles/b.css", 1, cssLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/styles/a.scss", 1, cssLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/styles/b.scss", 1, cssLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/views/a.html", 1, htmlLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/views/b.html", 1, htmlLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/icons/a.svg", 1, svgLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/icons/b.svg", 1, svgLines)...)
	exemptAdded = append(exemptAdded, makeAddedLines("src/styles/C.CSS", 1, cssLines)...)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: exemptAdded}), "SLOP-DUP-BLOCK"); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-DUP-BLOCK findings for .css/.scss/.html/.svg, got %+v", got)
	}

	// .svelte: identical markup + <style> + commented <!-- <script> --> must NOT trigger SLOP-DUP-BLOCK.
	svelteMarkupAndStyleA := []string{
		`<!-- <script> commented out block must not count </script> -->`,
		`<script lang="ts">`,
		`  export let label = "alpha";`,
		`</script>`,
	}
	svelteMarkupAndStyleA = append(svelteMarkupAndStyleA, htmlLines...)
	svelteMarkupAndStyleA = append(svelteMarkupAndStyleA, `<style>`)
	svelteMarkupAndStyleA = append(svelteMarkupAndStyleA, cssLines...)
	svelteMarkupAndStyleA = append(svelteMarkupAndStyleA, `</style>`)

	svelteMarkupAndStyleB := []string{
		`<!-- <script> commented out block must not count </script> -->`,
		`<script lang="ts">`,
		`  export let label = "beta";`,
		`</script>`,
	}
	svelteMarkupAndStyleB = append(svelteMarkupAndStyleB, htmlLines...)
	svelteMarkupAndStyleB = append(svelteMarkupAndStyleB, `<style>`)
	svelteMarkupAndStyleB = append(svelteMarkupAndStyleB, cssLines...)
	svelteMarkupAndStyleB = append(svelteMarkupAndStyleB, `</style>`)

	var svelteExempt []gitdiff.AddedLine
	svelteExempt = append(svelteExempt, makeAddedLines("src/Alpha.svelte", 1, svelteMarkupAndStyleA)...)
	svelteExempt = append(svelteExempt, makeAddedLines("src/Beta.svelte", 1, svelteMarkupAndStyleB)...)
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: svelteExempt}), "SLOP-DUP-BLOCK"); len(got) != 0 {
		t.Fatalf("expected 0 SLOP-DUP-BLOCK findings on .svelte markup/<style>, got %+v", got)
	}

	// .svelte: duplicated <script> logic MUST trigger SLOP-DUP-BLOCK with accurate 1-based line number.
	dupScript := uniqueBlockLines("sv", 20)
	svelteDupA := append([]string{"<!-- header -->", "<script", `  lang="ts">`, ""}, dupScript...)
	svelteDupA = append(svelteDupA, "</script>", "<div>ok</div>")
	svelteDupB := append([]string{"<div>top</div>", "<script lang=\"ts\">"}, dupScript...)
	svelteDupB = append(svelteDupB, "</script>")

	var svelteDupLines []gitdiff.AddedLine
	svelteDupLines = append(svelteDupLines, makeAddedLines("src/One.svelte", 1, svelteDupA)...)
	svelteDupLines = append(svelteDupLines, makeAddedLines("src/Two.svelte", 1, svelteDupB)...)
	gotSvelteDup := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: svelteDupLines}), "SLOP-DUP-BLOCK")
	if len(gotSvelteDup) != 1 {
		t.Fatalf("expected 1 SLOP-DUP-BLOCK in .svelte <script>, got %+v", gotSvelteDup)
	}
	if gotSvelteDup[0].Path != "src/Two.svelte" || gotSvelteDup[0].Line != 3 {
		t.Fatalf("expected finding at src/Two.svelte:3, got %+v", gotSvelteDup[0])
	}

	// Partial diff against disk repoDir: hunk inside existing <script> caught, hunk inside <style> ignored.
	repoDir := t.TempDir()
	diskSvelte := make([]string, 0, 60)
	diskSvelte = append(diskSvelte, `<script lang="ts">`)
	diskSvelte = append(diskSvelte, dupScript...)
	diskSvelte = append(diskSvelte, `</script>`, `<style>`)
	diskSvelte = append(diskSvelte, cssLines...)
	diskSvelte = append(diskSvelte, `</style>`)
	for _, rel := range []string{"src/DiskA.svelte", "src/DiskB.svelte"} {
		full := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(strings.Join(diskSvelte, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var partialDiff []gitdiff.AddedLine
	// Lines 2..21 are inside <script>, lines 24..45 are inside <style>.
	partialDiff = append(partialDiff, makeAddedLines("src/DiskA.svelte", 2, dupScript)...)
	partialDiff = append(partialDiff, makeAddedLines("src/DiskB.svelte", 2, dupScript)...)
	partialDiff = append(partialDiff, makeAddedLines("src/DiskA.svelte", 24, cssLines)...)
	partialDiff = append(partialDiff, makeAddedLines("src/DiskB.svelte", 24, cssLines)...)
	gotPartial := filterFindingsByRule(ScanWithOptions(&gitdiff.DiffResult{AddedLines: partialDiff}, Options{RepoDir: repoDir}), "SLOP-DUP-BLOCK")
	if len(gotPartial) != 1 || gotPartial[0].Path != "src/DiskB.svelte" || gotPartial[0].Line != 2 {
		t.Fatalf("expected 1 partial-diff .svelte <script> finding at src/DiskB.svelte:2, got %+v", gotPartial)
	}
}

func TestMegaFuncJSXComponentAndSvelteThresholds(t *testing.T) {
	makeJSXComponent := func(name string, bodyLines int) []string {
		lines := []string{fmt.Sprintf("export function %s() {", name)}
		for i := 0; i < bodyLines; i++ {
			lines = append(lines, fmt.Sprintf("  const v%d = %d;", i, i))
		}
		lines = append(lines, "  return <div>{v0}</div>;", "}")
		return lines
	}

	// 180-line component: passes .tsx/.jsx/.svelte (default 250), fails .ts/.go (default 150).
	tsx180 := makeJSXComponent("Card180", 177) // 180 lines total
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Card.tsx", 1, tsx180)}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 180-line .tsx component to pass default 250 threshold, got %+v", got)
	}
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Card.jsx", 1, tsx180)}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 180-line .jsx component to pass default 250 threshold, got %+v", got)
	}

	ts180 := []string{"export function logic180() {"}
	for i := 0; i < 178; i++ {
		ts180 = append(ts180, fmt.Sprintf("  const v%d = %d;", i, i))
	}
	ts180 = append(ts180, "}")
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/logic.ts", 1, ts180)}), "SLOP-MEGA-FUNC"); len(got) != 1 || !strings.Contains(got[0].Message, "max_function_lines (150)") {
		t.Fatalf("expected 180-line .ts function to fail max_function_lines (150), got %+v", got)
	}

	// 251-line component in .tsx and .jsx fails default max_jsx_component_lines (250).
	tsx251 := makeJSXComponent("HugeCard", 248) // 251 lines total
	for _, p := range []string{"src/Huge.tsx", "src/Huge.jsx"} {
		got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines(p, 1, tsx251)}), "SLOP-MEGA-FUNC")
		if len(got) != 1 || got[0].Line != 1 || !strings.Contains(got[0].Message, "max_jsx_component_lines (250)") {
			t.Fatalf("expected 1 SLOP-MEGA-FUNC for %s exceeding 250, got %+v", p, got)
		}
	}

	// .svelte <script> mega-func caught at accurate 1-based line number, while 180-line <script> + huge markup passes.
	svelte180 := append([]string{"<script lang=\"ts\">"}, ts180...)
	svelte180 = append(svelte180, "</script>")
	for i := 0; i < 200; i++ {
		svelte180 = append(svelte180, fmt.Sprintf("<div>row %d</div>", i))
	}
	if got := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Ok.svelte", 1, svelte180)}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 180-line .svelte <script> + 200-line markup to pass 250 threshold, got %+v", got)
	}

	svelte255 := []string{"<!-- leading comment -->", "<script lang=\"ts\">", "  export function hugeSvelteFn() {"}
	for i := 0; i < 253; i++ {
		svelte255 = append(svelte255, fmt.Sprintf("    const s%d = %d;", i, i))
	}
	svelte255 = append(svelte255, "  }", "</script>")
	gotSv := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Huge.svelte", 1, svelte255)}), "SLOP-MEGA-FUNC")
	if len(gotSv) != 1 || gotSv[0].Line != 3 || !strings.Contains(gotSv[0].Message, "max_jsx_component_lines (250)") {
		t.Fatalf("expected 1 SLOP-MEGA-FUNC at src/Huge.svelte:3, got %+v", gotSv)
	}

	// Custom MaxJSXComponentLines and DisableMaxJSXComponentLines.
	if got := filterFindingsByRule(ScanWithOptions(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Card.tsx", 1, tsx180)}, Options{MaxJSXComponentLines: 100}), "SLOP-MEGA-FUNC"); len(got) != 1 {
		t.Fatalf("expected finding when MaxJSXComponentLines=100, got %+v", got)
	}
	if got := filterFindingsByRule(ScanWithOptions(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/Huge.tsx", 1, tsx251)}, Options{DisableMaxJSXComponentLines: true}), "SLOP-MEGA-FUNC"); len(got) != 0 {
		t.Fatalf("expected 0 findings when DisableMaxJSXComponentLines=true, got %+v", got)
	}
}

func TestSvelteParserUTF8CaseFoldingAndJSLexicalCloseScript(t *testing.T) {
	// Multi-byte UTF-8 uppercase characters (İ U+0130, K U+212A) before <script> and </script>
	// must not panic or misalign byte offsets, and </script> inside JS strings/templates/comments/regexes
	// must not prematurely exit <script>.
	dupScript := uniqueBlockLines("utf", 20)
	svelteLines := []string{
		`<!-- İKİK multi-byte uppercase prefix --> <SCRIPT lang="ts">`,
		`  const singleQ = '</script>' + 'ok\'</script>';`,
		`  const doubleQ = "</script>" + "\"</script>";`,
		"  const tpl = `line1",
		"    </script>",
		"    ${`nested </script>`}`;",
		`  // </script> in line comment`,
		`  /*`,
		`    </script> in block comment`,
		`  */`,
		`  const re = /<\/script>/i;`,
		`  function matchClose() { return /<\/script>/; }`,
	}
	svelteLines = append(svelteLines, dupScript...)
	svelteLines = append(svelteLines, `  const afterUtf = "İKİK"; </SCRIPT >`, `<div>İKİK</div>`)

	otherSvelte := []string{`<script lang="ts">`}
	otherSvelte = append(otherSvelte, dupScript...)
	otherSvelte = append(otherSvelte, `</script>`)

	var added []gitdiff.AddedLine
	added = append(added, makeAddedLines("src/UtfA.svelte", 1, svelteLines)...)
	added = append(added, makeAddedLines("src/UtfB.svelte", 1, otherSvelte)...)

	dupFindings := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: added}), "SLOP-DUP-BLOCK")
	if len(dupFindings) != 1 || dupFindings[0].Path != "src/UtfB.svelte" || dupFindings[0].Line != 2 {
		t.Fatalf("expected 1 SLOP-DUP-BLOCK at src/UtfB.svelte:2 after JS literals containing </script>, got %+v", dupFindings)
	}

	// Verify mega-function spanning past </script> inside JS strings/comments/regexes is still measured accurately.
	megaSvelte := []string{
		`<div>İKİK</div> <script lang="ts">`,
		`  export function hugeWithCloseLiterals() {`,
		`    const a = '</script>';`,
		`    const b = "</script>";`,
		"    const c = `</script>`;",
		`    // </script>`,
		`    /* </script> */`,
		`    const r = /<\/script>/;`,
	}
	for i := 0; i < 250; i++ {
		megaSvelte = append(megaSvelte, fmt.Sprintf("    const x%d = %d;", i, i))
	}
	megaSvelte = append(megaSvelte, `    return a + b + c + r.source;`, `  }`, `</script>`)

	megaFindings := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: makeAddedLines("src/MegaLit.svelte", 1, megaSvelte)}), "SLOP-MEGA-FUNC")
	if len(megaFindings) != 1 || megaFindings[0].Line != 2 {
		t.Fatalf("expected 1 SLOP-MEGA-FUNC at src/MegaLit.svelte:2, got %+v", megaFindings)
	}
}
