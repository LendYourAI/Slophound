package rust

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
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]\nname=\"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !p.Detect(dir) {
		t.Fatalf("expected Detect=true with Cargo.toml")
	}
}

func TestRustRulesPassFailAndIgnore(t *testing.T) {
	p := New()

	lines := []gitdiff.AddedLine{
		// RS-UNWRAP fail in src/, exempt in #[cfg(test)], tests/, and suppressed with reason
		{Path: "src/lib.rs", Line: 1, Text: "let v = opt.unwrap();"},
		{Path: "src/lib.rs", Line: 2, Text: "let safe = opt.unwrap(); // slophound-ignore: RS-UNWRAP invariant checked above"},
		{Path: "src/lib.rs", Line: 3, Text: "#[cfg(test)]"},
		{Path: "src/lib.rs", Line: 4, Text: "mod tests {"},
		{Path: "src/lib.rs", Line: 5, Text: "    fn it_works() { let x = Some(1).unwrap(); dbg!(x); }"},
		{Path: "src/lib.rs", Line: 6, Text: "}"},
		{Path: "tests/integration.rs", Line: 1, Text: "let y = Some(2).unwrap();"},
		// RS-PLACEHOLDER fail in prod src/
		{Path: "src/worker.rs", Line: 1, Text: "todo!();"},
		{Path: "src/worker.rs", Line: 2, Text: "unimplemented!();"},
		{Path: "src/worker.rs", Line: 3, Text: "dbg!(state);"},
		// RS-UNSAFE-SAFETY fail without // SAFETY: and pass with // SAFETY:
		{Path: "src/ffi.rs", Line: 1, Text: "unsafe { raw_ptr.read() }"},
		{Path: "src/ffi.rs", Line: 2, Text: "// SAFETY: ptr is non-null and aligned for T"},
		{Path: "src/ffi.rs", Line: 3, Text: "unsafe { raw_ptr.read() }"},
		{Path: "src/ffi.rs", Line: 4, Text: "unsafe { raw_ptr.read() } // SAFETY: static immutable buffer"},
	}

	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{AddedLines: lines},
	})

	want := []struct {
		rule string
		path string
		line int
	}{
		{"RS-UNWRAP", "src/lib.rs", 1},
		{"RS-PLACEHOLDER", "src/worker.rs", 1},
		{"RS-PLACEHOLDER", "src/worker.rs", 2},
		{"RS-PLACEHOLDER", "src/worker.rs", 3},
		{"RS-UNSAFE-SAFETY", "src/ffi.rs", 1},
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

func TestRustLifetimesAndRawStringsRegression(t *testing.T) {
	p := New()
	lines := []gitdiff.AddedLine{
		{Path: "src/lifetimes.rs", Line: 1, Text: "let s: &'static str = val.unwrap();"},
		{Path: "src/lifetimes.rs", Line: 2, Text: "fn f(s: &'static str) { unsafe { ptr::read(s.as_ptr()) } }"},
		{Path: "src/lifetimes.rs", Line: 3, Text: "fn g(s: &'static str) { todo!() }"},
		{Path: "src/lifetimes.rs", Line: 4, Text: `let r = r#"let _ = val.unwrap(); // todo!()"#;`},
		{Path: "src/lifetimes.rs", Line: 5, Text: "let ch = 'x'; let esc = '\\''; let _ = ch; let _ = esc;"},
		{Path: "src/lifetimes.rs", Line: 6, Text: "#[cfg(test)] mod tests { fn helper(s: &'static str) { let _ = val.unwrap(); } }"},
		{Path: "src/lifetimes.rs", Line: 7, Text: "pub fn prod_after_single_line_cfg_test() { let _ = val.unwrap(); }"},
		{Path: "src/lifetimes.rs", Line: 8, Text: "#[cfg(test)] mod external_tests;"},
		{Path: "src/lifetimes.rs", Line: 9, Text: "pub fn prod_after_mod_decl() { todo!() }"},
		{Path: "src/lifetimes.rs", Line: 10, Text: `let attr_literal = "#[cfg(test)]";`},
		{Path: "src/lifetimes.rs", Line: 11, Text: "pub fn prod_after_attr_string() { let _ = val.unwrap(); }"},
		{Path: "src/lifetimes.rs", Line: 12, Text: "#[test]"},
		{Path: "src/lifetimes.rs", Line: 13, Text: "fn array_param_test(buf: [u8; 4])"},
		{Path: "src/lifetimes.rs", Line: 14, Text: "{ let _ = val.unwrap(); }"},
	}

	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{AddedLines: lines},
	})

	want := []struct {
		rule string
		line int
	}{
		{"RS-UNWRAP", 1},
		{"RS-UNSAFE-SAFETY", 2},
		{"RS-PLACEHOLDER", 3},
		{"RS-UNWRAP", 7},
		{"RS-PLACEHOLDER", 9},
		{"RS-UNWRAP", 11},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Line != w.line {
			t.Fatalf("finding %d = %+v, want %+v", i, findings[i], w)
		}
	}
}

func TestRustMultilineUnsafeBlock(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "src/ffi.rs", Line: 1, Text: "unsafe"},
		{Path: "src/ffi.rs", Line: 2, Text: "{"},
		{Path: "src/ffi.rs", Line: 3, Text: "    std::ptr::null::<u8>();"},
		{Path: "src/ffi.rs", Line: 4, Text: "}"},
		{Path: "src/ffi.rs", Line: 6, Text: "unsafe"},
		{Path: "src/ffi.rs", Line: 7, Text: "fn raw_wrapper() {}"},
	}
	findings := New().Check(packs.CheckInput{Diff: &gitdiff.DiffResult{AddedLines: lines}})
	if len(findings) != 1 || findings[0].RuleID != "RS-UNSAFE-SAFETY" || findings[0].Line != 1 {
		t.Fatalf("expected only line 1 multiline unsafe block, got %+v", findings)
	}
}
