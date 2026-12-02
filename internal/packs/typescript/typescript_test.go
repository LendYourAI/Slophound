package typescript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

func TestDetect(t *testing.T) {
	p := New()
	empty := t.TempDir()
	if p.Detect(empty) {
		t.Fatalf("expected Detect=false on empty dir")
	}

	withTSConfig := t.TempDir()
	if err := os.WriteFile(filepath.Join(withTSConfig, "tsconfig.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !p.Detect(withTSConfig) {
		t.Fatalf("expected Detect=true with tsconfig.json")
	}

	withPkg := t.TempDir()
	if err := os.WriteFile(filepath.Join(withPkg, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !p.Detect(withPkg) {
		t.Fatalf("expected Detect=true with package.json")
	}
}

func TestTypeScriptRulesPassFailAndIgnore(t *testing.T) {
	p := New()

	lines := []gitdiff.AddedLine{
		// TS-ANY failures
		{Path: "src/api.ts", Line: 1, Text: "export function parse(x: any) {"},
		{Path: "src/api.ts", Line: 2, Text: "  return x as any;"},
		// TS-ANY exempted in tests and suppressed with reason
		{Path: "src/api.test.ts", Line: 1, Text: "const stub = {} as any;"},
		{Path: "src/api.ts", Line: 3, Text: "const legacy = raw as any; // slophound-ignore: TS-ANY third-party SDK lacks types"},
		// TS-ANY rejected without reason
		{Path: "src/api.ts", Line: 4, Text: "// slophound-ignore: TS-ANY"},
		{Path: "src/api.ts", Line: 5, Text: "const bad = raw as any;"},
		// TS-EVAL fail & pass
		{Path: "src/run.js", Line: 1, Text: "const res = eval(userInput);"},
		{Path: "src/run.ts", Line: 2, Text: "const fn = new Function('a', body);"},
		{Path: "src/run.ts", Line: 3, Text: "const ok = myeval(userInput);"},
		// TS-DANGEROUS-HTML fail & pass
		{Path: "src/view.tsx", Line: 1, Text: "<div dangerouslySetInnerHTML={{ __html: rawHtml }} />"},
		{Path: "src/view.tsx", Line: 2, Text: "<div dangerouslySetInnerHTML={{ __html: DOMPurify.sanitize(rawHtml) }} />"},
		// TS-PUBLIC-SECRET fail & pass
		{Path: "src/env.ts", Line: 1, Text: "const key = process.env.NEXT_PUBLIC_STRIPE_SECRET_KEY;"},
		{Path: "src/env.ts", Line: 2, Text: "const pub = import.meta.env.VITE_API_BASE_URL;"},
		// TS-UNPINNED-DEP fail & pass
		{Path: "package.json", Line: 1, Text: `{`},
		{Path: "package.json", Line: 2, Text: `  "version": "latest",`},
		{Path: "package.json", Line: 3, Text: `  "dependencies": {`},
		{Path: "package.json", Line: 4, Text: `    "lodash": "latest",`},
		{Path: "package.json", Line: 5, Text: `    "zod": "^3.23.0"`},
		{Path: "package.json", Line: 6, Text: `  },`},
		{Path: "package.json", Line: 7, Text: `  "devDependencies": {`},
		{Path: "package.json", Line: 8, Text: `    "vitest": "*"`},
		{Path: "package.json", Line: 9, Text: `  }`},
		{Path: "package.json", Line: 10, Text: `}`},
	}

	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{AddedLines: lines},
	})

	want := []struct {
		rule string
		path string
		line int
	}{
		{"TS-ANY", "src/api.ts", 1},
		{"TS-ANY", "src/api.ts", 2},
		{"TS-ANY", "src/api.ts", 5},
		{"TS-EVAL", "src/run.js", 1},
		{"TS-EVAL", "src/run.ts", 2},
		{"TS-DANGEROUS-HTML", "src/view.tsx", 1},
		{"TS-PUBLIC-SECRET", "src/env.ts", 1},
		{"TS-UNPINNED-DEP", "package.json", 4},
		{"TS-UNPINNED-DEP", "package.json", 8},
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

func TestTypeScriptPackageJSONWithRepoContext(t *testing.T) {
	dir := t.TempDir()
	pkgJSON := `{
  "name": "demo",
  "version": "1.0.0",
  "dependencies": {
    "axios": "latest"
  },
  "scripts": {
    "build": "latest"
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	p := New()
	// Diff -U0 only includes the changed lines without section headers.
	findings := p.Check(packs.CheckInput{
		RepoDir: dir,
		Diff: &gitdiff.DiffResult{
			AddedLines: []gitdiff.AddedLine{
				{Path: "package.json", Line: 5, Text: `    "axios": "latest"`},
				{Path: "package.json", Line: 8, Text: `    "build": "latest"`},
			},
		},
	})
	if len(findings) != 1 || findings[0].RuleID != "TS-UNPINNED-DEP" || findings[0].Line != 5 {
		t.Fatalf("expected only line 5 inside dependencies to fail, got %+v", findings)
	}
}

func TestTypeScriptEnvHashCommentIgnored(t *testing.T) {
	p := New()
	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{
			AddedLines: []gitdiff.AddedLine{
				{Path: ".env.local", Line: 1, Text: "# VITE_API_TOKEN=example_commented_out"},
				{Path: ".env.local", Line: 2, Text: "VITE_API_TOKEN=live_exposed_token"},
			},
		},
	})
	if len(findings) != 1 || findings[0].RuleID != "TS-PUBLIC-SECRET" || findings[0].Line != 2 {
		t.Fatalf("expected only uncommented line 2 to trigger TS-PUBLIC-SECRET, got %+v", findings)
	}
}
