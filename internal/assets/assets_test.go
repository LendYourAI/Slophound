package assets

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var forbiddenNamespaceRe = regexp.MustCompile(`(?i)lendyourai\\+modules`)

func TestEmbeddedAssetsCompleteAndClean(t *testing.T) {
	expectedFiles := []string{
		".agents/skills/shape-plan/SKILL.md",
		".agents/skills/create-tasks/SKILL.md",
		".agents/skills/independent-pr-review/SKILL.md",
		".agents/skills/slice-spec-and-verify/SKILL.md",
		".agents/skills/task-board-claim/SKILL.md",
		".agents/skills/token-efficient-context/SKILL.md",
		".agents/skills/test-audit/SKILL.md",
		".agents/personas/adversarial-breaker.md",
		".agents/personas/principal-craftsman.md",
		".agents/personas/reality-checker.md",
		".agents/personas/spec-architect.md",
		".agents/personas/ui-art-director.md",
		"skills/task-board-claim/SKILL.md",
		"personas/spec-architect.md",
		"templates/github/CODEOWNERS.example",
		"templates/github/pull_request_template.md",
		"templates/github/ISSUE_TEMPLATE/config.yml",
		"templates/github/ISSUE_TEMPLATE/task-slice.yml",
		"schema/task-contract.v1.json",
		"schema/plan-manifest.v1.json",
		"packs/typescript/skills/ts-clean-slice/SKILL.md",
		"packs/python/skills/py-clean-slice/SKILL.md",
		"packs/go/skills/go-clean-slice/SKILL.md",
		"packs/rust/skills/rust-clean-slice/SKILL.md",
		"packs/php-vanilla/skills/backend-slice/SKILL.md",
		"packs/php-vanilla/skills/frontend-ui/SKILL.md",
		"internal/assets/ide/claude-settings.json",
		"internal/assets/ide/cursor-slophound.mdc",
		"internal/assets/ide/copilot-instructions.md",
		"internal/assets/ide/agents-snippet.md",
		"internal/assets/ide/windsurf-slophound.md",
		"internal/assets/ide/cline-slophound.md",
		"internal/assets/ide/continue-slophound.md",
		"internal/assets/ide/junie-guidelines.md",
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
	if len(skills) != 13 {
		t.Fatalf("ListSkills() count = %d, want 13 (%v)", len(skills), skills)
	}

	expectedCounts := map[string]int{
		"typescript":  1,
		"python":      1,
		"go":          1,
		"rust":        1,
		"php-vanilla": 2,
	}
	for packName, wantCount := range expectedCounts {
		packSkills, err := ListPackSkills(packName)
		if err != nil || len(packSkills) != wantCount {
			t.Fatalf("ListPackSkills(%q) = %v, err=%v; want %d", packName, packSkills, err, wantCount)
		}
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
	if len(ideFiles) != 8 {
		t.Fatalf("ListIDE() count = %d, want 8 (%v)", len(ideFiles), ideFiles)
	}
	ideForbiddenRe := regexp.MustCompile(`(?i)(package\.json|node_modules|\bphp\b)`)
	for _, idePath := range ideFiles {
		ideRaw, rErr := ReadFile(idePath)
		if rErr != nil {
			t.Fatalf("ReadFile(%q): %v", idePath, rErr)
		}
		if ideForbiddenRe.Match(ideRaw) {
			t.Errorf("IDE adapter asset %q must not mention package.json, node_modules, or PHP", idePath)
		}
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

func TestMarkdownContextBudgetsAndNoDuplicates(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at %s: %v", root, err)
	}

	// Ensure removed duplicate skill/persona/template paths stay deleted on disk.
	for _, dup := range []string{
		"skills",
		"personas",
		"templates/github/pull_request_template.md",
		"templates/github/ISSUE_TEMPLATE",
	} {
		if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(dup))); !os.IsNotExist(statErr) {
			t.Errorf("duplicate path %q must not exist on disk", dup)
		}
	}

	assertBudget := func(rel string, maxLines, maxBytes int) {
		t.Helper()
		raw, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if readErr != nil {
			t.Fatalf("read %s: %v", rel, readErr)
		}
		lines := bytes.Count(raw, []byte("\n"))
		if len(raw) > 0 && raw[len(raw)-1] != '\n' {
			lines++
		}
		if lines > maxLines || len(raw) > maxBytes {
			t.Errorf("%s exceeds context budget: got %d lines / %d bytes (limit %d lines / %d bytes)",
				rel, lines, len(raw), maxLines, maxBytes)
		}
	}

	assertBudget("AGENTS.md", 85, 3600)
	assertBudget("internal/assets/ide/agents-snippet.md", 35, 3600)

	checkGlob := func(pattern string, maxLines, maxBytes int) {
		matches, globErr := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if globErr != nil {
			t.Fatalf("glob %s: %v", pattern, globErr)
		}
		if len(matches) == 0 {
			t.Fatalf("glob %s matched 0 files", pattern)
		}
		for _, m := range matches {
			rel, _ := filepath.Rel(root, m)
			assertBudget(filepath.ToSlash(rel), maxLines, maxBytes)
		}
	}

	checkGlob(".agents/skills/*/SKILL.md", 85, 3500)
	checkGlob("packs/*/skills/*/SKILL.md", 75, 3000)
	checkGlob(".agents/personas/*.md", 45, 1800)
}

func TestCanonicalAssetPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{".", ""},
		{"skills", ".agents/skills"},
		{"skills/task-board-claim/SKILL.md", ".agents/skills/task-board-claim/SKILL.md"},
		{"personas", ".agents/personas"},
		{"personas/reality-checker.md", ".agents/personas/reality-checker.md"},
		{"templates/github/pull_request_template.md", ".github/pull_request_template.md"},
		{"templates/github/ISSUE_TEMPLATE", ".github/ISSUE_TEMPLATE"},
		{"templates/github/ISSUE_TEMPLATE/config.yml", ".github/ISSUE_TEMPLATE/config.yml"},
		{"templates/github/CODEOWNERS.example", "templates/github/CODEOWNERS.example"},
		{".agents/skills/task-board-claim/SKILL.md", ".agents/skills/task-board-claim/SKILL.md"},
	}
	for _, tc := range cases {
		if got := CanonicalAssetPath(tc.in); got != tc.want {
			t.Errorf("CanonicalAssetPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUniversalSkillsExamplesAndStackNeutrality(t *testing.T) {
	createTasks, err := ReadFile(".agents/skills/create-tasks/SKILL.md")
	if err != nil {
		t.Fatalf("read create-tasks: %v", err)
	}
	ct := string(createTasks)
	for _, want := range []string{
		`"plan_version"`,
		`"id"`,
		`"title"`,
		`"type"`,
		`"wave"`,
		`"objective"`,
		`"expected_outcome"`,
		`"allowed_paths"`,
		`"acceptance_criteria"`,
		`"invariants"`,
		"STOP",
	} {
		if !bytes.Contains(createTasks, []byte(want)) {
			t.Errorf("create-tasks/SKILL.md missing required example/instruction %q: %s", want, ct)
		}
	}

	shapePlan, err := ReadFile(".agents/skills/shape-plan/SKILL.md")
	if err != nil {
		t.Fatalf("read shape-plan: %v", err)
	}
	if !bytes.Contains(bytes.ToLower(shapePlan), []byte("migration")) || !bytes.Contains(bytes.ToLower(shapePlan), []byte("backfill")) {
		t.Errorf("shape-plan/SKILL.md must include database schema migration / backfill cue")
	}

	universalSkills := []string{
		".agents/skills/shape-plan/SKILL.md",
		".agents/skills/create-tasks/SKILL.md",
		".agents/skills/independent-pr-review/SKILL.md",
		".agents/skills/slice-spec-and-verify/SKILL.md",
		".agents/skills/task-board-claim/SKILL.md",
		".agents/skills/token-efficient-context/SKILL.md",
		".agents/skills/test-audit/SKILL.md",
	}
	forbidden := []string{
		"go.mod stdlib-only",
		"`go.mod` stdlib-only",
		"go vet ./...",
		"go test -count=1",
		"zero Node/PHP",
		"zero Node/downstream",
		"./tests/run.sh",
	}
	for _, rel := range universalSkills {
		raw, readErr := ReadFile(rel)
		if readErr != nil {
			t.Fatalf("ReadFile(%q): %v", rel, readErr)
		}
		if !bytes.Contains(bytes.ToLower(raw), []byte("prerequisite: `slophound`")) {
			t.Errorf("%s missing 1-line slophound CLI prerequisite", rel)
		}
		for _, bad := range forbidden {
			if bytes.Contains(raw, []byte(bad)) {
				t.Errorf("universal skill %s contains repo-specific rule %q", rel, bad)
			}
		}
	}
}

func TestEmbeddedSkillsUseWhenFrontmatter(t *testing.T) {
	skills, err := ListSkills()
	if err != nil {
		t.Fatalf("ListSkills() failed: %v", err)
	}
	if len(skills) != 13 {
		t.Fatalf("ListSkills() count = %d, want 13 (%v)", len(skills), skills)
	}

	for _, rel := range skills {
		raw, rErr := ReadFile(rel)
		if rErr != nil {
			t.Fatalf("ReadFile(%q): %v", rel, rErr)
		}
		desc, ok := extractFrontmatterDescription(string(raw))
		if !ok {
			t.Fatalf("%s missing YAML frontmatter description", rel)
		}
		if !strings.HasPrefix(desc, "Use when ") && !strings.HasPrefix(desc, "Use whenever ") {
			t.Errorf("%s description must start with 'Use when ' or 'Use whenever ' (case-sensitive), got %q", rel, desc)
		}
	}
}

func extractFrontmatterDescription(content string) (string, bool) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" {
			break
		}
		if strings.HasPrefix(trimmed, "description:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				val = val[1 : len(val)-1]
			}
			return val, true
		}
	}
	return "", false
}
