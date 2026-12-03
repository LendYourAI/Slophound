package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
	"github.com/LendYourAI/slophound/internal/contract"
)

func baseSlice(id, title string, allowed []string, deps []string) Slice {
	return Slice{
		ID:                 id,
		Title:              title,
		Type:               "feat",
		WorkCategory:       "backend",
		Objective:          "Implement cohesive vertical slice cleanly",
		ExpectedOutcome:    "Working slice verified by automated tests",
		AcceptanceCriteria: []string{"Behavior works and tests pass"},
		Invariants:         []string{"I1: Validated inputs and no regressions"},
		AllowedPaths:       allowed,
		RequiredChecks:     []string{"go test ./..."},
		Dependencies:       deps,
		EstimatedFiles:     4,
		EstimatedLOC:       220,
	}
}

func TestCheckMultiWaveTransitiveNonCollisionAndCollisions(t *testing.T) {
	cfg := config.Default()

	// Chain S1 -> S2 -> S3: S1 and S3 share src/shared/**, which MUST NOT collide because S3 transitively depends on S1.
	chain := Manifest{
		PlanVersion: 1,
		PlanTitle:   "Transitive Chain",
		Slices: []Slice{
			baseSlice("S1", "Spine schema", []string{"src/shared/**", "src/shared/s1_test.go"}, nil),
			baseSlice("S2", "Middle domain", []string{"src/domain/**", "src/domain/s2_test.go"}, []string{"S1"}),
			baseSlice("S3", "Final wire", []string{"src/shared/**", "src/shared/s3_test.go"}, []string{"S2"}),
		},
	}
	rep := Check(chain, cfg, false)
	if !rep.OK {
		t.Fatalf("expected valid transitive chain to pass, got errors: %+v", rep.Errors)
	}
	if rep.WaveCount != 3 || rep.MaxWidth != 1 {
		t.Fatalf("unexpected waves: count=%d width=%d", rep.WaveCount, rep.MaxWidth)
	}

	// Cross-wave parallel pair: S1 -> S2, while S3 is an independent Wave 0 root sharing internal/auth/** with S2.
	crossWave := Manifest{
		PlanVersion: 1,
		PlanTitle:   "Cross-Wave Collision",
		Slices: []Slice{
			baseSlice("S1", "Root types", []string{"internal/types/**", "internal/types/types_test.go"}, nil),
			baseSlice("S2", "Wave 1 auth extension", []string{"internal/auth/**", "internal/auth/auth_test.go"}, []string{"S1"}),
			baseSlice("S3", "Parallel auth polish", []string{"internal/auth/session.go", "internal/auth/session_test.go"}, nil),
		},
	}
	colRep := Check(crossWave, cfg, false)
	if colRep.OK {
		t.Fatalf("expected PLAN-WAVE-COLLISION error between cross-wave S2 and S3")
	}
	if len(colRep.Errors) != 1 || colRep.Errors[0].Code != "PLAN-WAVE-COLLISION" {
		t.Fatalf("expected PLAN-WAVE-COLLISION, got: %+v", colRep.Errors)
	}
	if !strings.Contains(colRep.Errors[0].Hint, "Wave 0") {
		t.Fatalf("expected remediation hint mentioning Wave 0, got %q", colRep.Errors[0].Hint)
	}

	// Same collision with --allow-collisions downgrades to warning and passes.
	warnRep := Check(crossWave, cfg, true)
	if !warnRep.OK {
		t.Fatalf("expected allowCollisions=true to pass, got errors: %+v", warnRep.Errors)
	}
	if len(warnRep.Warnings) != 1 || warnRep.Warnings[0].Code != "PLAN-WAVE-COLLISION" {
		t.Fatalf("expected collision warning, got %+v", warnRep.Warnings)
	}
}

func TestCheckCyclesUnknownDepsDuplicateIDAndGoldilocks(t *testing.T) {
	cfg := config.Default()

	cycle := Manifest{
		PlanVersion: 1,
		PlanTitle:   "Cycle Check",
		Slices: []Slice{
			baseSlice("S1", "First", []string{"a.go", "a_test.go"}, []string{"S2"}),
			baseSlice("S2", "Second", []string{"b.go", "b_test.go"}, []string{"S1"}),
		},
	}
	if rep := Check(cycle, cfg, false); rep.OK || len(rep.Errors) == 0 || rep.Errors[0].Code != "PLAN-CYCLE" {
		t.Fatalf("expected PLAN-CYCLE error, got %+v", rep.Errors)
	}

	dup := Manifest{
		PlanVersion: 1,
		PlanTitle:   "Dup ID",
		Slices: []Slice{
			baseSlice("S1", "One", []string{"a.go", "a_test.go"}, nil),
			baseSlice("S1", "Two", []string{"b.go", "b_test.go"}, nil),
		},
	}
	dupRep := Check(dup, cfg, false)
	if dupRep.OK {
		t.Fatalf("expected duplicate ID failure")
	}
	for _, e := range dupRep.Errors {
		if e.Code == "PLAN-CYCLE" {
			t.Fatalf("duplicate ID should not produce spurious PLAN-CYCLE: %+v", dupRep.Errors)
		}
	}

	// Goldilocks sizing: PLAN-TOO-LARGE error + PLAN-MICRO-SLICE & PLAN-MISSING-TESTS warnings.
	tooBig := baseSlice("S1", "Massive slice", []string{"src/big.go"}, nil)
	tooBig.EstimatedFiles = cfg.MaxFiles + 1
	tooBig.EstimatedLOC = cfg.MaxChangedLines + 1
	micro := baseSlice("S2", "Micro chore", []string{"docs/readme.md"}, []string{"S1"})
	micro.Type = "feat"
	micro.EstimatedFiles = 1
	micro.EstimatedLOC = 10

	goldRep := Check(Manifest{PlanVersion: 1, PlanTitle: "Goldilocks", Slices: []Slice{tooBig, micro}}, cfg, false)
	if goldRep.OK {
		t.Fatalf("expected PLAN-TOO-LARGE error")
	}
	var gotTooLarge, gotMicro, gotMissingTests bool
	for _, f := range goldRep.Errors {
		if f.Code == "PLAN-TOO-LARGE" {
			gotTooLarge = true
		}
	}
	for _, w := range goldRep.Warnings {
		switch w.Code {
		case "PLAN-MICRO-SLICE":
			gotMicro = true
		case "PLAN-MISSING-TESTS":
			gotMissingTests = true
		}
	}
	if !gotTooLarge || !gotMicro || !gotMissingTests {
		t.Fatalf("missing goldilocks flags: tooLarge=%v micro=%v missingTests=%v", gotTooLarge, gotMicro, gotMissingTests)
	}
}

func TestFormatIssueBodyRoundTripsAndPreviewMermaid(t *testing.T) {
	s1 := baseSlice("S1", "Wave 0 Spine", []string{"internal/core/*.go", "internal/core/core_test.go"}, nil)
	s2 := baseSlice("S2", "Wave 1 Feature", []string{"internal/feat/*.go", "internal/feat/feat_test.go"}, []string{"S1"})
	idMap := map[string]int{"S1": 41}

	body := FormatIssueBody(s2, idMap)
	parsed := contract.ParseMarkdown(body, s2.Title, "")
	if errs := contract.ValidateContract(parsed, nil); len(errs) > 0 {
		t.Fatalf("formatted issue body failed contract validation: %v\nBody:\n%s", errs, body)
	}
	deps, ok := parsed["task_dependencies"].([]any)
	if !ok || len(deps) != 1 || deps[0] != "#41" {
		t.Fatalf("expected rewritten dependency #41, got %#v", parsed["task_dependencies"])
	}

	m := Manifest{PlanVersion: 1, PlanTitle: "Round Trip", Slices: []Slice{s1, s2}}
	rep := Check(m, config.Default(), false)
	var mdBuf bytes.Buffer
	RenderPreviewMarkdown(&mdBuf, m, rep)
	md := mdBuf.String()
	if !strings.Contains(md, "flowchart LR") || !strings.Contains(md, `S1["S1: Wave 0 Spine"]`) || !strings.Contains(md, "S1 --> S2") {
		t.Fatalf("unexpected preview markdown:\n%s", md)
	}
}

type mockApplyRunner struct {
	calls     [][]string
	bodies    []string
	nextIssue int
}

func (m *mockApplyRunner) Run(_ string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		if len(args) >= 3 && args[2] == "remote" {
			return []byte("https://github.com/acme/demo.git\n"), nil, nil
		}
		return nil, nil, errors.New("unexpected git call")
	}
	if name != "gh" {
		return nil, nil, errors.New("unexpected binary")
	}
	m.calls = append(m.calls, append([]string(nil), args...))
	if len(args) >= 2 && args[0] == "issue" && args[1] == "create" {
		m.bodies = append(m.bodies, string(stdin))
		m.nextIssue++
		return []byte(strings.ReplaceAll("https://github.com/acme/demo/issues/{N}\n", "{N}", string(rune('0'+m.nextIssue)))), nil, nil
	}
	return nil, nil, nil
}

func TestApplyTopologicalOrderLabelsAndOutMap(t *testing.T) {
	// Ensure >9 issue numbers format cleanly in mock runner by using fixed map.
	m := Manifest{
		PlanVersion: 1,
		PlanTitle:   "Wave Apply",
		Slices: []Slice{
			baseSlice("S2", "Child Slice", []string{"internal/b.go", "internal/b_test.go"}, []string{"S1"}),
			baseSlice("S1", "Root Spine", []string{"internal/a.go", "internal/a_test.go"}, nil),
		},
	}
	rep := Check(m, config.Default(), false)
	if !rep.OK {
		t.Fatalf("unexpected check errors: %+v", rep.Errors)
	}

	// Dry run must succeed without gh create calls.
	dryRunner := &mockApplyRunner{}
	dryRes, err := Apply(m, rep, ApplyOptions{
		Deps:   board.Deps{Runner: dryRunner},
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry-run Apply failed: %v", err)
	}
	if len(dryRes.Items) != 2 || dryRes.Items[0].SliceID != "S1" || dryRes.Items[0].Label != "status:ready" || dryRes.Items[1].Label != "status:blocked" {
		t.Fatalf("unexpected dry-run apply result: %+v", dryRes)
	}
	if len(dryRunner.calls) != 0 {
		t.Fatalf("dry-run must not invoke gh issue create, got calls: %+v", dryRunner.calls)
	}

	// Live Apply creates S1 first (#1, status:ready), rewrites S1 -> #1 in S2 body (#2, status:blocked), and writes --out-map.
	tmpDir := t.TempDir()
	outMap := filepath.Join(tmpDir, "issue-map.json")
	liveRunner := &mockApplyRunner{}
	res, err := Apply(m, rep, ApplyOptions{
		Deps:    board.Deps{Runner: liveRunner},
		Repo:    "acme/demo",
		RepoDir: tmpDir,
		OutMap:  outMap,
	})
	if err != nil {
		t.Fatalf("live Apply failed: %v", err)
	}
	if res.IDToIssue["S1"] != 1 || res.IDToIssue["S2"] != 2 {
		t.Fatalf("unexpected IDToIssue map: %+v", res.IDToIssue)
	}
	if len(liveRunner.bodies) != 2 || !strings.Contains(liveRunner.bodies[1], "- #1\n") {
		t.Fatalf("expected child issue body to rewrite S1 -> #1, got:\n%s", strings.Join(liveRunner.bodies, "\n---\n"))
	}
	rawMap, err := os.ReadFile(outMap)
	if err != nil {
		t.Fatalf("read outMap: %v", err)
	}
	var decoded ApplyResult
	if err := json.Unmarshal(rawMap, &decoded); err != nil || decoded.IDToIssue["S2"] != 2 {
		t.Fatalf("invalid outMap JSON: %v\n%s", err, string(rawMap))
	}
}

func TestCheckSchemaValidationEdgeCasesAndPreviewDedup(t *testing.T) {
	cfg := config.Default()

	// Empty invariants, negative estimates, protected path overlap, unknown dep, and coarse estimate.
	badInvs := baseSlice("S1", "No invariants", []string{"tests/leak.go", "tests/leak_test.go"}, []string{"NOPE"})
	badInvs.Invariants = []string{}
	badInvs.EstimatedFiles = -1
	badInvs.EstimatedLOC = -5
	coarse := baseSlice("S2", "Coarse slice", []string{"internal/x.go", "internal/x_test.go"}, nil)
	coarse.EstimatedFiles = 18
	coarse.EstimatedLOC = 900

	rep := Check(Manifest{PlanVersion: 1, PlanTitle: "Edge Cases", Slices: []Slice{badInvs, coarse}}, cfg, false)
	if rep.OK {
		t.Fatalf("expected validation errors")
	}
	if rep.TopologicalOrder == nil {
		t.Fatalf("TopologicalOrder must marshal as [] rather than nil on errors")
	}
	var codes = make(map[string]bool)
	for _, e := range rep.Errors {
		codes[e.Code] = true
	}
	for _, want := range []string{"PLAN-CONTRACT-INVALID", "PLAN-ESTIMATE-NEGATIVE", "PLAN-UNKNOWN-DEP"} {
		if !codes[want] {
			t.Fatalf("expected error code %s in %+v", want, rep.Errors)
		}
	}
	var gotCoarse bool
	for _, w := range rep.Warnings {
		if w.Code == "PLAN-TOO-COARSE" {
			gotCoarse = true
		}
	}
	if !gotCoarse {
		t.Fatalf("expected PLAN-TOO-COARSE warning in %+v", rep.Warnings)
	}

	// Whitespace-padded and duplicated deps trim cleanly in Mermaid preview.
	padded := Manifest{
		PlanVersion: 1,
		PlanTitle:   "Trimmed Preview",
		Slices: []Slice{
			baseSlice("S1", "Spine", []string{"internal/a.go", "internal/a_test.go"}, nil),
			baseSlice("S2", "Leaf", []string{"internal/b.go", "internal/b_test.go"}, []string{" S1 ", "S1"}),
		},
	}
	pRep := Check(padded, cfg, false)
	if !pRep.OK {
		t.Fatalf("expected trimmed deps to pass, got %+v", pRep.Errors)
	}
	var md bytes.Buffer
	RenderPreviewMarkdown(&md, padded, pRep)
	if count := strings.Count(md.String(), "S1 --> S2"); count != 1 {
		t.Fatalf("expected exactly 1 deduplicated edge S1 --> S2, got %d:\n%s", count, md.String())
	}
}

func TestRunCLISubcommandsCheckPreviewApplyDryRunAndUnblock(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "slices.json")
	m := Manifest{
		PlanVersion: 1,
		PlanTitle:   "CLI Test",
		Slices: []Slice{
			baseSlice("S1", "Root", []string{"internal/r.go", "internal/r_test.go"}, nil),
		},
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	deps := Deps{Stdout: &out, Stderr: &errBuf, Runner: &mockApplyRunner{}, WorkDir: dir}
	if rc := RunCLI([]string{"check", manifestPath, "--format", "json"}, deps); rc != 0 || !strings.Contains(out.String(), `"ok": true`) {
		t.Fatalf("plan check rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	out.Reset()
	if rc := RunCLI([]string{"preview", manifestPath, "--format", "markdown"}, deps); rc != 0 || !strings.Contains(out.String(), "flowchart LR") {
		t.Fatalf("plan preview rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	out.Reset()
	if rc := RunCLI([]string{"apply", manifestPath, "--dry-run", "--format", "json"}, deps); rc != 0 || !strings.Contains(out.String(), `"dry_run": true`) {
		t.Fatalf("plan apply --dry-run rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	if rc := RunCLI([]string{"bad-cmd"}, deps); rc != 2 {
		t.Fatalf("expected exit 2 on unknown subcommand, got %d", rc)
	}
}

func TestPlanInitAndOptionalWaveDiagnostics(t *testing.T) {
	dir := t.TempDir()
	var out, errBuf bytes.Buffer
	deps := Deps{Stdout: &out, Stderr: &errBuf, WorkDir: dir}

	// `plan init` writes valid starter manifest slices.json that passes `plan check` with 0 errors and 0 warnings.
	if rc := RunCLI([]string{"init"}, deps); rc != 0 {
		t.Fatalf("plan init rc=%d err=%s out=%s", rc, errBuf.String(), out.String())
	}
	defaultManifest := filepath.Join(dir, "slices.json")
	m, err := LoadManifest(defaultManifest, nil)
	if err != nil {
		t.Fatalf("LoadManifest starter failed: %v", err)
	}
	rep := Check(m, config.Default(), false)
	if !rep.OK || len(rep.Errors) != 0 || len(rep.Warnings) != 0 {
		t.Fatalf("starter manifest expected clean check, got errors=%+v warnings=%+v", rep.Errors, rep.Warnings)
	}

	// Re-running without --force must fail without overwriting.
	if err := os.WriteFile(defaultManifest, []byte(`{"custom":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"init"}, deps); rc != 1 {
		t.Fatalf("plan init without --force rc=%d, want 1", rc)
	}
	kept, _ := os.ReadFile(defaultManifest)
	if string(kept) != `{"custom":true}` {
		t.Fatalf("plan init without --force overwrote existing file: %s", string(kept))
	}

	// Re-running with --force and custom --out overwrites/creates cleanly.
	customOut := filepath.Join(dir, "custom", "plan.json")
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"init", "--out", customOut, "--force"}, deps); rc != 0 {
		t.Fatalf("plan init --out --force rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := LoadManifest(customOut, nil); err != nil {
		t.Fatalf("custom --out manifest invalid: %v", err)
	}

	// Optional wave: matching wave produces 0 warnings; mismatched wave emits non-blocking PLAN-WAVE-MISMATCH.
	w0 := 0
	w2 := 2
	s1 := baseSlice("S1", "Root", []string{"internal/a.go", "internal/a_test.go"}, nil)
	s1.Wave = &w0
	s2 := baseSlice("S2", "Child", []string{"internal/b.go", "internal/b_test.go"}, []string{"S1"})
	s2.Wave = &w2 // computed wave is 1
	mismatchRep := Check(Manifest{PlanVersion: 1, PlanTitle: "Wave Mismatch", Slices: []Slice{s1, s2}}, config.Default(), false)
	if !mismatchRep.OK {
		t.Fatalf("PLAN-WAVE-MISMATCH must be non-blocking warning, got errors=%+v", mismatchRep.Errors)
	}
	var gotMismatch bool
	for _, w := range mismatchRep.Warnings {
		if w.Code == "PLAN-WAVE-MISMATCH" && w.SliceID == "S2" {
			gotMismatch = true
		}
	}
	if !gotMismatch {
		t.Fatalf("expected PLAN-WAVE-MISMATCH warning for S2, got %+v", mismatchRep.Warnings)
	}

	// Negative wave fails with PLAN-WAVE-NEGATIVE error.
	neg := -1
	s1.Wave = &neg
	negRep := Check(Manifest{PlanVersion: 1, PlanTitle: "Neg Wave", Slices: []Slice{s1}}, config.Default(), false)
	if negRep.OK || len(negRep.Errors) == 0 || negRep.Errors[0].Code != "PLAN-WAVE-NEGATIVE" {
		t.Fatalf("expected PLAN-WAVE-NEGATIVE error, got %+v", negRep.Errors)
	}
}
