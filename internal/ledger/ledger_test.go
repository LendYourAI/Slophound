package ledger

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyInitRecordCheckWorkflow(t *testing.T) {
	dir := t.TempDir()
	ledgerFile := filepath.Join(dir, "custom-ledger.json")
	contractFile := filepath.Join(dir, "contract.json")

	contractJSON := `{
  "title": "Ledger contract",
  "objective": "Test ledger invariant coverage",
  "expected_outcome": "All invariants map to passing tests",
  "acceptance_criteria": ["check passes when complete"],
  "invariants": [
    "I1: Overlap rejected",
    {"id": "I2", "description": "DAG cycles rejected"},
    "I3: Unmapped invariant fails verify check"
  ],
  "allowed_paths": ["src/**"],
  "required_checks": ["check"],
  "work_category": "cli"
}`
	if err := os.WriteFile(contractFile, []byte(contractJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"init", "--ledger", ledgerFile, "--contract", contractFile}, &out, &errBuf); rc != 0 {
		t.Fatalf("init rc=%d err=%s", rc, errBuf.String())
	}

	// Empty ledger fails check with exit 1.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"check", "--ledger", ledgerFile, "--contract", contractFile}, &out, &errBuf); rc != 1 {
		t.Fatalf("empty check rc=%d, want 1", rc)
	}

	// Record I1 and I2 -> I3 still missing -> exit 1 naming I3.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{
		"record",
		"--ledger", ledgerFile,
		"--block", "ContractValidator",
		"--state", "schema/task-contract.v1.json, internal/contract/",
		"--preconditions", "Valid JSON or Issue Form markdown",
		"--postconditions", "Exit 0 on valid contract",
		"--invariants", "I1,I2",
		"--failure-modes", "Exits 1 with error",
		"--test", "TestOverlapRejected",
	}, &out, &errBuf); rc != 0 {
		t.Fatalf("record 1 rc=%d err=%s", rc, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"check", "--ledger", ledgerFile, "--contract", contractFile}, &out, &errBuf); rc != 1 || !strings.Contains(errBuf.String(), "I3") {
		t.Fatalf("partial check rc=%d err=%s", rc, errBuf.String())
	}

	// Record I3 -> check passes with exit 0.
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{
		"record",
		"--ledger", ledgerFile,
		"--block", "VerificationLedger",
		"--state", ".slophound-ledger.json",
		"--preconditions", "Initialized ledger",
		"--postconditions", "All invariants covered",
		"--invariants", "I3",
		"--failure-modes", "Exits 1",
		"--test", "TestVerifyCheck",
	}, &out, &errBuf); rc != 0 {
		t.Fatalf("record 2 rc=%d err=%s", rc, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"check", "--ledger", ledgerFile, "--contract", contractFile}, &out, &errBuf); rc != 0 {
		t.Fatalf("complete check rc=%d err=%s", rc, errBuf.String())
	}

	// Default ledger path with repeated --invariants and --test flags in workDir.
	defDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if rc := RunCLIWithDir(defDir, []string{"init", "--contract", contractFile}, &out, &errBuf); rc != 0 {
		t.Fatalf("default init rc=%d err=%s", rc, errBuf.String())
	}
	if rc := RunCLIWithDir(defDir, []string{
		"record",
		"--block", "AllInOne",
		"--state", "all",
		"--preconditions", "pre",
		"--postconditions", "post",
		"--invariants", "I1",
		"--invariants", "I2",
		"--invariants", "I3",
		"--failure-modes", "fail",
		"--test", "t1",
		"--test", "t2",
	}, &out, &errBuf); rc != 0 {
		t.Fatalf("repeated record rc=%d err=%s", rc, errBuf.String())
	}
	if rc := RunCLIWithDir(defDir, []string{"check"}, &out, &errBuf); rc != 0 {
		t.Fatalf("default check rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(defDir, DefaultLedgerFile)); err != nil {
		t.Fatalf("expected default ledger file: %v", err)
	}
}

func TestVerifyErrorsAndMissingLedger(t *testing.T) {
	dir := t.TempDir()
	var out, errBuf bytes.Buffer
	if rc := RunCLIWithDir(dir, []string{"check"}, &out, &errBuf); rc != 1 {
		t.Fatalf("missing ledger check rc=%d, want 1", rc)
	}
	if rc := RunCLIWithDir(dir, []string{"record", "--block", "X"}, &out, &errBuf); rc != 2 {
		t.Fatalf("missing flags rc=%d, want 2", rc)
	}
	badPath := filepath.Join(dir, DefaultLedgerFile)
	_ = os.WriteFile(badPath, []byte("{bad"), 0o644)
	if rc := RunCLIWithDir(dir, []string{"check"}, &out, &errBuf); rc != 2 {
		t.Fatalf("malformed ledger rc=%d, want 2", rc)
	}
}
