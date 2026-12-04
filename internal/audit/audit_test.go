package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initAuditRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-q")
	runGitTest(t, dir, "config", "user.name", "Audit Test")
	runGitTest(t, dir, "config", "user.email", "audit@slophound.local")
	runGitTest(t, dir, "checkout", "-B", "main", "-q")
	return dir
}

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", full...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, string(out))
	}
}

func writeAuditFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestAuditCleanAndDirtyScores(t *testing.T) {
	repo := initAuditRepo(t)
	writeAuditFile(t, repo, "go.mod", "module example.com/clean\n\ngo 1.21\n")
	writeAuditFile(t, repo, "pkg/clean.go", "package pkg\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "clean", "-q")

	rep, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run clean repo: %v", err)
	}
	if !rep.OK || rep.Score != 100 || rep.Summary.FindingCount != 0 || rep.Summary.FilesScanned != 2 {
		t.Fatalf("unexpected clean audit report: %+v", rep)
	}

	// Add slop + Go pack panic + secret and verify deterministic score < 100.
	secret := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz123456"
	writeAuditFile(t, repo, "pkg/bad.go", "package pkg\n\nfunc Bad() {\n\ttoken := \""+secret+"\"\n\t_ = token\n\tpanic(\"boom\")\n}\n")
	runGitTest(t, repo, "add", "pkg/bad.go")
	runGitTest(t, repo, "commit", "-m", "add findings", "-q")

	rep2, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run dirty repo: %v", err)
	}
	if rep2.OK {
		t.Fatalf("expected OK=false on repo with findings")
	}
	if rep2.Score >= 100 || rep2.Score < 0 {
		t.Fatalf("expected 0 <= score < 100, got %d", rep2.Score)
	}
	if rep2.Summary.ErrorCount < 2 {
		t.Fatalf("expected >= 2 error findings, got %+v", rep2)
	}
	// Deterministic repeat run yields identical score.
	rep3, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run repeat: %v", err)
	}
	if rep3.Score != rep2.Score || rep3.Summary.FindingCount != rep2.Summary.FindingCount {
		t.Fatalf("non-deterministic audit: %+v vs %+v", rep2.Summary, rep3.Summary)
	}
}

func TestAuditSkipsBinaryAndOversizedFiles(t *testing.T) {
	repo := initAuditRepo(t)
	writeAuditFile(t, repo, "src/ok.go", "package src\n\nfunc Ok() int { return 1 }\n")
	binFull := filepath.Join(repo, "assets", "blob.bin")
	if err := os.MkdirAll(filepath.Dir(binFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binFull, []byte{0x00, 0x01, 0x02, 'g', 'h', 'p', '_'}, 0o644); err != nil {
		t.Fatal(err)
	}
	writeAuditFile(t, repo, "assets/large.txt", strings.Repeat("a", 512)+"\n")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "files", "-q")

	rep, err := Run(Options{RepoDir: repo, MaxFileBytes: 200})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Summary.FilesScanned != 1 || rep.Summary.SkippedBinary != 1 || rep.Summary.SkippedOversized != 1 {
		t.Fatalf("unexpected skip stats: %+v", rep.Summary)
	}
}

func TestAuditMaxFunctionLinesConfig(t *testing.T) {
	repo := initAuditRepo(t)
	var b strings.Builder
	b.WriteString("package main\n\nfunc longOne() int {\n")
	for i := 0; i < 25; i++ {
		b.WriteString("\tx := 1\n\t_ = x\n")
	}
	b.WriteString("\treturn 0\n}\n")
	writeAuditFile(t, repo, "main.go", b.String())
	writeAuditFile(t, repo, ".slophound.json", `{"version":1,"max_function_lines":20}`)
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "mega", "-q")

	rep, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run custom max_function_lines: %v", err)
	}
	foundMega := false
	for _, f := range rep.Findings {
		if f.RuleID == "SLOP-MEGA-FUNC" {
			foundMega = true
		}
	}
	if !foundMega {
		t.Fatalf("expected SLOP-MEGA-FUNC with max_function_lines=20, got %+v", rep.Findings)
	}

	writeAuditFile(t, repo, ".slophound.json", `{"version":1,"max_function_lines":0}`)
	repDisabled, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run disabled max_function_lines: %v", err)
	}
	for _, f := range repDisabled.Findings {
		if f.RuleID == "SLOP-MEGA-FUNC" {
			t.Fatalf("expected SLOP-MEGA-FUNC disabled when max_function_lines=0")
		}
	}
}

func TestBaselineCreateFilterRatchetAndNoSecretLeak(t *testing.T) {
	repo := initAuditRepo(t)
	rawSecret := "ghp_" + "ZyXwVuTsRqPoNmLkJiHgFeDcBa654321"
	secretLine := `const tok = "` + rawSecret + `"`
	writeAuditFile(t, repo, "app.js", secretLine+"\ndebug"+"ger;\n")
	runGitTest(t, repo, "add", "app.js")
	runGitTest(t, repo, "commit", "-m", "legacy", "-q")

	fixedTime := time.Date(2026, 12, 4, 1, 2, 3, 0, time.UTC)
	b, target, err := CreateBaseline(Options{RepoDir: repo}, fixedTime)
	if err != nil {
		t.Fatalf("CreateBaseline: %v", err)
	}
	if len(b.Entries) != 2 {
		t.Fatalf("expected 2 baseline entries, got %+v", b.Entries)
	}

	rawJSON, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	text := string(rawJSON)
	if strings.Contains(text, rawSecret) || strings.Contains(text, "const tok") || strings.Contains(text, "debugger") {
		t.Fatalf("baseline file leaked raw secret or source line:\n%s", text)
	}

	// Verify exact SHA256 fingerprint formula: sha256(ruleID + "|" + normPath + "|" + sha256(trimmedLine)).
	lh := sha256.Sum256([]byte(strings.TrimSpace(secretLine)))
	wantFPBytes := sha256.Sum256([]byte("github-token|app.js|" + hex.EncodeToString(lh[:])))
	wantFP := hex.EncodeToString(wantFPBytes[:])
	foundFP := false
	for _, e := range b.Entries {
		if e.Fingerprint == wantFP {
			foundFP = true
		}
	}
	if !foundFP {
		t.Fatalf("expected fingerprint %s in %+v", wantFP, b.Entries)
	}

	// Audit with auto-detected baseline should pass with Score=100.
	repClean, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run with baseline: %v", err)
	}
	if !repClean.OK || repClean.Score != 100 || repClean.Summary.BaselinedCount != 2 {
		t.Fatalf("expected baselined audit OK=true Score=100, got %+v", repClean)
	}

	// --no-baseline bypasses baseline.
	repRaw, err := Run(Options{RepoDir: repo, NoBaseline: true})
	if err != nil {
		t.Fatalf("Run --no-baseline: %v", err)
	}
	if repRaw.OK || repRaw.Summary.FindingCount != 2 {
		t.Fatalf("expected 2 raw findings with NoBaseline, got %+v", repRaw)
	}

	// Introducing new slop fails audit even with baseline present.
	writeAuditFile(t, repo, "new.js", "de"+"bugger;\n")
	runGitTest(t, repo, "add", "new.js")
	runGitTest(t, repo, "commit", "-m", "new slop", "-q")

	repRegressed, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run regressed: %v", err)
	}
	if repRegressed.OK || repRegressed.Summary.FindingCount != 1 || repRegressed.Findings[0].Path != "new.js" {
		t.Fatalf("expected only new.js finding, got %+v", repRegressed)
	}

	st, err := EvaluateBaseline(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("EvaluateBaseline: %v", err)
	}
	if !st.Exists || st.ActiveFindings != 1 || st.BaselinedMatched != 2 || st.StaleEntries != 0 {
		t.Fatalf("unexpected baseline status: %+v", st)
	}

	// Fix app.js and verify stale entries are reported.
	writeAuditFile(t, repo, "app.js", "export const ok = true;\n")
	runGitTest(t, repo, "add", "app.js")
	runGitTest(t, repo, "commit", "-m", "fix legacy", "-q")
	st2, err := EvaluateBaseline(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("EvaluateBaseline after fix: %v", err)
	}
	if st2.StaleEntries != 2 {
		t.Fatalf("expected 2 stale entries after fixing legacy findings, got %+v", st2)
	}
}

func TestBaselinePathConfinement(t *testing.T) {
	repo := initAuditRepo(t)
	if _, err := ConfineBaselinePath(repo, "../escape.json"); err == nil {
		t.Fatalf("expected error for .. traversal")
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if _, err := ConfineBaselinePath(repo, outside); err == nil {
		t.Fatalf("expected error for outside absolute path")
	}

	sym := filepath.Join(repo, "sym-baseline.json")
	if err := os.Symlink(outside, sym); err != nil {
		t.Skipf("symlink not permitted in environment: %v", err)
	}
	if _, _, err := LoadBaseline(repo, "sym-baseline.json"); err == nil {
		t.Fatalf("expected symlink rejection in LoadBaseline")
	}
	if _, err := SaveBaseline(repo, "sym-baseline.json", Baseline{Version: 1}); err == nil {
		t.Fatalf("expected symlink rejection in SaveBaseline")
	}
}
