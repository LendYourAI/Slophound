package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIContextCompilerModeAndLegacyCompatibility(t *testing.T) {
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".gitignore", ".slophound/active-task.json\n")
	writeFileCLI(t, repo, ".slophound.json", `{"version":1,"allowed_paths":["**"],"packs":["go"]}`)
	writeFileCLI(t, repo, "go.mod", "module example.com/ctxcli\n\ngo 1.21\n")
	writeFileCLI(t, repo, "internal/db/pool.go", "package db\ntype Pool struct { Max int }\nfunc Open() *Pool { return &Pool{} }\n")
	writeFileCLI(t, repo, ".slophound/memory/mem-pool.md", "---\nid: mem-pool\ntitle: Keep pool bounded\nkind: invariant\npaths:\n  - \"internal/db/**\"\nevidence: \"D-04\"\nupdated_at: \"2026-12-15T00:00:00Z\"\n---\nAlways cap max connections.\n")
	writeFileCLI(t, repo, "task.json", `{"id":"T-12","title":"Audit pool","objective":"Inspect pool limits","allowed_paths":["internal/db/**"],"acceptance_criteria":["go test passes"]}`)
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-q", "-m", "chore: seed ctx repo")

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	// 1. Compiler mode via --paths emits canonical prompt-cache sections.
	if code := app.Run([]string{"context", "--repo-dir", repo, "--paths", "internal/db/**", "--max-tokens", "2000"}); code != 0 {
		t.Fatalf("context --paths failed rc=%d err=%s", code, errBuf.String())
	}
	md := out.String()
	for _, want := range []string{
		"## Context Pack (`context_pack`)",
		"## Memory Cards (`memory_card`)",
		"## Active Decisions (`decision`)",
		"## Repo Map (`repo_map`)",
		"func Open() *Pool",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("compiled markdown missing %q:\n%s", want, md)
		}
	}

	// 2. Compiler mode via --task JSON file + --format json.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--task", "task.json", "--format", "json"}); code != 0 {
		t.Fatalf("context --task failed rc=%d err=%s", code, errBuf.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("invalid compiled context json: %v\n%s", err, out.String())
	}

	// 3. Traversal in --task fails cleanly with exit 2.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--task", "../escape.json"}); code != 2 {
		t.Fatalf("expected exit 2 for --task traversal, got %d", code)
	}

	// 4. Symlinked --task target fails cleanly with exit 2.
	outside := filepath.Join(t.TempDir(), "evil-task.json")
	_ = os.WriteFile(outside, []byte(`{"id":"T-evil"}`), 0o644)
	linkTask := filepath.Join(repo, "link-task.json")
	if err := os.Symlink(outside, linkTask); err == nil {
		out.Reset()
		errBuf.Reset()
		if code := app.Run([]string{"context", "--repo-dir", repo, "--task", "link-task.json"}); code != 2 {
			t.Fatalf("expected exit 2 for symlinked --task, got %d", code)
		}
	}

	// 5. Markdown --task contract, --compile flag, and invalid flags.
	writeFileCLI(t, repo, "issue.md", "# Issue 12: Pool Limits\n\n## Allowed Paths\n- `internal/db/**`\n\n## Acceptance Criteria\n- Cap max open connections\n")
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo, "--task", "issue.md", "--compile"}); code != 0 || !strings.Contains(out.String(), "Cap max open connections") {
		t.Fatalf("context --task issue.md failed rc=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	if code := app.Run([]string{"context", "--repo-dir", repo, "--task", outside}); code != 2 {
		t.Fatalf("expected exit 2 for external absolute --task, got %d", code)
	}
	if code := app.Run([]string{"context", "--repo-dir", repo, "--paths", "../outside/**"}); code != 2 {
		t.Fatalf("expected exit 2 for --paths traversal, got %d", code)
	}
	if code := app.Run([]string{"context", "--repo-dir", repo, "--compile", "--max-tokens", "0"}); code != 2 {
		t.Fatalf("expected exit 2 for --max-tokens 0, got %d", code)
	}
	if code := app.Run([]string{"context", "--repo-dir", repo, "--compile", "--format", "xml"}); code != 2 {
		t.Fatalf("expected exit 2 for invalid --format xml, got %d", code)
	}

	// 6. Legacy mode (no compiler flags) keeps concise <350-token session-resume output.
	out.Reset()
	errBuf.Reset()
	if code := app.Run([]string{"context", "--repo-dir", repo}); code != 0 {
		t.Fatalf("legacy context failed rc=%d err=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Branch:") || !strings.Contains(out.String(), "Next:") {
		t.Fatalf("unexpected legacy context output:\n%s", out.String())
	}
}
