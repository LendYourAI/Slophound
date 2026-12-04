package upgrade

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildTestTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, ent := range entries {
		hdr := &tar.Header{
			Name:     ent.name,
			Mode:     0o755,
			Size:     int64(len(ent.data)),
			Typeflag: ent.typeflag,
			Linkname: ent.linkname,
		}
		if hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar WriteHeader: %v", err)
		}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			if _, err := tw.Write(ent.data); err != nil {
				t.Fatalf("tar Write: %v", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

type tarEntry struct {
	name     string
	data     []byte
	typeflag byte
	linkname string
}

func buildTestZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, ent := range entries {
		hdr := &zip.FileHeader{
			Name:   ent.name,
			Method: zip.Deflate,
		}
		if ent.symlink {
			hdr.SetMode(os.ModeSymlink | 0o777)
		} else {
			hdr.SetMode(0o755)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("zip CreateHeader: %v", err)
		}
		if _, err := w.Write(ent.data); err != nil {
			t.Fatalf("zip Write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

type zipEntry struct {
	name    string
	data    []byte
	symlink bool
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestUpgradeCheckMode(t *testing.T) {
	archiveDownloads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/LendYourAI/slophound/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v0.4.0"}`))
		default:
			archiveDownloads++
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var out bytes.Buffer
	res, err := Run(Options{
		CurrentVersion:  "0.3.1",
		TargetVersion:   "latest",
		CheckOnly:       true,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
		Stdout:          &out,
	})
	if err != nil {
		t.Fatalf("CheckOnly failed: %v", err)
	}
	if res.UpToDate || res.Updated || res.TargetVersion != "0.4.0" {
		t.Fatalf("unexpected check result: %+v", res)
	}
	if !strings.Contains(out.String(), "upgrade available: 0.3.1 -> 0.4.0") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
	if archiveDownloads != 0 {
		t.Fatalf("CheckOnly must not download checksums/archives, got %d requests", archiveDownloads)
	}

	out.Reset()
	res, err = Run(Options{
		CurrentVersion:  "0.4.0",
		TargetVersion:   "latest",
		CheckOnly:       true,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
		Stdout:          &out,
	})
	if err != nil {
		t.Fatalf("CheckOnly up-to-date failed: %v", err)
	}
	if !res.UpToDate || res.Updated {
		t.Fatalf("expected UpToDate=true, Updated=false: %+v", res)
	}
}

func TestUpgradeTarGzAtomicSwapAndSync(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho slophound 0.4.0\n")
	archive := buildTestTarGz(t, []tarEntry{
		{name: "slophound", data: newBin},
		{name: "README.md", data: []byte("readme")},
	})
	checksums := fmt.Sprintf("%s  slophound_0.4.0_linux_amd64.tar.gz\n", sha256Hex(archive))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/LendYourAI/slophound/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v0.4.0"}`))
		case "/LendYourAI/slophound/releases/download/v0.4.0/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		case "/LendYourAI/slophound/releases/download/v0.4.0/slophound_0.4.0_linux_amd64.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	exePath := filepath.Join(dir, "slophound")
	if err := os.WriteFile(exePath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	syncCalled := false
	var syncRepo string
	var syncUpdated bool
	var out bytes.Buffer
	res, err := Run(Options{
		CurrentVersion:  "0.3.1",
		TargetVersion:   "latest",
		Sync:            true,
		RepoDir:         filepath.Join(dir, "repo"),
		GOOS:            "linux",
		GOARCH:          "amd64",
		ExecPath:        exePath,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
		Stdout:          &out,
		RunSync: func(repoDir string, updated bool, path string) int {
			syncCalled = true
			syncRepo = repoDir
			syncUpdated = updated
			return 0
		},
	})
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	if !res.Updated || res.TargetVersion != "0.4.0" {
		t.Fatalf("unexpected upgrade result: %+v", res)
	}
	got, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newBin) {
		t.Fatalf("binary contents mismatch: got %q, want %q", got, newBin)
	}
	if !syncCalled || !syncUpdated || syncRepo != filepath.Join(dir, "repo") {
		t.Fatalf("sync callback not invoked as expected: called=%v updated=%v repo=%q", syncCalled, syncUpdated, syncRepo)
	}

	// Subsequent up-to-date run with --sync still triggers sync with updated=false.
	syncCalled = false
	res, err = Run(Options{
		CurrentVersion:  "0.4.0",
		TargetVersion:   "latest",
		Sync:            true,
		RepoDir:         dir,
		GOOS:            "linux",
		GOARCH:          "amd64",
		ExecPath:        exePath,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
		Stdout:          &out,
		RunSync: func(repoDir string, updated bool, path string) int {
			syncCalled = true
			syncUpdated = updated
			return 0
		},
	})
	if err != nil {
		t.Fatalf("up-to-date sync failed: %v", err)
	}
	if !res.UpToDate || res.Updated || !syncCalled || syncUpdated {
		t.Fatalf("expected UpToDate+sync(updated=false), got res=%+v called=%v updated=%v", res, syncCalled, syncUpdated)
	}
}

func TestUpgradeZipWindowsSwapAndOldCleanup(t *testing.T) {
	newExe := []byte("MZ-new-slophound-0.4.0")
	archive := buildTestZip(t, []zipEntry{
		{name: "slophound.exe", data: newExe},
		{name: "LICENSE", data: []byte("MIT")},
	})
	checksums := fmt.Sprintf("%s *slophound_0.4.0_windows_amd64.zip\n", sha256Hex(archive))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/LendYourAI/slophound/releases/download/v0.4.0/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		case "/LendYourAI/slophound/releases/download/v0.4.0/slophound_0.4.0_windows_amd64.zip":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	exePath := filepath.Join(dir, "slophound.exe")
	if err := os.WriteFile(exePath, []byte("MZ-old"), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Run(Options{
		CurrentVersion:  "0.3.1",
		TargetVersion:   "v0.4.0",
		GOOS:            "windows",
		GOARCH:          "amd64",
		ExecPath:        exePath,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("windows zip upgrade failed: %v", err)
	}
	if !res.Updated {
		t.Fatalf("expected Updated=true")
	}
	got, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newExe) {
		t.Fatalf("exe contents = %q, want %q", got, newExe)
	}

	// Verify CleanupOldBinary deletes leftover .old regular file.
	oldPath := exePath + ".old"
	if err := os.WriteFile(oldPath, []byte("stale-old"), 0o644); err != nil {
		t.Fatal(err)
	}
	CleanupOldBinary(exePath)
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed by CleanupOldBinary", oldPath)
	}

	// Verify CleanupOldBinary refuses to delete a symlinked .old target.
	if runtime.GOOS != "windows" {
		victim := filepath.Join(dir, "victim")
		if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, oldPath); err == nil {
			CleanupOldBinary(exePath)
			if _, err := os.Stat(victim); err != nil {
				t.Fatalf("CleanupOldBinary must not follow symlinked .old: %v", err)
			}
		}
	}
}

func TestUpgradeRejectsSHA256MismatchAndTraversal(t *testing.T) {
	validArchive := buildTestTarGz(t, []tarEntry{{name: "slophound", data: []byte("new")}})
	badSum := strings.Repeat("0", 64)

	srvBadSHA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/LendYourAI/slophound/releases/download/v0.4.0/checksums.txt":
			_, _ = fmt.Fprintf(w, "%s  slophound_0.4.0_linux_amd64.tar.gz\n", badSum)
		case "/LendYourAI/slophound/releases/download/v0.4.0/slophound_0.4.0_linux_amd64.tar.gz":
			_, _ = w.Write(validArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srvBadSHA.Close()

	dir := t.TempDir()
	exePath := filepath.Join(dir, "slophound")
	if err := os.WriteFile(exePath, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Run(Options{
		CurrentVersion:  "0.3.1",
		TargetVersion:   "0.4.0",
		GOOS:            "linux",
		GOARCH:          "amd64",
		ExecPath:        exePath,
		HTTPClient:      srvBadSHA.Client(),
		DownloadBaseURL: srvBadSHA.URL,
	})
	if err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("expected SHA256 mismatch error, got %v", err)
	}
	got, _ := os.ReadFile(exePath)
	if string(got) != "original" {
		t.Fatalf("binary modified despite SHA256 mismatch: %q", string(got))
	}

	// Test traversal and symlink rejection inside .tar.gz and .zip even with matching SHA256.
	evilTars := [][]tarEntry{
		{{name: "../evil", data: []byte("x")}, {name: "slophound", data: []byte("ok")}},
		{{name: "/abs/slophound", data: []byte("x")}},
		{{name: "slophound", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}},
	}
	for idx, entries := range evilTars {
		arch := buildTestTarGz(t, entries)
		if _, err := ExtractBinaryFromTarGz(arch, "slophound"); err == nil {
			t.Fatalf("evil tar case %d unexpectedly succeeded", idx)
		}
	}

	evilZips := [][]zipEntry{
		{{name: "../slophound.exe", data: []byte("x")}},
		{{name: `sub\slophound.exe`, data: []byte("x")}},
		{{name: "/slophound.exe", data: []byte("x")}},
		{{name: "slophound.exe", data: []byte("/etc/passwd"), symlink: true}},
	}
	for idx, entries := range evilZips {
		arch := buildTestZip(t, entries)
		if _, err := ExtractBinaryFromZip(arch, "slophound.exe"); err == nil {
			t.Fatalf("evil zip case %d unexpectedly succeeded", idx)
		}
	}

	// Invalid version specifiers rejected before network.
	for _, badVer := range []string{"../evil", "v0.4", "1.2.3/foo"} {
		if err := ValidateVersionSpec(badVer); err == nil {
			t.Fatalf("ValidateVersionSpec(%q) expected error", badVer)
		}
	}
}

func TestUpgradePrereleaseSelectionAndWindowsArm64(t *testing.T) {
	newExe := []byte("MZ-slophound-0.5.0-alpha-arm64")
	archive := buildTestZip(t, []zipEntry{
		{name: "slophound.exe", data: newExe},
		{name: "LICENSE", data: []byte("MIT")},
	})
	checksums := fmt.Sprintf("%s  slophound_0.5.0-alpha_windows_arm64.zip\n", sha256Hex(archive))

	releasesCalls := 0
	latestCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/LendYourAI/slophound/releases/latest":
			latestCalls++
			_, _ = w.Write([]byte(`{"tag_name":"v0.4.1"}`))
		case "/repos/LendYourAI/slophound/releases":
			releasesCalls++
			if r.URL.Query().Get("per_page") != "20" {
				t.Errorf("expected per_page=20, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[
				{"tag_name":"v0.6.0-draft","draft":true,"prerelease":true},
				{"tag_name":"v0.4.1","draft":false,"prerelease":false},
				{"tag_name":"v0.5.0-alpha","draft":false,"prerelease":true}
			]`))
		case "/LendYourAI/slophound/releases/download/v0.5.0-alpha/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		case "/LendYourAI/slophound/releases/download/v0.5.0-alpha/slophound_0.5.0-alpha_windows_arm64.zip":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Default IncludePrerelease=false stays on /releases/latest (v0.4.1).
	var out bytes.Buffer
	res, err := Run(Options{
		CurrentVersion:  "0.4.1",
		TargetVersion:   "latest",
		CheckOnly:       true,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
		Stdout:          &out,
	})
	if err != nil {
		t.Fatalf("stable check failed: %v", err)
	}
	if !res.UpToDate || res.TargetVersion != "0.4.1" || latestCalls != 1 || releasesCalls != 0 {
		t.Fatalf("expected stable v0.4.1 up-to-date, got res=%+v latest=%d releases=%d", res, latestCalls, releasesCalls)
	}

	// IncludePrerelease=true skips draft v0.6.0-draft and picks v0.5.0-alpha over v0.4.1,
	// downloading and swapping windows/arm64 binary.
	dir := t.TempDir()
	exePath := filepath.Join(dir, "slophound.exe")
	if err := os.WriteFile(exePath, []byte("MZ-old"), 0o755); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	res, err = Run(Options{
		CurrentVersion:    "0.4.1",
		TargetVersion:     "latest",
		IncludePrerelease: true,
		GOOS:              "windows",
		GOARCH:            "arm64",
		ExecPath:          exePath,
		HTTPClient:        srv.Client(),
		APIBaseURL:        srv.URL,
		DownloadBaseURL:   srv.URL,
		Stdout:            &out,
	})
	if err != nil {
		t.Fatalf("prerelease upgrade failed: %v", err)
	}
	if !res.Updated || res.TargetTag != "v0.5.0-alpha" || res.TargetVersion != "0.5.0-alpha" {
		t.Fatalf("unexpected prerelease upgrade result: %+v", res)
	}
	if releasesCalls != 1 {
		t.Fatalf("expected 1 /releases call, got %d", releasesCalls)
	}
	got, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newExe) {
		t.Fatalf("windows/arm64 exe mismatch: got %q, want %q", got, newExe)
	}
}
