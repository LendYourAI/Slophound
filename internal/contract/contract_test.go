package contract

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAndValidateMarkdownIssueFormAndCodeFenceImmunity(t *testing.T) {
	md := `# feat: add task-contract v1 schema

### Work Category
cli

### Priority (0-9)
2

### Objective
Ship schema/task-contract.v1.json and fenced example:
` + "```markdown\n" + `### Objective
This fake heading inside a code fence must NOT overwrite the real objective!
# Fake H1 Title
### Allowed Paths
/etc/passwd
` + "```\n" + `

### Expected Outcome
Repositories validate task contracts, reject overlaps and DAG cycles.

### Acceptance Criteria
- [x] Schema defines all required phase 1 fields.
- [ ] Contract validator rejects path overlaps and DAG cycles.

### Invariants
- [ ] I1: Overlapping allowed_paths and protected_paths are rejected.
- [x] I2: Cyclic task_dependencies fail while diamond DAGs pass.

### Allowed Paths
` + "`src/**`" + `
docs/**

### Required Checks
check
lint

### Task Dependencies
#1, #2
`
	dir := t.TempDir()
	inPath := filepath.Join(dir, "issue.md")
	outPath := filepath.Join(dir, "issue.json")
	if err := os.WriteFile(inPath, []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	rc := RunCLI([]string{"parse", inPath, "--id", "4", "--out", outPath}, nil, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("parse rc=%d err=%s", rc, errBuf.String())
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid parsed JSON: %v", err)
	}
	if parsed["title"] != "feat: add task-contract v1 schema" {
		t.Fatalf("unexpected title: %v", parsed["title"])
	}
	if !strings.Contains(parsed["objective"].(string), "This fake heading inside a code fence") {
		t.Fatalf("expected fenced code block content preserved inside objective, got %v", parsed["objective"])
	}
	if parsed["work_category"] != "cli" || parsed["priority"] != float64(2) || parsed["revision"] != float64(1) {
		t.Fatalf("unexpected parsed fields: %+v", parsed)
	}

	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"validate", outPath}, nil, &out, &errBuf); rc != 0 {
		t.Fatalf("validate rc=%d err=%s", rc, errBuf.String())
	}
}

func TestValidateStdinNoneDepsAndUntrustedMetacharacters(t *testing.T) {
	md := `### Work Category
general

### Priority (0-9)
0

### Objective
Keep untrusted text inert: $(touch /tmp/slophound-pwned) ` + "`id`" + ` "quotes"

### Expected Outcome
Validation succeeds without executing shell metacharacters.

### Acceptance Criteria
- [ ] Criterion one

### Invariants
- [ ] I1: Untrusted prose never executes

### Allowed Paths
src/**

### Required Checks

### Task Dependencies
none
`
	var out, errBuf bytes.Buffer
	rc := RunCLI([]string{"validate", "-", "--title", "feat: safe stdin contract"}, strings.NewReader(md), &out, &errBuf)
	if rc != 0 {
		t.Fatalf("stdin validate rc=%d err=%s", rc, errBuf.String())
	}
}

func TestValidateSchemaRejectionsAndPathSafety(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{
			name: "missing_expected_outcome",
			json: `{"title":"T","objective":"O","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/**"],"required_checks":["check"],"work_category":"cli"}`,
		},
		{
			name: "out_of_range_priority",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/**"],"required_checks":["check"],"work_category":"cli","priority":12}`,
		},
		{
			name: "float_priority",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/**"],"required_checks":["check"],"work_category":"cli","priority":1.5}`,
		},
		{
			name: "additional_property",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/**"],"required_checks":[],"work_category":"general","reward_quote_id":"nope"}`,
		},
		{
			name: "dotdot_traversal",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/../secret/**"],"required_checks":[],"work_category":"security"}`,
		},
		{
			name: "leading_slash",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["/etc/passwd"],"required_checks":[],"work_category":"security"}`,
		},
		{
			name: "bad_required_checks",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/**"],"required_checks":["check;rm -rf /"],"work_category":"security"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			rc := RunCLI([]string{"validate", "-"}, strings.NewReader(tc.json), &out, &errBuf)
			if rc != 1 {
				t.Fatalf("rc=%d, want 1 (out=%s err=%s)", rc, out.String(), errBuf.String())
			}
		})
	}
}

func TestAllowedProtectedOverlapAndDisjointGlobs(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".slophound.json"), []byte(`{"version":1,"allowed_paths":["src/**"],"protected_paths":[".github/workflows/**","src/locked/**"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	overlaps := []struct {
		name string
		json string
		args []string
	}{
		{
			name: "exact_overlap",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["bin/slophound"],"protected_paths":["bin/slophound"],"required_checks":["check"],"work_category":"cli"}`,
		},
		{
			name: "prefix_vs_cli_protected",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["bin/**"],"required_checks":["check"],"work_category":"cli"}`,
			args: []string{"--protected", "bin/slophound"},
		},
		{
			name: "broad_wildcard_vs_config",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["**"],"required_checks":["check"],"work_category":"ci"}`,
			args: []string{"--repo-dir", repo},
		},
		{
			name: "nested_github_vs_config",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":[".github/**"],"required_checks":[],"work_category":"ci"}`,
			args: []string{"--repo-dir", repo},
		},
		{
			name: "file_inside_glob",
			json: `{"title":"T","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/foo.sh"],"protected_paths":["src/**"],"required_checks":["check"],"work_category":"cli"}`,
		},
	}

	for _, tc := range overlaps {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			cmdArgs := append([]string{"validate", "-"}, tc.args...)
			rc := RunCLI(cmdArgs, strings.NewReader(tc.json), &out, &errBuf)
			if rc != 1 || !strings.Contains(errBuf.String(), "overlaps protected_paths") {
				t.Fatalf("rc=%d, want 1 overlap error; err=%s", rc, errBuf.String())
			}
		})
	}

	disjoint := `{"title":"Disjoint","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I1"],"allowed_paths":["src/*.sh"],"protected_paths":["src/*.php",".github/workflows/**"],"required_checks":["check"],"work_category":"cli"}`
	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"validate", "-"}, strings.NewReader(disjoint), &out, &errBuf); rc != 0 {
		t.Fatalf("disjoint rc=%d err=%s", rc, errBuf.String())
	}
}

func TestDAGCyclesAndDiamondDAGs(t *testing.T) {
	dir := t.TempDir()

	// Self cycle.
	selfFile := filepath.Join(dir, "self.json")
	_ = os.WriteFile(selfFile, []byte(`{"id":"4","title":"Self","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/**"],"required_checks":[],"work_category":"cli","task_dependencies":["#4"]}`), 0o644)
	var out, errBuf bytes.Buffer
	if rc := RunCLI([]string{"validate", selfFile}, nil, &out, &errBuf); rc != 1 || !strings.Contains(errBuf.String(), "4 -> 4") {
		t.Fatalf("self cycle rc=%d err=%s", rc, errBuf.String())
	}

	// Two-node cycle.
	twoFile := filepath.Join(dir, "two.json")
	_ = os.WriteFile(twoFile, []byte(`[
		{"id":"A","title":"A","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/a/**"],"required_checks":[],"work_category":"cli","task_dependencies":["B"]},
		{"id":"B","title":"B","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/b/**"],"required_checks":[],"work_category":"cli","task_dependencies":["A"]}
	]`), 0o644)
	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"validate", "--dag", twoFile}, nil, &out, &errBuf); rc != 1 || !strings.Contains(errBuf.String(), "A -> B -> A") {
		t.Fatalf("two cycle rc=%d err=%s", rc, errBuf.String())
	}

	// Three-node directory cycle.
	threeDir := filepath.Join(dir, "three")
	_ = os.MkdirAll(threeDir, 0o755)
	_ = os.WriteFile(filepath.Join(threeDir, "A.json"), []byte(`{"id":"A","title":"A","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/a/**"],"required_checks":[],"work_category":"cli","task_dependencies":["B"]}`), 0o644)
	_ = os.WriteFile(filepath.Join(threeDir, "B.json"), []byte(`{"id":"B","title":"B","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/b/**"],"required_checks":[],"work_category":"cli","task_dependencies":["C"]}`), 0o644)
	_ = os.WriteFile(filepath.Join(threeDir, "C.json"), []byte(`{"id":"C","title":"C","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/c/**"],"required_checks":[],"work_category":"cli","task_dependencies":["A"]}`), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"validate", filepath.Join(threeDir, "A.json"), "--dag", threeDir}, nil, &out, &errBuf); rc != 1 || !strings.Contains(errBuf.String(), "A -> B -> C -> A") {
		t.Fatalf("three cycle rc=%d err=%s", rc, errBuf.String())
	}

	// Diamond DAG passes.
	diaDir := filepath.Join(dir, "diamond")
	_ = os.MkdirAll(diaDir, 0o755)
	_ = os.WriteFile(filepath.Join(diaDir, "A.json"), []byte(`{"id":"A","title":"A","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/a/**"],"required_checks":["check"],"work_category":"cli","task_dependencies":["B","C"]}`), 0o644)
	_ = os.WriteFile(filepath.Join(diaDir, "B.json"), []byte(`{"id":"B","title":"B","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/b/**"],"required_checks":["check"],"work_category":"cli","task_dependencies":["D"]}`), 0o644)
	_ = os.WriteFile(filepath.Join(diaDir, "C.json"), []byte(`{"id":"C","title":"C","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/c/**"],"required_checks":["check"],"work_category":"cli","task_dependencies":["D"]}`), 0o644)
	_ = os.WriteFile(filepath.Join(diaDir, "D.json"), []byte(`{"id":"D","title":"D","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/d/**"],"required_checks":["check"],"work_category":"cli","task_dependencies":[]}`), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"validate", filepath.Join(diaDir, "A.json"), "--dag", diaDir}, nil, &out, &errBuf); rc != 0 || !strings.Contains(out.String(), "acyclic DAG") {
		t.Fatalf("diamond DAG rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}

	// Mixed .md and .json DAG with #3 reference passes.
	mixedDir := filepath.Join(dir, "mixed")
	_ = os.MkdirAll(mixedDir, 0o755)
	_ = os.WriteFile(filepath.Join(mixedDir, "3.md"), []byte("# feat: base task 3\n\n### Work Category\ncli\n\n### Objective\nBase\n\n### Expected Outcome\nLeaf\n\n### Acceptance Criteria\n- [ ] Done\n\n### Invariants\n- [ ] I1: Leaf\n\n### Allowed Paths\nsrc/base/**\n\n### Required Checks\ncheck\n\n### Task Dependencies\nnone\n"), 0o644)
	_ = os.WriteFile(filepath.Join(mixedDir, "4.json"), []byte(`{"id":4,"title":"Dep 4","objective":"O","expected_outcome":"E","acceptance_criteria":["a"],"invariants":["I2"],"allowed_paths":["src/next/**"],"required_checks":["check"],"work_category":"cli","task_dependencies":["#3"]}`), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunCLI([]string{"validate", "--dag", mixedDir}, nil, &out, &errBuf); rc != 0 {
		t.Fatalf("mixed DAG rc=%d out=%s err=%s", rc, out.String(), errBuf.String())
	}
}
