package syncer

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/assets"
	"github.com/LendYourAI/slophound/internal/board"
	"github.com/LendYourAI/slophound/internal/config"
)

type mockLabelRunner struct {
	realGit board.ExecRunner
	ghCalls [][]string
}

func (m *mockLabelRunner) Run(dir string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		return m.realGit.Run(dir, stdin, name, args...)
	}
	if name == "gh" {
		m.ghCalls = append(m.ghCalls, append([]string(nil), args...))
		return nil, nil, nil
	}
	return nil, nil, nil
}

func TestInitMultiIDEAutoDetectPacksAndIdempotency(t *testing.T) {
	// Fresh Go + Python repo auto-detects packs and installs Universal Core without IDE dotfile spam.
	fresh := filepath.Join(t.TempDir(), "fresh-repo")
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(fresh, "go.mod"), []byte("module example.com/test\n\ngo 1.21\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fresh, "pyproject.toml"), []byte("[project]\nname='x'\n"), 0o644)

	var out, errBuf bytes.Buffer
	rc := RunInit([]string{"--no-labels", fresh}, Options{Stdout: &out, Stderr: &errBuf})
	if rc != 0 {
		t.Fatalf("init rc=%d err=%s", rc, errBuf.String())
	}

	expectedFiles := []string{
		".slophound.json",
		"AGENTS.md",
		".agents/skills/shape-plan/SKILL.md",
		".agents/skills/create-tasks/SKILL.md",
		".agents/skills/task-board-claim/SKILL.md",
		".agents/skills/test-audit/SKILL.md",
		".agents/skills/go-clean-slice/SKILL.md",
		".agents/skills/py-clean-slice/SKILL.md",
		".agents/personas/spec-architect.md",
		".github/ISSUE_TEMPLATE/task-slice.yml",
		".github/ISSUE_TEMPLATE/config.yml",
		".github/pull_request_template.md",
		".github/CODEOWNERS",
	}
	for _, rel := range expectedFiles {
		if _, err := os.Stat(filepath.Join(fresh, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("missing initialized file %s: %v", rel, err)
		}
	}
	for _, removedDup := range []string{"skills/task-board-claim/SKILL.md", "personas/spec-architect.md"} {
		if _, err := os.Stat(filepath.Join(fresh, filepath.FromSlash(removedDup))); !os.IsNotExist(err) {
			t.Fatalf("duplicate root path %s should not be created by init", removedDup)
		}
	}
	for _, unwantedIDE := range []string{
		"CLAUDE.md",
		".claude",
		".cursor",
		".windsurf",
		".clinerules",
		".continue",
		".junie",
		".aider.conf.yml",
		"GEMINI.md",
		".github/copilot-instructions.md",
	} {
		if _, err := os.Stat(filepath.Join(fresh, filepath.FromSlash(unwantedIDE))); !os.IsNotExist(err) {
			t.Fatalf("%s should not be created on a clean repo under --agents auto", unwantedIDE)
		}
	}

	cfg, err := config.Load(fresh)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.Packs) != 2 || cfg.Packs[0] != "go" || cfg.Packs[1] != "python" {
		t.Fatalf("expected auto-detected packs [go python], got %v", cfg.Packs)
	}

	// Preserve existing AGENTS.md rules while appending managed block.
	existingAgentsRepo := filepath.Join(t.TempDir(), "existing-agents")
	_ = os.MkdirAll(existingAgentsRepo, 0o755)
	_ = os.WriteFile(filepath.Join(existingAgentsRepo, "AGENTS.md"), []byte("# Existing Repo Rules\nNever touch prod.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(existingAgentsRepo, ".github", "CODEOWNERS"), []byte("* @alice\n"), 0o644) // ensure .github can exist

	out.Reset()
	errBuf.Reset()
	if rc := RunInit([]string{"--no-labels", "--agents", "all", existingAgentsRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init --agents all rc=%d err=%s", rc, errBuf.String())
	}
	agentsBytes, _ := os.ReadFile(filepath.Join(existingAgentsRepo, "AGENTS.md"))
	agentsStr := string(agentsBytes)
	if !strings.Contains(agentsStr, "Never touch prod.") || !strings.Contains(agentsStr, agentsMarkerBegin) || !strings.Contains(agentsStr, agentsMarkerEnd) {
		t.Fatalf("AGENTS.md did not preserve existing rules + managed block:\n%s", agentsStr)
	}
	for _, allIDE := range []string{
		"CLAUDE.md",
		".claude/agents/spec-architect.md",
		".claude/settings.slophound.json",
		".cursor/rules/slophound.mdc",
		".windsurf/rules/slophound.md",
		".github/copilot-instructions.md",
		"GEMINI.md",
		".clinerules/slophound.md",
		".continue/rules/slophound.md",
		".junie/guidelines.md",
		".aider.conf.yml",
	} {
		if _, err := os.Stat(filepath.Join(existingAgentsRepo, filepath.FromSlash(allIDE))); err != nil {
			t.Fatalf("expected %s under --agents all: %v", allIDE, err)
		}
	}

	// Idempotency without --force preserves custom CODEOWNERS, .slophound.json, and custom skills.
	_ = os.WriteFile(filepath.Join(fresh, ".github", "CODEOWNERS"), []byte("* @alice\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fresh, ".slophound.json"), []byte(`{"version":1,"max_files":99,"packs":["custom"]}`), 0o644)
	_ = os.MkdirAll(filepath.Join(fresh, ".agents", "skills", "backend-slice"), 0o755)
	_ = os.WriteFile(filepath.Join(fresh, ".agents", "skills", "backend-slice", "SKILL.md"), []byte("# custom backend skill\n"), 0o644)

	if rc := RunInit([]string{"--no-labels", fresh}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("re-run init rc=%d err=%s", rc, errBuf.String())
	}
	coBytes, _ := os.ReadFile(filepath.Join(fresh, ".github", "CODEOWNERS"))
	if string(coBytes) != "* @alice\n" {
		t.Fatalf("CODEOWNERS overwritten without --force: %s", string(coBytes))
	}
	cfg2, _ := config.Load(fresh)
	if cfg2.MaxFiles != 99 {
		t.Fatalf(".slophound.json overwritten without --force: %+v", cfg2)
	}

	// --force updates managed files and .slophound.json while keeping custom skills.
	if rc := RunInit([]string{"--force", "--no-labels", "--pack", "php-vanilla", fresh}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init --force rc=%d err=%s", rc, errBuf.String())
	}
	cfg3, _ := config.Load(fresh)
	if cfg3.MaxFiles != 40 || len(cfg3.Packs) != 1 || cfg3.Packs[0] != "php-vanilla" {
		t.Fatalf("unexpected config after --force: %+v", cfg3)
	}
	customSkill, _ := os.ReadFile(filepath.Join(fresh, ".agents", "skills", "backend-slice", "SKILL.md"))
	if string(customSkill) != "# custom backend skill\n" {
		t.Fatalf("custom skill overwritten on --force")
	}

	// Spaces in target path & GitHub label seeding.
	spaceDir := filepath.Join(t.TempDir(), "my repo with spaces")
	_ = os.MkdirAll(spaceDir, 0o755)
	cmd := exec.Command("git", "-C", spaceDir, "init", "-q")
	if gOut, gErr := cmd.CombinedOutput(); gErr != nil {
		t.Fatalf("git init: %v\n%s", gErr, string(gOut))
	}
	_ = exec.Command("git", "-C", spaceDir, "remote", "add", "origin", "https://github.com/example/demo.git").Run()

	mr := &mockLabelRunner{}
	if rc := RunInit([]string{"--", spaceDir}, Options{Runner: mr, Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init with gh labels rc=%d err=%s", rc, errBuf.String())
	}
	if len(mr.ghCalls) < 6 {
		t.Fatalf("expected >=6 gh label create calls, got %d", len(mr.ghCalls))
	}
}

func TestSyncDryRunPreservePackAndSymlinkRejection(t *testing.T) {
	selfRoot := t.TempDir()
	validEmpty := filepath.Join(t.TempDir(), "empty")
	_ = os.MkdirAll(validEmpty, 0o755)

	var out, errBuf bytes.Buffer
	// Invalid args, missing dir, traversal, self-sync, unknown pack -> exit 2.
	badArgs := [][]string{
		{},
		{filepath.Join(t.TempDir(), "missing")},
		{validEmpty + "/../empty"},
		{validEmpty + `/..\empty`},
		{validEmpty + `\../empty`},
		{selfRoot},
		{"--pack", "nope", validEmpty},
		{"--bogus-flag", validEmpty},
	}
	for _, args := range badArgs {
		out.Reset()
		errBuf.Reset()
		if rc := RunSync(args, Options{Stdout: &out, Stderr: &errBuf, SelfRoot: selfRoot}); rc != 2 {
			t.Fatalf("args=%v rc=%d, want 2 (err=%s)", args, rc, errBuf.String())
		}
	}

	// --dry-run makes zero writes.
	dryDir := filepath.Join(t.TempDir(), "dry")
	_ = os.MkdirAll(filepath.Join(dryDir, ".agents", "skills", "task-board-claim"), 0o755)
	_ = os.MkdirAll(filepath.Join(dryDir, ".github"), 0o755)
	_ = os.WriteFile(filepath.Join(dryDir, ".agents", "skills", "task-board-claim", "SKILL.md"), []byte("# stale\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dryDir, ".github", "CODEOWNERS"), []byte("* @alice\n"), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunSync([]string{"--dry-run", dryDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("dry-run rc=%d err=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "UPDATE") || !strings.Contains(out.String(), "ADD") || !strings.Contains(out.String(), "PRESERVE") {
		t.Fatalf("dry-run missing ADD/UPDATE/PRESERVE:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dryDir, ".agents", ".slophound-manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote manifest!")
	}
	staleBytes, _ := os.ReadFile(filepath.Join(dryDir, ".agents", "skills", "task-board-claim", "SKILL.md"))
	if string(staleBytes) != "# stale\n" {
		t.Fatalf("dry-run mutated SKILL.md")
	}

	// Real sync updates core assets, preserves custom files/skills/guardrails.config.php, writes manifest, and is idempotent.
	downDir := filepath.Join(t.TempDir(), "downstream")
	_ = os.MkdirAll(filepath.Join(downDir, ".agents", "skills", "backend-slice"), 0o755)
	_ = os.MkdirAll(filepath.Join(downDir, ".agents", "skills", "frontend-ui"), 0o755)
	_ = os.MkdirAll(filepath.Join(downDir, ".agents", "skills", "task-board-claim"), 0o755)
	_ = os.MkdirAll(filepath.Join(downDir, ".github"), 0o755)
	_ = os.MkdirAll(filepath.Join(downDir, ".claude", "agents"), 0o755)
	_ = os.WriteFile(filepath.Join(downDir, ".agents", "skills", "backend-slice", "SKILL.md"), []byte("# custom backend\n"), 0o644)
	_ = os.WriteFile(filepath.Join(downDir, ".agents", "skills", "frontend-ui", "SKILL.md"), []byte("# custom frontend\n"), 0o644)
	_ = os.WriteFile(filepath.Join(downDir, ".github", "CODEOWNERS"), []byte("* @downstream\n"), 0o644)
	_ = os.WriteFile(filepath.Join(downDir, "guardrails.config.php"), []byte("<?php return ['custom' => true];\n"), 0o644)
	_ = os.WriteFile(filepath.Join(downDir, ".claude", "agents", "my-custom.md"), []byte("# custom\n"), 0o644)
	_ = os.WriteFile(filepath.Join(downDir, ".agents", "skills", "task-board-claim", "SKILL.md"), []byte("# outdated\n"), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunSync([]string{"--pack", "php-vanilla", downDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("sync rc=%d err=%s", rc, errBuf.String())
	}

	canonClaim, _ := assets.ReadFile(".agents/skills/task-board-claim/SKILL.md")
	gotClaim, _ := os.ReadFile(filepath.Join(downDir, ".agents", "skills", "task-board-claim", "SKILL.md"))
	if !bytes.Equal(canonClaim, gotClaim) {
		t.Fatalf("task-board-claim SKILL.md was not updated")
	}
	for _, skillName := range []string{"shape-plan", "create-tasks"} {
		canonSkill, _ := assets.ReadFile(".agents/skills/" + skillName + "/SKILL.md")
		gotSkill, err := os.ReadFile(filepath.Join(downDir, ".agents", "skills", skillName, "SKILL.md"))
		if err != nil || !bytes.Equal(canonSkill, gotSkill) {
			t.Fatalf("synced skill %s mismatch (err=%v)", skillName, err)
		}
	}

	packBackend, _ := assets.ReadFile("packs/php-vanilla/skills/backend-slice/SKILL.md")
	gotPackBackend, _ := os.ReadFile(filepath.Join(downDir, "packs", "php-vanilla", "skills", "backend-slice", "SKILL.md"))
	if !bytes.Equal(packBackend, gotPackBackend) {
		t.Fatalf("packs/php-vanilla/skills/backend-slice/SKILL.md mismatch")
	}

	// Custom files preserved.
	if b, _ := os.ReadFile(filepath.Join(downDir, ".agents", "skills", "backend-slice", "SKILL.md")); string(b) != "# custom backend\n" {
		t.Fatalf("custom backend-slice skill overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(downDir, ".github", "CODEOWNERS")); string(b) != "* @downstream\n" {
		t.Fatalf("CODEOWNERS overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(downDir, "guardrails.config.php")); string(b) != "<?php return ['custom' => true];\n" {
		t.Fatalf("guardrails.config.php overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(downDir, ".claude", "agents", "my-custom.md")); string(b) != "# custom\n" {
		t.Fatalf("custom claude agent overwritten")
	}

	manBytes, err := os.ReadFile(filepath.Join(downDir, ".agents", ".slophound-manifest.json"))
	if err != nil {
		t.Fatalf("missing manifest: %v", err)
	}
	var man syncManifest
	if err := json.Unmarshal(manBytes, &man); err != nil {
		t.Fatalf("invalid manifest JSON: %v", err)
	}
	if man.SlophoundVersion != "0.6.1-alpha" {
		t.Fatalf("manifest SlophoundVersion = %q, want 0.6.1-alpha", man.SlophoundVersion)
	}
	if len(man.SyncedFiles) == 0 || len(man.PreservedFiles) == 0 {
		t.Fatalf("unexpected manifest contents: %+v", man)
	}

	// Idempotent repeat sync reports zero ADD/UPDATE.
	out.Reset()
	errBuf.Reset()
	if rc := RunSync([]string{"--pack", "php-vanilla", downDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("repeat sync rc=%d err=%s", rc, errBuf.String())
	}
	for _, ln := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(ln, "ADD ") || strings.HasPrefix(ln, "UPDATE ") {
			t.Fatalf("repeat sync should be idempotent, got line: %s", ln)
		}
	}

	// --force updates CODEOWNERS and .agents/skills/backend-slice while still preserving guardrails.config.php.
	out.Reset()
	if rc := RunSync([]string{"--force", "--pack", "php-vanilla", downDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("force sync rc=%d err=%s", rc, errBuf.String())
	}
	gotForcedBackend, _ := os.ReadFile(filepath.Join(downDir, ".agents", "skills", "backend-slice", "SKILL.md"))
	if !bytes.Equal(packBackend, gotForcedBackend) {
		t.Fatalf("--force did not update .agents/skills/backend-slice/SKILL.md")
	}
	if b, _ := os.ReadFile(filepath.Join(downDir, "guardrails.config.php")); string(b) != "<?php return ['custom' => true];\n" {
		t.Fatalf("--force must NEVER overwrite guardrails.config.php")
	}

	// Symlink ancestor escape rejection and symlinked manifest rejection.
	outside := t.TempDir()
	symRepo := filepath.Join(t.TempDir(), "sym-repo")
	_ = os.MkdirAll(filepath.Join(symRepo, ".agents"), 0o755)
	if err := os.Symlink(outside, filepath.Join(symRepo, ".agents", "skills")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	out.Reset()
	errBuf.Reset()
	if rc := RunSync([]string{symRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 2 {
		t.Fatalf("expected exit 2 on symlink ancestor, got %d (err=%s)", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(outside, "task-board-claim")); !os.IsNotExist(err) {
		t.Fatalf("symlink escape wrote outside target root")
	}

	symManRepo := filepath.Join(t.TempDir(), "sym-manifest")
	_ = os.MkdirAll(filepath.Join(symManRepo, ".agents"), 0o755)
	_ = os.Symlink(filepath.Join(outside, "escaped.json"), filepath.Join(symManRepo, ".agents", ".slophound-manifest.json"))
	if rc := RunSync([]string{symManRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 2 {
		t.Fatalf("expected exit 2 on symlink manifest, got %d", rc)
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped.json")); !os.IsNotExist(err) {
		t.Fatalf("symlink manifest wrote outside target root")
	}

	// tools/slophound/packs/php-vanilla auto-detection with spaces in path.
	spaceSync := filepath.Join(t.TempDir(), "downstream repo with spaces")
	_ = os.MkdirAll(filepath.Join(spaceSync, "tools", "slophound", "packs", "php-vanilla"), 0o755)
	_ = os.MkdirAll(filepath.Join(spaceSync, "skills"), 0o755)
	_ = os.MkdirAll(filepath.Join(spaceSync, "personas"), 0o755)
	if rc := RunSync([]string{"--", spaceSync}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("space sync rc=%d err=%s", rc, errBuf.String())
	}
	for _, rel := range []string{
		"tools/slophound/packs/php-vanilla/skills/backend-slice/SKILL.md",
		"skills/task-board-claim/SKILL.md",
		"personas/spec-architect.md",
		".github/CODEOWNERS",
	} {
		if _, err := os.Stat(filepath.Join(spaceSync, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("missing synced file %s: %v", rel, err)
		}
	}

	// Auto-detected TS + Go repo installs pack skills into .agents/skills/, preserves customized skills without --force,
	// and updates them when --force is passed.
	polyDir := filepath.Join(t.TempDir(), "polyglot-repo")
	_ = os.MkdirAll(filepath.Join(polyDir, ".agents", "skills", "go-clean-slice"), 0o755)
	_ = os.WriteFile(filepath.Join(polyDir, "go.mod"), []byte("module example.com/poly\n\ngo 1.21\n"), 0o644)
	_ = os.WriteFile(filepath.Join(polyDir, "tsconfig.json"), []byte("{}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(polyDir, ".agents", "skills", "go-clean-slice", "SKILL.md"), []byte("# custom go skill\n"), 0o644)

	out.Reset()
	errBuf.Reset()
	if rc := RunSync([]string{polyDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("polyglot sync rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(polyDir, ".agents", "skills", "ts-clean-slice", "SKILL.md")); err != nil {
		t.Fatalf("expected auto-installed ts-clean-slice skill: %v", err)
	}
	customGo, _ := os.ReadFile(filepath.Join(polyDir, ".agents", "skills", "go-clean-slice", "SKILL.md"))
	if string(customGo) != "# custom go skill\n" {
		t.Fatalf("customized go-clean-slice skill overwritten without --force")
	}

	out.Reset()
	if rc := RunSync([]string{"--force", polyDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("polyglot force sync rc=%d err=%s", rc, errBuf.String())
	}
	canonGo, _ := assets.ReadFile("packs/go/skills/go-clean-slice/SKILL.md")
	updatedGo, _ := os.ReadFile(filepath.Join(polyDir, ".agents", "skills", "go-clean-slice", "SKILL.md"))
	if !bytes.Equal(canonGo, updatedGo) {
		t.Fatalf("--force did not update .agents/skills/go-clean-slice/SKILL.md")
	}
}

func TestInitGitignoreActiveTaskManagement(t *testing.T) {
	// Fresh repo gets .gitignore with .slophound/active-task.json.
	fresh := t.TempDir()
	var out, errBuf bytes.Buffer
	if rc := RunInit([]string{"--no-labels", fresh}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init fresh rc=%d err=%s", rc, errBuf.String())
	}
	giBytes, err := os.ReadFile(filepath.Join(fresh, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	if !strings.Contains(string(giBytes), ".slophound/active-task.json") {
		t.Fatalf(".gitignore missing .slophound/active-task.json:\n%s", string(giBytes))
	}

	// Existing .gitignore gets entry appended without duplication on re-run.
	existing := t.TempDir()
	giPath := filepath.Join(existing, ".gitignore")
	if err := os.WriteFile(giPath, []byte(".env\n.tmp/"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunInit([]string{"--no-labels", existing}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init existing rc=%d err=%s", rc, errBuf.String())
	}
	if rc := RunInit([]string{"--no-labels", existing}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("re-init existing rc=%d err=%s", rc, errBuf.String())
	}
	after, _ := os.ReadFile(giPath)
	if !strings.Contains(string(after), ".env\n.tmp/\n.slophound/active-task.json\n") {
		t.Fatalf("unexpected .gitignore content:\n%s", string(after))
	}
	if strings.Count(string(after), ".slophound/active-task.json") != 1 {
		t.Fatalf("duplicate .slophound/active-task.json entry:\n%s", string(after))
	}

	// Symlinked .gitignore is refused.
	outside := filepath.Join(t.TempDir(), "evil-gi")
	_ = os.WriteFile(outside, []byte(""), 0o644)
	symRepo := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(symRepo, ".gitignore")); err == nil {
		out.Reset()
		errBuf.Reset()
		if rc := RunInit([]string{"--no-labels", symRepo}, Options{Stdout: &out, Stderr: &errBuf}); rc != 2 {
			t.Fatalf("expected rc=2 for symlinked .gitignore, got %d", rc)
		}
	}

	// If .slophound/ is ignored, init keeps active-task.json ignored and unignores board.json.
	dirIgnore := t.TempDir()
	giDirPath := filepath.Join(dirIgnore, ".gitignore")
	if err := os.WriteFile(giDirPath, []byte(".slophound/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := RunInit([]string{"--no-labels", dirIgnore}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init dirIgnore rc=%d err=%s", rc, errBuf.String())
	}
	if rc := RunInit([]string{"--no-labels", dirIgnore}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("re-init dirIgnore rc=%d err=%s", rc, errBuf.String())
	}
	dirIgnoreAfter, _ := os.ReadFile(giDirPath)
	s := string(dirIgnoreAfter)
	lineCounts := make(map[string]int)
	for _, ln := range strings.Split(strings.TrimSpace(s), "\n") {
		lineCounts[strings.TrimSpace(ln)]++
	}
	for _, want := range []string{"!.slophound/", ".slophound/active-task.json", "!.slophound/board.json"} {
		if lineCounts[want] != 1 {
			t.Fatalf("expected exactly 1 line %q in .gitignore (got %d):\n%s", want, lineCounts[want], s)
		}
	}
}

func TestInitWritesDetectedRootsAndExplicitNoNodeFalseForNodeRepos(t *testing.T) {
	nextDir := filepath.Join(t.TempDir(), "nextjs-app")
	if err := os.MkdirAll(filepath.Join(nextDir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nextDir, "package.json"), []byte(`{"name":"nextjs-app"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nextDir, "tsconfig.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if rc := RunInit([]string{"--no-labels", nextDir}, Options{Stdout: &out, Stderr: &errBuf}); rc != 0 {
		t.Fatalf("init rc=%d err=%s", rc, errBuf.String())
	}

	rawCfg, err := os.ReadFile(filepath.Join(nextDir, ".slophound.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCfg), `"no_node": false`) {
		t.Fatalf("expected explicit \"no_node\": false in .slophound.json:\n%s", string(rawCfg))
	}
	cfg, err := config.Load(nextDir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.NoNodeEnabled() {
		t.Fatalf("expected NoNodeEnabled=false")
	}
	if len(cfg.AllowedPaths) != 1 || cfg.AllowedPaths[0] != "app/**" {
		t.Fatalf("expected AllowedPaths [app/**], got %v", cfg.AllowedPaths)
	}
}
