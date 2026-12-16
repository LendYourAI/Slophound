package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/cmdrun"
)

func TestCLIRunExitCodesScrubEnvProofAndConfinement(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n.slophound/logs/\n")
	runGitCLI(t, repo, "add", ".gitignore")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: gitignore")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	// 1. Passing command emits 1-line PASS summary, preserves exit 0, writes log & proof.
	if code := app.Run([]string{
		"run", "--repo-dir", repo,
		"--max-tokens", "400",
		"--scrub-env",
		"--proof-out", ".slophound/proof.json",
		"--", exe, "-test.run=TestDoesNotMatchAnythingQuickPass",
	}); code != 0 {
		t.Fatalf("slophound run pass failed rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if !strings.HasPrefix(out.String(), "PASS:") {
		t.Fatalf("expected PASS summary, got %q", out.String())
	}
	proofBytes, err := os.ReadFile(filepath.Join(repo, ".slophound/proof.json"))
	if err != nil {
		t.Fatalf("read proof.json: %v", err)
	}
	var proof cmdrun.ProofOfExecution
	if err := json.Unmarshal(proofBytes, &proof); err != nil || proof.ExitCode != 0 || len(proof.StdoutSHA256) != 64 {
		t.Fatalf("unexpected proof json: err=%v proof=%+v", err, proof)
	}
	if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(proof.LogPath))); err != nil {
		t.Fatalf("expected raw log file at %s: %v", proof.LogPath, err)
	}

	// 2. Failing command preserves exact non-zero exit code and emits FAIL digest + log pointer.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"run", "--repo-dir", repo, "--", exe, "-test.run=TestCLIRunSubprocessFail", "-invalid-flag-xyz"}); code == 0 {
		t.Fatalf("expected non-zero exit code from failing subprocess, got 0")
	}
	if !strings.Contains(out.String(), "FAIL:") || !strings.Contains(out.String(), "Full log: .slophound/logs/") {
		t.Fatalf("expected FAIL digest + log pointer, got:\n%s", out.String())
	}

	// 3. Reject --proof-out traversal, empty --proof-out, missing flag values, symlink target, invalid --max-tokens, and missing command.
	for _, badArgs := range [][]string{
		{"run", "--repo-dir", repo, "--proof-out", "../escape.json", "--", exe, "-test.run=TestDoesNotMatchAnythingQuickPass"},
		{"run", "--repo-dir", repo, "--proof-out=", "--", exe, "-test.run=TestDoesNotMatchAnythingQuickPass"},
		{"run", "--repo-dir", repo, "--proof-out"},
		{"run", "--repo-dir", repo, "--max-tokens"},
		{"run", "--repo-dir"},
		{"run", "--repo-dir", repo, "--max-tokens", "0", "--", exe, "-test.run=TestDoesNotMatchAnythingQuickPass"},
		{"run", "--repo-dir", repo, "--"},
		{"run", "--repo-dir", repo, "--unknown-flag"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := app.Run(badArgs); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d (out=%s err=%s)", badArgs, code, out.String(), errBuf.String())
		}
	}

	outside := filepath.Join(t.TempDir(), "escape.json")
	_ = os.WriteFile(outside, []byte("{}"), 0o644)
	symProof := filepath.Join(repo, "sym-proof.json")
	if err := os.Symlink(outside, symProof); err == nil {
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"run", "--repo-dir", repo, "--proof-out", "sym-proof.json", "--", exe, "-test.run=TestDoesNotMatchAnythingQuickPass"}); code != 2 {
			t.Fatalf("expected exit 2 for symlinked --proof-out, got %d", code)
		}
	}
}
