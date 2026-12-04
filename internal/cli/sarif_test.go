package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSARIFReportStructureRulesAndFallback(t *testing.T) {
	repoWithConfig := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoWithConfig, ".slophound.json"), []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatalf("write .slophound.json: %v", err)
	}

	rawSecret := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz123456"
	rep := Report{
		OK: false,
		Findings: []Finding{
			{
				RuleID:   "CUSTOM-RULE-Z",
				Severity: "warning",
				Path:     "src/custom.go",
				Line:     12,
				Message:  "avoid custom anti-pattern",
			},
			{
				RuleID:   "max-files",
				Severity: "error",
				Path:     "",
				Line:     0,
				Message:  "25 changed files exceeds limit 20",
			},
			{
				RuleID:   "github-token",
				Severity: "error",
				Path:     `src\leak.go`,
				Line:     7,
				Message:  "leaked token " + rawSecret,
			},
		},
	}

	encoded, err := encodeSARIF(rep, repoWithConfig)
	if err != nil {
		t.Fatalf("encodeSARIF: %v", err)
	}
	sarifText := string(encoded)
	if strings.Contains(sarifText, rawSecret) {
		t.Fatalf("SARIF output leaked raw secret string")
	}

	var doc map[string]any
	if err := json.Unmarshal(encoded, &doc); err != nil {
		t.Fatalf("unmarshal SARIF: %v\n%s", err, sarifText)
	}
	if doc["$schema"] != "https://json.schemastore.org/sarif-2.1.0.json" {
		t.Fatalf("unexpected $schema: %v", doc["$schema"])
	}
	if doc["version"] != "2.1.0" {
		t.Fatalf("unexpected version: %v", doc["version"])
	}

	runs := doc["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	run := runs[0].(map[string]any)
	driver := run["tool"].(map[string]any)["driver"].(map[string]any)
	if driver["name"] != "Slophound" || driver["semanticVersion"] != Version {
		t.Fatalf("unexpected driver metadata: %+v", driver)
	}

	rulesRaw := driver["rules"].([]any)
	if len(rulesRaw) != 3 {
		t.Fatalf("expected 3 sorted rules, got %d", len(rulesRaw))
	}
	// Sorted alphabetically: CUSTOM-RULE-Z, github-token, max-files.
	wantOrder := []string{"CUSTOM-RULE-Z", "github-token", "max-files"}
	for i, wantID := range wantOrder {
		rMap := rulesRaw[i].(map[string]any)
		if rMap["id"] != wantID {
			t.Fatalf("rule[%d].id = %v, want %s", i, rMap["id"], wantID)
		}
	}

	// Verify catalog enrichment on github-token (index 1).
	ghRule := rulesRaw[1].(map[string]any)
	ghProps := ghRule["properties"].(map[string]any)
	if ghProps["security-severity"] != "9.5" {
		t.Fatalf("github-token security-severity = %v, want 9.5", ghProps["security-severity"])
	}
	if _, ok := ghRule["help"].(map[string]any); !ok {
		t.Fatalf("github-token missing help object: %+v", ghRule)
	}
	if ghRule["helpUri"] != slophoundURI {
		t.Fatalf("github-token helpUri = %v, want %s", ghRule["helpUri"], slophoundURI)
	}

	// Verify results: Line <= 0 omits region, empty Path falls back to .slophound.json, Windows slash normalized.
	results := run["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	// Result 1: max-files with Path="" and Line=0.
	maxFilesLoc := results[1].(map[string]any)["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)
	if _, hasRegion := maxFilesLoc["region"]; hasRegion {
		t.Fatalf("expected region to be omitted when Line <= 0, got %+v", maxFilesLoc)
	}
	if maxFilesLoc["artifactLocation"].(map[string]any)["uri"] != ".slophound.json" {
		t.Fatalf("expected .slophound.json fallback URI, got %+v", maxFilesLoc["artifactLocation"])
	}

	// Result 2: github-token with Line=7 and normalized URI.
	ghLoc := results[2].(map[string]any)["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)
	if ghLoc["artifactLocation"].(map[string]any)["uri"] != "src/leak.go" {
		t.Fatalf("expected forward-slash URI src/leak.go, got %+v", ghLoc["artifactLocation"])
	}
	if ghLoc["region"].(map[string]any)["startLine"] != float64(7) {
		t.Fatalf("expected startLine 7, got %+v", ghLoc["region"])
	}

	// Without .slophound.json on disk, empty Path falls back to README.md.
	emptyRepo := t.TempDir()
	noCfgEncoded, err := encodeSARIF(Report{
		Findings: []Finding{{RuleID: "max-files", Severity: "error", Message: "too many files"}},
	}, emptyRepo)
	if err != nil {
		t.Fatalf("encodeSARIF emptyRepo: %v", err)
	}
	var noCfgDoc map[string]any
	if err := json.Unmarshal(noCfgEncoded, &noCfgDoc); err != nil {
		t.Fatalf("unmarshal noCfgDoc: %v", err)
	}
	noCfgURI := noCfgDoc["runs"].([]any)[0].(map[string]any)["results"].([]any)[0].(map[string]any)["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)["artifactLocation"].(map[string]any)["uri"]
	if noCfgURI != "README.md" {
		t.Fatalf("expected README.md fallback URI when .slophound.json missing, got %v", noCfgURI)
	}
}

func TestBuildSARIFReportEmptyFindingsZeroSlices(t *testing.T) {
	encoded, err := encodeSARIF(Report{OK: true}, t.TempDir())
	if err != nil {
		t.Fatalf("encodeSARIF: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(encoded, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	run := doc["runs"].([]any)[0].(map[string]any)
	results, ok := run["results"].([]any)
	if !ok || len(results) != 0 {
		t.Fatalf("expected non-null empty results array, got %#v", run["results"])
	}
	rulesArr, ok := run["tool"].(map[string]any)["driver"].(map[string]any)["rules"].([]any)
	if !ok || len(rulesArr) != 0 {
		t.Fatalf("expected non-null empty rules array, got %#v", run["tool"])
	}
}

func TestConfineSARIFOutPathRejectsTraversalAndSymlinks(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()

	for _, bad := range []string{
		"",
		"   ",
		".",
		"..",
		"../outside.sarif",
		"reports/../../outside.sarif",
		filepath.Join(outside, "escape.sarif"),
		repo,
	} {
		if _, err := confineSARIFOutPath(repo, bad); err == nil {
			t.Fatalf("expected error for confined path %q", bad)
		}
	}

	if err := os.MkdirAll(filepath.Join(repo, "dir-only"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := confineSARIFOutPath(repo, "dir-only"); err == nil {
		t.Fatalf("expected error when --sarif-out targets an existing directory")
	}

	// Valid nested nonexistent path resolves cleanly inside repo.
	target, err := confineSARIFOutPath(repo, "reports/slophound.sarif")
	if err != nil {
		t.Fatalf("unexpected confinement error: %v", err)
	}
	if !strings.HasSuffix(filepath.ToSlash(target), "/reports/slophound.sarif") {
		t.Fatalf("unexpected confined target: %q", target)
	}

	// Symlink directory and symlink file rejection (when OS allows creating symlinks).
	linkDir := filepath.Join(repo, "link-dir")
	if err := os.Symlink(outside, linkDir); err == nil {
		if _, err := confineSARIFOutPath(repo, "link-dir/out.sarif"); err == nil {
			t.Fatalf("expected error for symlinked parent directory")
		}
	}
	linkFile := filepath.Join(repo, "link.sarif")
	if err := os.Symlink(filepath.Join(outside, "victim.sarif"), linkFile); err == nil {
		if _, err := confineSARIFOutPath(repo, "link.sarif"); err == nil {
			t.Fatalf("expected error for symlinked target file")
		}
	}
}
