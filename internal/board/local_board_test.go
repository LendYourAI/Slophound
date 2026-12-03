package board

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type exportFakeRunner struct {
	nextIssue int
	failAfter int
	created   []ghCall
	closed    []string
}

func (r *exportFakeRunner) Run(_ string, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if name != "gh" {
		return nil, []byte("unexpected command: " + name), errors.New("unexpected command")
	}
	if len(args) >= 2 && args[0] == "label" && args[1] == "create" {
		return nil, nil, nil
	}
	if len(args) >= 2 && args[0] == "issue" && args[1] == "create" {
		if r.failAfter > 0 && len(r.created) >= r.failAfter {
			return nil, []byte("simulated API rate limit"), errors.New("exit status 1")
		}
		r.created = append(r.created, ghCall{
			Args:  append([]string(nil), args...),
			Stdin: string(stdin),
		})
		if r.nextIssue == 0 {
			r.nextIssue = 50
		}
		num := r.nextIssue
		r.nextIssue++
		return []byte(fmt.Sprintf("https://github.com/acme/demo/issues/%d\n", num)), nil, nil
	}
	if len(args) >= 3 && args[0] == "issue" && args[1] == "close" {
		r.closed = append(r.closed, args[2])
		return nil, nil, nil
	}
	return nil, []byte("unsupported mock gh: " + strings.Join(args, " ")), errors.New("exit status 1")
}

func TestLocalBoardSymlinkConfinement(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte(`{"version":1,"next_id":1,"items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	slopDir := filepath.Join(repo, ".slophound")
	if err := os.MkdirAll(slopDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(slopDir, "board.json")); err == nil {
		if _, _, err := LoadLocalBoard(repo); err == nil {
			t.Fatalf("expected symlinked board.json to be refused on LoadLocalBoard")
		}
		if err := SaveLocalBoard(repo, LocalBoard{Version: 1, NextID: 1}); err == nil {
			t.Fatalf("expected symlinked board.json to be refused on SaveLocalBoard")
		}
	}

	outsideDir := t.TempDir()
	repo2 := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(repo2, ".slophound")); err == nil {
		if err := SaveLocalBoard(repo2, LocalBoard{Version: 1, NextID: 1}); err == nil {
			t.Fatalf("expected symlinked .slophound directory to be refused")
		}
	}
}

func TestExportGitHubIdempotentPartialFailureAndRemap(t *testing.T) {
	repoDir := t.TempDir()
	lb := LocalBoard{
		Version:   LocalBoardVersion,
		Repo:      "acme/demo",
		PlanTitle: "Local Plan",
		NextID:    4,
		Items: []LocalBoardItem{
			{
				Number:    2,
				SliceID:   "S2",
				Wave:      1,
				Title:     "feat(api): depend on S1",
				Status:    LocalStatusReady,
				DependsOn: []int{1},
				Body:      "### Objective\n\nBuild S2\n\n### Task Dependencies\n\n- #1\n",
			},
			{
				Number:  1,
				SliceID: "S1",
				Wave:    0,
				Title:   "feat(core): spine schema",
				Status:  LocalStatusDone,
				Body:    "### Objective\n\nBuild S1\n\n### Task Dependencies\n\nNone\n",
			},
			{
				Number:    3,
				SliceID:   "S3",
				Wave:      2,
				Title:     "feat(ui): depend on S2",
				Status:    LocalStatusBlocked,
				DependsOn: []int{2},
				Body:      "### Objective\n\nBuild S3\n\n### Task Dependencies\n\n- #2\n",
			},
		},
	}
	if err := SaveLocalBoard(repoDir, lb); err != nil {
		t.Fatalf("SaveLocalBoard: %v", err)
	}

	// Simulate partial export: fail after 1st created issue (#1 -> #50).
	runner := &exportFakeRunner{nextIssue: 50, failAfter: 1}
	var out, errBuf bytes.Buffer
	deps := Deps{
		Runner:  runner,
		Stdout:  &out,
		Stderr:  &errBuf,
		WorkDir: repoDir,
		Now:     func() time.Time { return time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC) },
	}

	if rc := RunExportGitHub([]string{"--repo", "acme/demo"}, deps); rc != 1 {
		t.Fatalf("expected partial failure rc=1, got %d (out=%s err=%s)", rc, out.String(), errBuf.String())
	}
	if len(runner.created) != 1 || len(runner.closed) != 1 || runner.closed[0] != "50" {
		t.Fatalf("expected 1 created and closed #50 before partial failure, got created=%d closed=%v", len(runner.created), runner.closed)
	}

	afterPartial, found, err := LoadLocalBoard(repoDir)
	if err != nil || !found {
		t.Fatalf("LoadLocalBoard after partial: found=%v err=%v", found, err)
	}
	_, item1 := afterPartial.FindItem(1)
	_, item2 := afterPartial.FindItem(2)
	if item1.ExportedIssue == nil || *item1.ExportedIssue != 50 || item1.ExportedRepo != "acme/demo" {
		t.Fatalf("expected item #1 persisted with ExportedIssue=50, got %+v", item1)
	}
	if item2.ExportedIssue != nil {
		t.Fatalf("expected item #2 unexported after partial failure, got %+v", item2)
	}

	// Resume export without failAfter: #1 is skipped, #2 -> #51 (with #1 remapped to #50), #3 -> #52 (with #2 remapped to #51).
	runner.failAfter = 0
	out.Reset()
	errBuf.Reset()
	if rc := RunExportGitHub([]string{"--repo", "acme/demo"}, deps); rc != 0 {
		t.Fatalf("expected resumed export rc=0, got %d (err=%s)", rc, errBuf.String())
	}
	if len(runner.created) != 3 {
		t.Fatalf("expected total 3 created issues across partial+resume, got %d", len(runner.created))
	}
	if !strings.Contains(runner.created[1].Stdin, "- #50") {
		t.Fatalf("expected exported S2 body to remap #1 -> #50, got:\n%s", runner.created[1].Stdin)
	}
	if !strings.Contains(runner.created[2].Stdin, "- #51") {
		t.Fatalf("expected exported S3 body to remap #2 -> #51, got:\n%s", runner.created[2].Stdin)
	}

	// Third run is completely idempotent (0 created, 3 skipped).
	out.Reset()
	errBuf.Reset()
	if rc := RunExportGitHub([]string{"--repo", "acme/demo"}, deps); rc != 0 {
		t.Fatalf("expected idempotent re-run rc=0, got %d (err=%s)", rc, errBuf.String())
	}
	if len(runner.created) != 3 {
		t.Fatalf("expected no additional gh issue create calls on re-run, got %d", len(runner.created))
	}
	if !strings.Contains(out.String(), "0 exported, 3 skipped") {
		t.Fatalf("expected '0 exported, 3 skipped', got %q", out.String())
	}
}
