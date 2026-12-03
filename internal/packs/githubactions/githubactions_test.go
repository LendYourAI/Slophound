package githubactions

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
	wf := filepath.Join(dir, ".github", "workflows", "ci.yml")
	if err := os.MkdirAll(filepath.Dir(wf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wf, []byte("on: push\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !p.Detect(dir) {
		t.Fatalf("expected Detect=true for .github/workflows/ci.yml")
	}
}

func TestGitHubActionsRulesAndSHAPins(t *testing.T) {
	p := New()
	lines := []gitdiff.AddedLine{
		{Path: ".github/workflows/pr.yml", Line: 1, Text: `on: pull_request_target`},
		{Path: ".github/workflows/pr.yml", Line: 2, Text: `jobs:`},
		{Path: ".github/workflows/pr.yml", Line: 3, Text: `  audit:`},
		{Path: ".github/workflows/pr.yml", Line: 4, Text: `    steps:`},
		{Path: ".github/workflows/pr.yml", Line: 5, Text: `      - uses: actions/checkout@v4`},
		{Path: ".github/workflows/pr.yml", Line: 6, Text: `        with:`},
		{Path: ".github/workflows/pr.yml", Line: 7, Text: `          ref: ${{ github.event.pull_request.head.sha }}`},
		{Path: ".github/workflows/pr.yml", Line: 8, Text: `      - uses: actions/setup-go@35df5f5b3a3a0f7e5b4e2b9930e8f1c7a6e09a12`},
		{Path: ".github/workflows/pr.yml", Line: 9, Text: `      - uses: ./local/action`},
		{Path: ".github/workflows/pr.yml", Line: 10, Text: `      - env:`},
		{Path: ".github/workflows/pr.yml", Line: 11, Text: `          PR_TITLE: ${{ github.event.pull_request.title }}`},
		{Path: ".github/workflows/pr.yml", Line: 12, Text: `        run: |`},
		{Path: ".github/workflows/pr.yml", Line: 13, Text: `          echo "$PR_TITLE"`},
		{Path: ".github/workflows/pr.yml", Line: 14, Text: `          echo "${{ github.event.comment.body }}"`},
		{Path: ".github/workflows/pr.yml", Line: 15, Text: `      - run: echo "${{ github.head_ref }}"`},
	}

	findings := p.Check(packs.CheckInput{
		Diff:           &gitdiff.DiffResult{AddedLines: lines},
		RequireSHAPins: true,
	})

	want := []struct {
		rule string
		line int
	}{
		{"GHA-UNPINNED-ACTION", 5},
		{"GHA-PR-TARGET", 7},
		{"GHA-SCRIPT-INJECT", 14},
		{"GHA-SCRIPT-INJECT", 15},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Line != w.line {
			t.Fatalf("finding[%d] = %+v, want %+v", i, findings[i], w)
		}
	}

	// Without RequireSHAPins, GHA-UNPINNED-ACTION must not emit.
	noPin := p.Check(packs.CheckInput{
		Diff:           &gitdiff.DiffResult{AddedLines: []gitdiff.AddedLine{{Path: ".github/workflows/ci.yml", Line: 1, Text: `      - uses: actions/checkout@v4`}}},
		RequireSHAPins: false,
	})
	if len(noPin) != 0 {
		t.Fatalf("expected 0 findings with RequireSHAPins=false, got %+v", noPin)
	}

	// Bracketed pull_request_target, plain indented run:, and # in bash lines must all be caught.
	edgeLines := []gitdiff.AddedLine{
		{Path: ".github/workflows/edge.yml", Line: 1, Text: `on: [push, pull_request_target]`},
		{Path: ".github/workflows/edge.yml", Line: 2, Text: `jobs:`},
		{Path: ".github/workflows/edge.yml", Line: 3, Text: `  check:`},
		{Path: ".github/workflows/edge.yml", Line: 4, Text: `    steps:`},
		{Path: ".github/workflows/edge.yml", Line: 5, Text: `      - uses: actions/checkout@35df5f5b3a3a0f7e5b4e2b9930e8f1c7a6e09a12`},
		{Path: ".github/workflows/edge.yml", Line: 6, Text: `        with:`},
		{Path: ".github/workflows/edge.yml", Line: 7, Text: `          ref: ${{ github.head_ref }}`},
		{Path: ".github/workflows/edge.yml", Line: 8, Text: `      - run:`},
		{Path: ".github/workflows/edge.yml", Line: 9, Text: `          echo "${#VAR} ${{ github.event.pull_request.title }}"`},
		{Path: ".github/workflows/edge.yml", Line: 10, Text: `      - run: |`},
		{Path: ".github/workflows/edge.yml", Line: 11, Text: `          # ${{ github.event.issue.title }}`},
	}
	edgeFindings := p.Check(packs.CheckInput{Diff: &gitdiff.DiffResult{AddedLines: edgeLines}})
	edgeWant := []struct {
		rule string
		line int
	}{
		{"GHA-PR-TARGET", 7},
		{"GHA-SCRIPT-INJECT", 9},
		{"GHA-SCRIPT-INJECT", 11},
	}
	if len(edgeFindings) != len(edgeWant) {
		t.Fatalf("got %d edge findings, want %d:\n%+v", len(edgeFindings), len(edgeWant), edgeFindings)
	}
	for i, w := range edgeWant {
		if edgeFindings[i].RuleID != w.rule || edgeFindings[i].Line != w.line {
			t.Fatalf("edge finding[%d] = %+v, want %+v", i, edgeFindings[i], w)
		}
	}
}
