package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/audit"
)

func TestAuditBaselineAndUICommandsWired(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	if code := app.Run([]string{"--help"}); code != 0 {
		t.Fatalf("--help code = %d, want 0", code)
	}
	for _, cmd := range []string{"audit", "baseline", "ui"} {
		if !strings.Contains(out.String(), cmd) {
			t.Fatalf("expected %q in root --help output", cmd)
		}
		var hOut, hErr bytes.Buffer
		hApp := NewApp(&hOut, &hErr)
		if code := hApp.Run([]string{cmd, "--help"}); code != 0 {
			t.Fatalf("%s --help code = %d, want 0 (stderr=%s)", cmd, code, hErr.String())
		}
	}
}

func TestAuditCLIScoringSARIFAndFormats(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, "go.mod", "module example.com/auditcli\n\ngo 1.21\n")
	writeFileCLI(t, repo, "pkg/ok.go", "package pkg\n\nfunc Ok() int { return 1 }\n")
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-m", "clean", "-q")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	if code := app.Run([]string{"audit", "--repo-dir", repo}); code != 0 {
		t.Fatalf("clean audit code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "PASS | score=100/100") {
		t.Fatalf("unexpected clean audit text: %s", out.String())
	}

	rawSecret := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz998877"
	writeFileCLI(t, repo, "pkg/bad.go", "package pkg\n\nfunc Bad() {\n\t_ = \""+rawSecret+"\"\n\tpanic(\"bad\")\n}\n")
	runGitCLI(t, repo, "add", "pkg/bad.go")
	runGitCLI(t, repo, "commit", "-m", "bad", "-q")

	// SARIF stdout + --sarif-out with secret sanitization.
	out.Reset()
	errBuf.Reset()
	code := app.Run([]string{"audit", "--repo-dir", repo, "--pack", "go", "--format", "sarif", "--sarif-out", "reports/audit.sarif.json"})
	if code != 1 {
		t.Fatalf("audit with findings code = %d, want 1 (err=%s)", code, errBuf.String())
	}
	if strings.Contains(out.String(), rawSecret) {
		t.Fatalf("SARIF stdout leaked raw secret")
	}
	var sarifDoc map[string]any
	if err := json.Unmarshal(out.Bytes(), &sarifDoc); err != nil {
		t.Fatalf("invalid SARIF JSON: %v\n%s", err, out.String())
	}
	if sarifDoc["version"] != "2.1.0" {
		t.Fatalf("SARIF version = %v, want 2.1.0", sarifDoc["version"])
	}
	sarifFileData, err := os.ReadFile(filepath.Join(repo, "reports", "audit.sarif.json"))
	if err != nil {
		t.Fatalf("read --sarif-out: %v", err)
	}
	if strings.Contains(string(sarifFileData), rawSecret) {
		t.Fatalf("--sarif-out file leaked raw secret")
	}

	// Confined --sarif-out rejects traversal.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"audit", "--repo-dir", repo, "--sarif-out", "../escape.sarif"}); code != 2 {
		t.Fatalf("traversal --sarif-out code = %d, want 2", code)
	}

	// Unknown pack returns exit 2.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"audit", "--repo-dir", repo, "--pack", "nonexistent-pack"}); code != 2 {
		t.Fatalf("unknown --pack code = %d, want 2", code)
	}
}

func TestBaselineRatchetAndCheckIntegration(t *testing.T) {
	repo := initCLIRepo(t)
	rawSecret := "ghp_" + "TestBaselineSecretToken123456789"
	writeFileCLI(t, repo, "legacy.js", "const k = \""+rawSecret+"\";\ndebug"+"ger;\n")
	runGitCLI(t, repo, "add", "legacy.js")
	runGitCLI(t, repo, "commit", "-m", "legacy commit", "-q")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	// 1. baseline create
	if code := app.Run([]string{"baseline", "create", "--repo-dir", repo}); code != 0 {
		t.Fatalf("baseline create code = %d (err=%s)", code, errBuf.String())
	}
	baselineRaw, err := os.ReadFile(filepath.Join(repo, ".slophound-baseline.json"))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	if strings.Contains(string(baselineRaw), rawSecret) {
		t.Fatalf("baseline JSON leaked raw secret")
	}

	// 2. baseline status & baseline check pass
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"baseline", "status", "--repo-dir", repo, "--format", "json"}); code != 0 {
		t.Fatalf("baseline status code = %d (err=%s)", code, errBuf.String())
	}
	var st audit.BaselineStatus
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal baseline status: %v", err)
	}
	if !st.Exists || st.BaselinedMatched != 2 || st.ActiveFindings != 0 {
		t.Fatalf("unexpected baseline status: %+v", st)
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"baseline", "check", "--repo-dir", repo}); code != 0 {
		t.Fatalf("baseline check code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	// 3. audit auto-detects baseline -> exit 0, score 100
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"audit", "--repo-dir", repo}); code != 0 {
		t.Fatalf("audit with baseline code = %d, want 0 (out=%s)", code, out.String())
	}

	// 4. --no-baseline fails on legacy findings
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"audit", "--repo-dir", repo, "--no-baseline"}); code != 1 {
		t.Fatalf("audit --no-baseline code = %d, want 1", code)
	}

	// 5. check filters baselined findings on dirty re-addition of same line, but blocks new slop
	writeFileCLI(t, repo, "new_slop.js", "de"+"bugger;\n")
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--skip-paths"}); code != 1 {
		t.Fatalf("check with new slop code = %d, want 1 (out=%s)", code, out.String())
	}

	// Clean new_slop.js and test check filtering when baselined lines are in a feature-branch diff.
	_ = os.Remove(filepath.Join(repo, "new_slop.js"))
	runGitCLI(t, repo, "checkout", "-b", "feat/test-baseline", "-q")
	writeFileCLI(t, repo, "feat_legacy.js", "// unique feature module alpha\nexport const featureAlpha = true;\ndebug"+"ger;\n")
	runGitCLI(t, repo, "add", "feat_legacy.js")
	runGitCLI(t, repo, "commit", "-m", "add feat_legacy", "-q")
	if code := app.Run([]string{"baseline", "create", "--repo-dir", repo}); code != 0 {
		t.Fatalf("baseline create on branch code = %d (err=%s)", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--base", "main", "--head", "HEAD", "--skip-paths"}); code != 0 {
		t.Fatalf("check with baselined findings code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--base", "main", "--head", "HEAD", "--skip-paths", "--no-baseline"}); code != 1 {
		t.Fatalf("check --no-baseline code = %d, want 1 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
}

func TestCheckPassesMaxFunctionLinesFromConfig(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"max_function_lines":15}`)
	runGitCLI(t, repo, "add", ".slophound.json")
	runGitCLI(t, repo, "commit", "-m", "cfg", "-q")

	var b strings.Builder
	b.WriteString("package main\n\nfunc big() int {\n")
	for i := 0; i < 20; i++ {
		b.WriteString("\tx")
		b.WriteByte(byte('a' + (i % 26)))
		b.WriteString(" := ")
		b.WriteByte(byte('0' + (i % 10)))
		b.WriteString("\n\t_ = x")
		b.WriteByte(byte('a' + (i % 26)))
		b.WriteString("\n")
	}
	b.WriteString("\treturn 0\n}\n")
	writeFileCLI(t, repo, "main.go", b.String())

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--skip-paths"}); code != 1 {
		t.Fatalf("check with max_function_lines=15 code = %d, want 1 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "SLOP-MEGA-FUNC") {
		t.Fatalf("expected SLOP-MEGA-FUNC in check output: %s", out.String())
	}

	// Setting max_function_lines=0 disables the threshold.
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"max_function_lines":0}`)
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"check", "--repo-dir", repo, "--dirty", "--skip-paths"}); code != 0 {
		t.Fatalf("check with max_function_lines=0 code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
}

func TestUICLIValidationAndMCPAuditBridge(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	if code := app.Run([]string{"ui", "--port", "99999"}); code != 2 {
		t.Fatalf("ui invalid port code = %d, want 2", code)
	}
	if code := app.Run([]string{"ui", "--repo-dir", filepath.Join(t.TempDir(), "missing")}); code != 2 {
		t.Fatalf("ui missing repo-dir code = %d, want 2", code)
	}

	repo := initCLIRepo(t)
	writeFileCLI(t, repo, "clean.go", "package main\n\nfunc main() {}\n")
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-m", "clean", "-q")

	text, isErr, err := app.mcpCallAudit(json.RawMessage(`{"no_baseline":true,"format":"json"}`), repo)
	if err != nil || isErr {
		t.Fatalf("mcpCallAudit failed: isErr=%v err=%v text=%s", isErr, err, text)
	}
	var rep audit.Report
	if uErr := json.Unmarshal([]byte(text), &rep); uErr != nil {
		t.Fatalf("unmarshal mcpCallAudit JSON: %v\n%s", uErr, text)
	}
	if !rep.OK || rep.Score != 100 {
		t.Fatalf("unexpected mcpCallAudit report: %+v", rep)
	}
}

func TestAuditCLIRendersTestHealthAndAdvisoriesNonBlocking(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, "pkg/app.go", "package pkg\n\nfunc Run() int { return 1 }\n")
	writeFileCLI(t, repo, "pkg/app_regression_1_test.go", "package pkg\n\nimport \"testing\"\n\nfunc TestR1(t *testing.T) { _ = Run() }\n")
	writeFileCLI(t, repo, "pkg/app_regression_2_test.go", "package pkg\n\nimport \"testing\"\n\nfunc TestR2(t *testing.T) { _ = Run() }\n")
	writeFileCLI(t, repo, "pkg/app_regression_3_test.go", "package pkg\n\nimport \"testing\"\n\nfunc TestR3(t *testing.T) { _ = Run() }\n")
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-m", "tests", "-q")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	if code := app.Run([]string{"audit", "--repo-dir", repo}); code != 0 {
		t.Fatalf("audit with advisories code = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	got := out.String()
	for _, want := range []string{
		"PASS | score=100/100",
		"tests=3 files",
		"source=1 files",
		"regression-files=3",
		"[ADVISORY]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("audit output missing %q:\n%s", want, got)
		}
	}
}
