package audit

import (
	"fmt"
	"strings"
	"testing"
)

func TestAuditTestHealthMetricsAndNonBlockingAdvisories(t *testing.T) {
	repo := initAuditRepo(t)
	writeAuditFile(t, repo, "src/auth.ts", "export function verify(v: string): boolean {\n  return v.length > 0;\n}\n")
	writeAuditFile(t, repo, "src/auth.test.ts", "import { verify } from './auth';\nexport const ok = verify('a');\n")
	writeAuditFile(t, repo, "src/login-regression.test.ts", "export const r1 = 1;\n")
	writeAuditFile(t, repo, "src/billing-regressions.test.ts", "export const r2 = 2;\n")
	writeAuditFile(t, repo, "src/api_regression.spec.ts", "export const r3 = 3;\n")
	// Docs, configs, and testdata fixtures must not skew code counts.
	writeAuditFile(t, repo, "README.md", "# Demo\n")
	writeAuditFile(t, repo, "testdata/sample.test.ts", "export const ignored = true;\n")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "initial", "-q")

	rep, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.OK || rep.Score != 100 {
		t.Fatalf("advisories must not fail audit or reduce score: OK=%v Score=%d Findings=%+v", rep.OK, rep.Score, rep.Findings)
	}
	th := rep.Summary.TestHealth
	if th == nil {
		t.Fatalf("expected non-nil TestHealth")
	}
	if th.SourceFiles != 1 || th.TestFiles != 4 {
		t.Fatalf("files = src:%d test:%d, want src:1 test:4", th.SourceFiles, th.TestFiles)
	}
	if th.SourceLines != 3 || th.TestLines != 5 {
		t.Fatalf("lines = src:%d test:%d, want src:3 test:5", th.SourceLines, th.TestLines)
	}
	if th.TestToSourceRatio != 1.67 {
		t.Fatalf("TestToSourceRatio = %v, want 1.67", th.TestToSourceRatio)
	}
	if len(th.RegressionTestFiles) != 3 {
		t.Fatalf("RegressionTestFiles = %v, want 3", th.RegressionTestFiles)
	}
	if len(th.Advisories) != 1 || !strings.Contains(th.Advisories[0], "standalone *-regression* test files") {
		t.Fatalf("Advisories = %v, want regression-file advisory", th.Advisories)
	}

	// Custom config disables regression advisory and enables warn_test_files.
	writeAuditFile(t, repo, ".slophound.json", `{"version":1,"test_hygiene":{"warn_test_files":4,"warn_regression_files":0}}`)
	runGitTest(t, repo, "add", ".slophound.json")
	runGitTest(t, repo, "commit", "-m", "cfg", "-q")

	rep2, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run with custom test_hygiene: %v", err)
	}
	if !rep2.OK || rep2.Score != 100 {
		t.Fatalf("custom advisories must remain non-blocking: OK=%v Score=%d", rep2.OK, rep2.Score)
	}
	if len(rep2.Summary.TestHealth.Advisories) != 1 || !strings.Contains(rep2.Summary.TestHealth.Advisories[0], "4 test files") {
		t.Fatalf("expected warn_test_files advisory only, got %v", rep2.Summary.TestHealth.Advisories)
	}
}

func TestAuditTestHealthRatioAdvisoryRequiresMinimumScale(t *testing.T) {
	repo := initAuditRepo(t)
	var src strings.Builder
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&src, "export const s%d = %d;\n", i, i)
	}
	writeAuditFile(t, repo, "src/core.ts", src.String())

	var tst strings.Builder
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&tst, "export const t%d = %d;\n", i, i)
	}
	for f := 0; f < 10; f++ {
		writeAuditFile(t, repo, fmt.Sprintf("src/mod%d.test.ts", f), tst.String())
	}
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "scale", "-q")

	rep, err := Run(Options{RepoDir: repo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.OK || rep.Score != 100 {
		t.Fatalf("ratio advisory must remain non-blocking: OK=%v Score=%d", rep.OK, rep.Score)
	}
	th := rep.Summary.TestHealth
	if th == nil || th.TestToSourceRatio < 2.5 {
		t.Fatalf("unexpected TestHealth: %+v", th)
	}
	if len(th.Advisories) != 1 || !strings.Contains(th.Advisories[0], "test-to-source line ratio") {
		t.Fatalf("expected ratio advisory, got %v", th.Advisories)
	}
}
