package cmdrun

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("SLOPHOUND_CMDRUN_HELPER") != "1" {
		return
	}
	mode := os.Getenv("SLOPHOUND_HELPER_MODE")
	switch mode {
	case "pass":
		fmt.Println("ok  \texample.com/pkg\t0.123s")
		os.Exit(0)
	case "fail-exit7":
		fmt.Println("stdout: checking token=" + os.Getenv("GITHUB_TOKEN"))
		fmt.Fprintln(os.Stderr, "stderr: failed at internal/db/pool.go:42: connection refused")
		os.Exit(7)
	case "leak-secret":
		fmt.Println("leaked=" + "ghp_" + "ExampleTokenValue1234567890")
		fmt.Println("safe line")
		os.Exit(1)
	}
	os.Exit(0)
}

func TestRunScrubEnvExitCodeLogsProofAndRedaction(t *testing.T) {
	repo := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 15, 11, 22, 33, 0, time.UTC) }

	t.Setenv("SLOPHOUND_CMDRUN_HELPER", "1")
	t.Setenv("SLOPHOUND_HELPER_MODE", "fail-exit7")
	t.Setenv("GITHUB_TOKEN", "ghp_"+"ExampleTokenValue1234567890")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	res, err := Run(Options{
		RepoDir:   repo,
		Command:   []string{exe, "-test.run=TestHelperProcess"},
		MaxTokens: 1200,
		ProofOut:  ".slophound/proof.json",
		ScrubEnv:  true,
		Now:       now,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.ExitCode != 7 {
		t.Fatalf("expected exit code 7, got %d", res.ExitCode)
	}
	if !strings.Contains(res.Digest, "internal/db/pool.go:42") || !strings.Contains(res.Digest, "Full log: .slophound/logs/") {
		t.Fatalf("unexpected failure digest:\n%s", res.Digest)
	}

	// Scrubbed GITHUB_TOKEN must be empty inside child process.
	logBytes, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(res.LogPath)))
	if err != nil {
		t.Fatalf("read log file %s: %v", res.LogPath, err)
	}
	if !strings.Contains(string(logBytes), "stdout: checking token=\n") && !strings.Contains(string(logBytes), "stdout: checking token=") {
		t.Fatalf("unexpected log content:\n%s", string(logBytes))
	}
	if strings.Contains(string(logBytes), "ExampleTokenValue") {
		t.Fatalf("scrubbed token leaked into log")
	}

	// Verify ProofOfExecution JSON.
	proofRaw, err := os.ReadFile(filepath.Join(repo, ".slophound/proof.json"))
	if err != nil {
		t.Fatalf("read proof.json: %v", err)
	}
	var proof ProofOfExecution
	if err := json.Unmarshal(proofRaw, &proof); err != nil {
		t.Fatalf("unmarshal proof.json: %v", err)
	}
	if proof.ExitCode != 7 || len(proof.StdoutSHA256) != 64 || proof.Summary == "" {
		t.Fatalf("unexpected proof: %+v", proof)
	}

	// RedactSecrets prevents leaked secrets in stdout from reaching log or digest.
	t.Setenv("SLOPHOUND_HELPER_MODE", "leak-secret")
	leakRes, err := Run(Options{
		RepoDir:   repo,
		Command:   []string{exe, "-test.run=TestHelperProcess"},
		MaxTokens: 1200,
		Now:       now,
	})
	if err != nil {
		t.Fatalf("Run leak-secret failed: %v", err)
	}
	leakLog, _ := os.ReadFile(filepath.Join(repo, filepath.FromSlash(leakRes.LogPath)))
	if strings.Contains(string(leakLog), "ExampleTokenValue") || strings.Contains(leakRes.Digest, "ExampleTokenValue") {
		t.Fatalf("secret was not redacted from log/digest")
	}
	if !strings.Contains(string(leakLog), "[REDACTED:") {
		t.Fatalf("expected [REDACTED: ...] marker in log:\n%s", string(leakLog))
	}

	// Reject traversal in proof_out.
	if _, err := Run(Options{
		RepoDir:  repo,
		Command:  []string{exe, "-test.run=TestHelperProcess"},
		ProofOut: "../escape.json",
	}); err == nil {
		t.Fatalf("expected error on ../escape.json proof_out")
	}
}

func TestBuiltInParsersPassAndFail(t *testing.T) {
	passGo := "=== RUN   TestOne\n--- PASS: TestOne (0.00s)\nok  \tgithub.com/LendYourAI/slophound/internal/rules\t0.020s\n"
	dGo, _ := Compress([]string{"go", "test", "./..."}, passGo, 0, 120, "", 1200)
	if !strings.HasPrefix(dGo, "PASS: go test ./...") || !strings.Contains(dGo, "1 packages, 1 tests passed") {
		t.Fatalf("unexpected go pass summary: %q", dGo)
	}

	failPy := "=== FAILURES ===\n_______________________ test_claim_lease _______________________\napp/lease.py:48: AssertionError\nE   assert False\n=== short test summary info ===\nFAILED app/lease.py::test_claim_lease - AssertionError\n"
	dPy, _ := Compress([]string{"pytest"}, failPy, 1, 80, ".slophound/logs/py.log", 1200)
	if !strings.Contains(dPy, "FAILED app/lease.py::test_claim_lease") || !strings.Contains(dPy, "app/lease.py:48") {
		t.Fatalf("unexpected pytest digest:\n%s", dPy)
	}

	failJS := "✓ src/a.test.ts (12 tests) 10ms\nFAIL src/queue.test.ts > enqueues item\nAssertionError: expected 1 to equal 2\n  at src/queue.test.ts:29:14\nTest Files  1 failed | 1 passed (2)\n"
	dJS, _ := Compress([]string{"vitest", "run"}, failJS, 1, 95, ".slophound/logs/js.log", 1200)
	if strings.Contains(dJS, "src/a.test.ts") || !strings.Contains(dJS, "FAIL src/queue.test.ts") || !strings.Contains(dJS, "src/queue.test.ts:29:14") {
		t.Fatalf("unexpected vitest digest:\n%s", dJS)
	}
}

func TestOutputCompressionTokenReduction(t *testing.T) {
	// 1. Noisy Cargo build + test failure fixture.
	var cargoRaw strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&cargoRaw, "   Compiling crate_dep_%02d v0.1.%d\n", i, i)
	}
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&cargoRaw, "test db::pool::tests::case_%02d ... ok\n", i)
	}
	cargoRaw.WriteString("test db::pool::tests::tx_pooling_invariant ... FAILED\n")
	cargoRaw.WriteString("error[E0308]: mismatched types\n")
	cargoRaw.WriteString(" --> crates/lya-kernel/src/db/pool.rs:88:12\n")
	cargoRaw.WriteString("failures:\n\n---- db::pool::tests::tx_pooling_invariant stdout ----\n")
	cargoRaw.WriteString("thread 'db::pool::tests::tx_pooling_invariant' panicked at 'assertion `left == right` failed'\n")
	cargoRaw.WriteString("left: 1\nright: 2\n")
	cargoRaw.WriteString("test result: FAILED. 80 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out\n")

	cargoStr := cargoRaw.String()
	cargoDigest, _ := Compress([]string{"cargo", "test"}, cargoStr, 101, 450, ".slophound/logs/cargo.log", 1200)
	cargoRawTokens := (len(cargoStr) + 3) / 4
	cargoCompTokens := (len(cargoDigest) + 3) / 4
	cargoReduction := float64(cargoRawTokens-cargoCompTokens) / float64(cargoRawTokens)
	t.Logf("Cargo log reduction: raw=%d tokens, compressed=%d tokens (%.1f%%)", cargoRawTokens, cargoCompTokens, cargoReduction*100)
	if cargoReduction < 0.70 {
		t.Fatalf("expected >= 70%% reduction on cargo test failure log, got %.1f%%", cargoReduction*100)
	}
	for _, want := range []string{"tx_pooling_invariant", "crates/lya-kernel/src/db/pool.rs:88:12", "error[E0308]"} {
		if !strings.Contains(cargoDigest, want) {
			t.Fatalf("cargo digest lost %q:\n%s", want, cargoDigest)
		}
	}

	// 2. Noisy Go test failure fixture with repeated stack frames.
	var goRaw strings.Builder
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&goRaw, "=== RUN   TestPassing%02d\n--- PASS: TestPassing%02d (0.00s)\nok  \texample.com/pkg%02d\t0.01s\n", i, i, i)
	}
	goRaw.WriteString("=== RUN   TestClaimExpiry\n")
	goRaw.WriteString("    claim_test.go:114: expected lease expired, got active\n")
	goRaw.WriteString("    /workspace/internal/board/claim.go:88\n")
	goRaw.WriteString("    /workspace/internal/board/claim.go:88\n")
	goRaw.WriteString("--- FAIL: TestClaimExpiry (0.01s)\n")
	goRaw.WriteString("FAIL\tgithub.com/LendYourAI/slophound/internal/board\t0.02s\n")

	goStr := goRaw.String()
	goDigest, _ := Compress([]string{"go", "test", "-v", "./..."}, goStr, 1, 210, ".slophound/logs/go.log", 1200)
	goRawTokens := (len(goStr) + 3) / 4
	goCompTokens := (len(goDigest) + 3) / 4
	goReduction := float64(goRawTokens-goCompTokens) / float64(goRawTokens)
	t.Logf("Go log reduction: raw=%d tokens, compressed=%d tokens (%.1f%%)", goRawTokens, goCompTokens, goReduction*100)
	if goReduction < 0.70 {
		t.Fatalf("expected >= 70%% reduction on go test failure log, got %.1f%%", goReduction*100)
	}
	for _, want := range []string{"TestClaimExpiry", "claim_test.go:114", "FAIL\tgithub.com/LendYourAI/slophound/internal/board"} {
		if !strings.Contains(goDigest, want) {
			t.Fatalf("go digest lost %q:\n%s", want, goDigest)
		}
	}
}

func TestStripANSIScrubEnvFallbackBudgetAndConfinementEdges(t *testing.T) {
	// 1. StripANSI removes CSI, OSC, and normalizes CR/CRLF.
	rawANSI := "\x1b[31mFAIL\x1b[0m\r\n\x1b]0;title\x07line2\rline3"
	if got := StripANSI(rawANSI); got != "FAIL\nline2\nline3" {
		t.Fatalf("StripANSI = %q", got)
	}

	// 2. ScrubEnviron removes sensitive keys and secret-shaped values while keeping safe vars.
	envIn := []string{
		"PATH=/usr/bin",
		"SAFE_FLAG=1",
		"GITHUB_TOKEN=abc",
		"MY_API_KEY=xyz",
		"AWS_REGION=us-east-1",
		"CUSTOM_VAR=" + "ghp_" + "ExampleTokenValue1234567890",
	}
	scrubbed := strings.Join(ScrubEnviron(envIn), "\n")
	if !strings.Contains(scrubbed, "PATH=/usr/bin") || !strings.Contains(scrubbed, "SAFE_FLAG=1") {
		t.Fatalf("safe vars stripped: %s", scrubbed)
	}
	for _, bad := range []string{"GITHUB_TOKEN", "MY_API_KEY", "AWS_REGION", "CUSTOM_VAR"} {
		if strings.Contains(scrubbed, bad) {
			t.Fatalf("sensitive var %s leaked in ScrubEnviron", bad)
		}
	}

	// 3. Pass summaries for cargo, pytest, js, plus cargo clippy failure and Windows .exe detection.
	cPass, _ := Compress([]string{"cargo.exe", "test"}, "test result: ok. 12 passed; 0 failed; 2 ignored\n", 0, 50, "", 1200)
	if !strings.Contains(cPass, "12 passed, 2 ignored") {
		t.Fatalf("unexpected cargo pass summary: %q", cPass)
	}
	pPass, _ := Compress([]string{"pytest"}, "=== 9 passed in 0.12s ===\n", 0, 40, "", 1200)
	if !strings.Contains(pPass, "9 passed") {
		t.Fatalf("unexpected pytest pass summary: %q", pPass)
	}
	jPass, _ := Compress([]string{"vitest"}, "Tests  4 passed (4)\n", 0, 30, "", 1200)
	if !strings.Contains(jPass, "4 passed (4)") {
		t.Fatalf("unexpected js pass summary: %q", jPass)
	}
	clippyFail, _ := Compress([]string{"cargo", "clippy"}, "Checking app v0.1.0\nwarning: unused variable\nerror: aborting due to previous error\n --> src/main.rs:10:5\n", 101, 70, ".slophound/logs/c.log", 1200)
	if !strings.Contains(clippyFail, "src/main.rs:10:5") || !strings.Contains(clippyFail, "error: aborting") {
		t.Fatalf("unexpected clippy digest:\n%s", clippyFail)
	}

	// 4. Fallback priority filtering and >24-line head+tail omission.
	var noisyFallback strings.Builder
	for i := 0; i < 35; i++ {
		fmt.Fprintf(&noisyFallback, "step %02d ok\n", i)
	}
	headTail, _ := Compress([]string{"make", "all"}, noisyFallback.String(), 2, 100, ".slophound/logs/m.log", 1200)
	if !strings.Contains(headTail, "lines omitted") || !strings.Contains(headTail, "step 00 ok") || !strings.Contains(headTail, "step 34 ok") {
		t.Fatalf("unexpected fallback head+tail:\n%s", headTail)
	}

	// 5. fitLinesToTokenBudget handles lines[0] > budget with UTF-8 boundary and enforces tight maxTokens.
	longUTF8 := strings.Repeat("error: bad — ", 30)
	tightDigest, _ := Compress([]string{"make"}, longUTF8+"\nsecond line", 1, 20, ".slophound/logs/t.log", 45)
	if !utf8.ValidString(tightDigest) {
		t.Fatalf("invalid UTF-8 in tight digest: %q", tightDigest)
	}
	if strings.Contains(tightDigest, "\n\n... [") {
		t.Fatalf("unexpected empty line before truncation notice:\n%s", tightDigest)
	}
	if gotTokens := (len(tightDigest) + 3) / 4; gotTokens > 55 {
		t.Fatalf("tight digest too large (%d tokens):\n%s", gotTokens, tightDigest)
	}

	// 6. Confinement edges: external abs ProofOut, directory ProofOut, symlinked parent/logs.
	repo := t.TempDir()
	outside := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLOPHOUND_CMDRUN_HELPER", "1")
	t.Setenv("SLOPHOUND_HELPER_MODE", "pass")
	if _, err := Run(Options{RepoDir: repo, Command: []string{exe, "-test.run=TestHelperProcess"}, ProofOut: filepath.Join(outside, "p.json")}); err == nil {
		t.Fatalf("expected error for external absolute ProofOut")
	}
	_ = os.MkdirAll(filepath.Join(repo, ".slophound"), 0o755)
	if _, err := Run(Options{RepoDir: repo, Command: []string{exe, "-test.run=TestHelperProcess"}, ProofOut: ".slophound"}); err == nil {
		t.Fatalf("expected error for directory ProofOut")
	}
	symParent := filepath.Join(repo, "symdir")
	if err := os.Symlink(outside, symParent); err == nil {
		if _, err := Run(Options{RepoDir: repo, Command: []string{exe, "-test.run=TestHelperProcess"}, ProofOut: "symdir/p.json"}); err == nil {
			t.Fatalf("expected error for symlinked ProofOut parent dir")
		}
		_ = os.Remove(symParent)
	}
	symLogs := filepath.Join(repo, ".slophound", "logs")
	if err := os.Symlink(outside, symLogs); err == nil {
		if _, err := Run(Options{RepoDir: repo, Command: []string{exe, "-test.run=TestHelperProcess"}}); err == nil {
			t.Fatalf("expected error for symlinked .slophound/logs")
		}
		_ = os.Remove(symLogs)
	}
}
