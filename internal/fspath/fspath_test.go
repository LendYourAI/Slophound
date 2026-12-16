package fspath

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func mustSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable on this Windows host: %v", err)
		}
		t.Fatalf("os.Symlink(%q, %q) failed: %v", target, link, err)
	}
}

func TestConfineRoot(t *testing.T) {
	base := t.TempDir()
	valid := filepath.Join(base, "repo")
	if err := os.MkdirAll(valid, 0o755); err != nil {
		t.Fatal(err)
	}

	dir, rootReal, err := ConfineRoot("  " + valid + "  ")
	if err != nil {
		t.Fatalf("ConfineRoot valid failed: %v", err)
	}
	if dir != valid {
		t.Fatalf("got dir %q, want %q", dir, valid)
	}
	wantReal, _ := filepath.EvalSymlinks(valid)
	if rootReal != wantReal {
		t.Fatalf("got rootReal %q, want %q", rootReal, wantReal)
	}

	// Empty defaults to "."
	dotDir, _, err := ConfineRoot("   ")
	if err != nil || dotDir != "." {
		t.Fatalf("ConfineRoot empty: got (%q, %v), want (\".\", nil)", dotDir, err)
	}

	// File root rejected.
	fileRoot := filepath.Join(base, "not-a-dir")
	if err := os.WriteFile(fileRoot, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfineRoot(fileRoot); err == nil {
		t.Fatalf("expected error for file root")
	}

	// Missing root rejected.
	if _, _, err := ConfineRoot(filepath.Join(base, "missing")); err == nil {
		t.Fatalf("expected error for missing root")
	}

	// Symlinked root rejected (with and without trailing separator).
	symRoot := filepath.Join(base, "sym-repo")
	mustSymlinkOrSkip(t, valid, symRoot)
	if _, _, err := ConfineRoot(symRoot); err == nil {
		t.Fatalf("expected error for symlinked root")
	}
	if _, _, err := ConfineRoot(symRoot + string(os.PathSeparator)); err == nil {
		t.Fatalf("expected error for symlinked root with trailing separator")
	}
	if cleanedDir, _, err := ConfineRoot(valid + string(os.PathSeparator)); err != nil || cleanedDir != valid {
		t.Fatalf("ConfineRoot with trailing separator = (%q, %v), want (%q, nil)", cleanedDir, err, valid)
	}
}

func TestIsWithinRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	if !IsWithinRoot(root, root) {
		t.Fatalf("expected root to be within root")
	}
	if !IsWithinRoot(root, filepath.Join(root, "sub", "file.go")) {
		t.Fatalf("expected nested file to be within root")
	}
	if IsWithinRoot(root, filepath.Dir(root)) {
		t.Fatalf("expected parent dir to be outside root")
	}
	if IsWithinRoot(root, filepath.Join(filepath.Dir(root), "other", "file.go")) {
		t.Fatalf("expected sibling dir to be outside root")
	}
	if runtime.GOOS == "windows" {
		if !IsWithinRoot(strings.ToUpper(root), strings.ToLower(filepath.Join(root, "sub"))) {
			t.Fatalf("expected case-insensitive match on Windows")
		}
	}
}

func TestConfineDir(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()

	// Missing directory with create=false.
	got, exists, err := ConfineDir(repo, []string{".slophound", "memory"}, false)
	if err != nil || exists || got != "" {
		t.Fatalf("expected missing dir (\"\", false, nil), got (%q, %v, %v)", got, exists, err)
	}

	// Missing directory with create=true creates iteratively.
	got, exists, err = ConfineDir(repo, []string{".slophound", "memory"}, true)
	if err != nil || !exists {
		t.Fatalf("expected created dir, got (%q, %v, %v)", got, exists, err)
	}
	if info, statErr := os.Stat(got); statErr != nil || !info.IsDir() {
		t.Fatalf("created dir missing or not dir: %v", statErr)
	}

	// Invalid segments rejected, including after missing prefix segments when create=false.
	for _, seg := range []string{"", ".", "..", "a/b", `a\b`} {
		if _, _, err := ConfineDir(repo, []string{seg}, false); err == nil {
			t.Fatalf("expected error for invalid segment %q", seg)
		}
	}
	if _, _, err := ConfineDir(repo, []string{"missing", ".."}, false); err == nil {
		t.Fatalf("expected error for '..' following missing segment with create=false")
	}

	// File in directory path rejected.
	fileSeg := filepath.Join(repo, "plain-file")
	if err := os.WriteFile(fileSeg, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfineDir(repo, []string{"plain-file", "child"}, false); err == nil {
		t.Fatalf("expected error when segment is a regular file")
	}

	// Symlinked parent segment rejected.
	symParent := filepath.Join(repo, "sym-parent")
	mustSymlinkOrSkip(t, outside, symParent)
	if _, _, err := ConfineDir(repo, []string{"sym-parent", "child"}, true); err == nil {
		t.Fatalf("expected error for symlinked parent segment")
	}
}

func TestConfineExistingFile(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()

	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(sub, "task.json")
	if err := os.WriteFile(target, []byte(`{"id":"1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Valid relative and inside-root absolute path.
	wantReal, _ := filepath.EvalSymlinks(target)
	gotRel, err := ConfineExistingFile(repo, "sub/task.json")
	if err != nil || gotRel != wantReal {
		t.Fatalf("ConfineExistingFile relative = (%q, %v), want (%q, nil)", gotRel, err, wantReal)
	}
	gotAbs, err := ConfineExistingFile(repo, target)
	if err != nil || gotAbs != wantReal {
		t.Fatalf("ConfineExistingFile abs = (%q, %v), want (%q, nil)", gotAbs, err, wantReal)
	}

	// Reject empty, ".", "..", external abs path, rooted slash, missing, directory.
	badRefs := []string{
		"",
		"   ",
		".",
		"../secret.txt",
		"sub/../../secret.txt",
		outFile,
		"/etc/passwd",
		sub,
	}
	if runtime.GOOS == "windows" {
		badRefs = append(badRefs, `C:relative.txt`, `\Windows\win.ini`)
	}
	for _, ref := range badRefs {
		if got, err := ConfineExistingFile(repo, ref); err == nil {
			t.Fatalf("expected rejection for %q, got %q", ref, got)
		}
	}

	// Missing file preserves os.ErrNotExist.
	if _, err := ConfineExistingFile(repo, "sub/missing.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist for missing file, got %v", err)
	}

	// Reject symlink leaf file.
	symLeaf := filepath.Join(sub, "link.json")
	mustSymlinkOrSkip(t, outFile, symLeaf)
	if _, err := ConfineExistingFile(repo, "sub/link.json"); err == nil {
		t.Fatalf("expected error for symlinked leaf file")
	}

	// Reject symlinked parent directory.
	symDir := filepath.Join(repo, "linked-dir")
	mustSymlinkOrSkip(t, outside, symDir)
	if _, err := ConfineExistingFile(repo, "linked-dir/secret.txt"); err == nil {
		t.Fatalf("expected error for symlinked parent directory")
	}
}

func TestConfineOutputFile(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	rootReal, _ := filepath.EvalSymlinks(repo)

	existingDir := filepath.Join(repo, "existing")
	if err := os.MkdirAll(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existingFile := filepath.Join(existingDir, "proof.json")
	if err := os.WriteFile(existingFile, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(outside, "out.json")
	if err := os.WriteFile(outFile, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Non-existent nested leaf succeeds.
	gotNew, err := ConfineOutputFile(repo, ".slophound/nested/proof.json")
	if err != nil {
		t.Fatalf("ConfineOutputFile non-existent leaf failed: %v", err)
	}
	wantNew := filepath.Join(rootReal, ".slophound", "nested", "proof.json")
	if gotNew != wantNew {
		t.Fatalf("got %q, want %q", gotNew, wantNew)
	}

	// Existing regular file succeeds.
	if gotEx, err := ConfineOutputFile(repo, existingFile); err != nil || gotEx != filepath.Join(rootReal, "existing", "proof.json") {
		t.Fatalf("ConfineOutputFile existing file = (%q, %v)", gotEx, err)
	}

	// Reject empty, ".", "..", external abs path, directory leaf, non-dir parent.
	badOuts := []string{
		"",
		"  ",
		".",
		"../out.json",
		"existing/../../out.json",
		filepath.Join(outside, "out.json"),
		"/tmp/out.json",
		"existing",
		"existing/proof.json/child.json",
	}
	if runtime.GOOS == "windows" {
		badOuts = append(badOuts, `C:drive-rel.json`, `\root-rel.json`)
	}
	for _, out := range badOuts {
		if got, err := ConfineOutputFile(repo, out); err == nil {
			t.Fatalf("expected rejection for %q, got %q", out, got)
		}
	}

	// Reject symlinked parent and existing symlink leaf.
	symParent := filepath.Join(repo, "symdir")
	mustSymlinkOrSkip(t, outside, symParent)
	if _, err := ConfineOutputFile(repo, "symdir/new.json"); err == nil {
		t.Fatalf("expected error for symlinked parent dir")
	}
	symLeaf := filepath.Join(existingDir, "symleaf.json")
	mustSymlinkOrSkip(t, outFile, symLeaf)
	if _, err := ConfineOutputFile(repo, "existing/symleaf.json"); err == nil {
		t.Fatalf("expected error for existing symlink leaf")
	}
}

func TestConfineJoinedFile(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()

	// createParent=false returns path without creating missing parent.
	p, err := ConfineJoinedFile(repo, []string{".slophound", "logs"}, "run.log", false)
	if err != nil {
		t.Fatalf("ConfineJoinedFile createParent=false failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Dir(p)); !os.IsNotExist(statErr) {
		t.Fatalf("expected parent dir not to exist yet")
	}

	// createParent=true creates parent dir.
	p2, err := ConfineJoinedFile(repo, []string{".slophound", "logs"}, "run.log", true)
	if err != nil {
		t.Fatalf("ConfineJoinedFile createParent=true failed: %v", err)
	}
	if info, statErr := os.Stat(filepath.Dir(p2)); statErr != nil || !info.IsDir() {
		t.Fatalf("expected parent dir created, got %v", statErr)
	}

	// Reject bad leaf names, trailing traversal after missing segments, and directory leaf.
	for _, leaf := range []string{"", "   ", ".", "..", "a/b", "a..b"} {
		if _, err := ConfineJoinedFile(repo, []string{".slophound", "logs"}, leaf, false); err == nil {
			t.Fatalf("expected error for bad leaf %q", leaf)
		}
	}
	if _, err := ConfineJoinedFile(repo, []string{"missing", "..", "..", "outside"}, "secret.txt", false); err == nil {
		t.Fatalf("expected error for traversal segments after missing segment")
	}
	dirLeaf := filepath.Join(repo, ".slophound", "logs", "subdir")
	if err := os.MkdirAll(dirLeaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfineJoinedFile(repo, []string{".slophound", "logs"}, "subdir", false); err == nil {
		t.Fatalf("expected error when leaf is a directory")
	}

	// Reject symlink leaf.
	outFile := filepath.Join(outside, "target.log")
	_ = os.WriteFile(outFile, []byte("x"), 0o644)
	symLeaf := filepath.Join(repo, ".slophound", "logs", "sym.log")
	mustSymlinkOrSkip(t, outFile, symLeaf)
	if _, err := ConfineJoinedFile(repo, []string{".slophound", "logs"}, "sym.log", false); err == nil {
		t.Fatalf("expected error for symlink leaf")
	}
}
