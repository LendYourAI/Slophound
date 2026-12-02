package assets

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"regexp"
	"testing"
)

var forbiddenNamespaceRe = regexp.MustCompile(`(?i)lendyourai\\+modules`)

func TestEmbeddedAssetsCompleteAndClean(t *testing.T) {
	expectedFiles := []string{
		"skills/independent-pr-review/SKILL.md",
		"skills/slice-spec-and-verify/SKILL.md",
		"skills/task-board-claim/SKILL.md",
		"personas/adversarial-breaker.md",
		"personas/principal-craftsman.md",
		"personas/reality-checker.md",
		"personas/spec-architect.md",
		"personas/ui-art-director.md",
		"templates/github/CODEOWNERS.example",
		"templates/github/pull_request_template.md",
		"templates/github/ISSUE_TEMPLATE/config.yml",
		"templates/github/ISSUE_TEMPLATE/task-slice.yml",
		"schema/task-contract.v1.json",
		"packs/php-vanilla/skills/backend-slice/SKILL.md",
		"packs/php-vanilla/skills/frontend-ui/SKILL.md",
		"internal/assets/ide/claude-settings.json",
		"internal/assets/ide/cursor-slophound.mdc",
		"internal/assets/ide/copilot-instructions.md",
		"internal/assets/ide/agents-snippet.md",
	}

	for _, p := range expectedFiles {
		data, err := ReadFile(p)
		if err != nil {
			t.Fatalf("ReadFile(%q) failed: %v", p, err)
		}
		if len(data) == 0 {
			t.Fatalf("ReadFile(%q) returned empty file", p)
		}
	}

	// Verify helper listing functions include expected entries.
	skills, err := ListSkills()
	if err != nil {
		t.Fatalf("ListSkills() failed: %v", err)
	}
	if len(skills) != 5 {
		t.Fatalf("ListSkills() count = %d, want 5 (%v)", len(skills), skills)
	}

	personas, err := ListPersonas()
	if err != nil {
		t.Fatalf("ListPersonas() failed: %v", err)
	}
	if len(personas) != 5 {
		t.Fatalf("ListPersonas() count = %d, want 5 (%v)", len(personas), personas)
	}

	ideFiles, err := ListIDE()
	if err != nil {
		t.Fatalf("ListIDE() failed: %v", err)
	}
	if len(ideFiles) != 4 {
		t.Fatalf("ListIDE() count = %d, want 4 (%v)", len(ideFiles), ideFiles)
	}

	// Validate claude-settings.json is valid JSON.
	claudeData, err := ReadFile("internal/assets/ide/claude-settings.json")
	if err != nil {
		t.Fatalf("ReadFile claude-settings.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(claudeData, &parsed); err != nil {
		t.Fatalf("claude-settings.json invalid JSON: %v", err)
	}
	if _, ok := parsed["hooks"]; !ok {
		t.Fatalf("claude-settings.json missing hooks key")
	}

	// Walk all embedded files to ensure zero proprietary namespaces and LF line endings.
	if err := Walk(".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := ReadFile(p)
		if err != nil {
			return err
		}
		if forbiddenNamespaceRe.Match(data) {
			t.Errorf("embedded asset %q contains forbidden downstream namespace", p)
		}
		if bytes.Contains(data, []byte("\r")) {
			t.Errorf("embedded asset %q contains CR (CRLF) byte", p)
		}
		return nil
	}); err != nil {
		t.Fatalf("Walk failed: %v", err)
	}
}

func TestReadFileRejectsInvalidPaths(t *testing.T) {
	for _, bad := range []string{"", ".", "../go.mod", "skills/../go.mod", "nonexistent/file.txt"} {
		if _, err := ReadFile(bad); err == nil {
			t.Errorf("ReadFile(%q) expected error, got nil", bad)
		}
	}
}
