package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/upgrade"
)

func TestUpdateCommandDevAndReleaseSyncBehavior(t *testing.T) {
	// 1. Dev build skips binary download (zero HTTP calls) and syncs initialized repo.
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".slophound.json", `{"version":1}`)

	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	rc := app.runUpdateWithOptions([]string{"--repo-dir", repo}, upgrade.Options{
		CurrentVersion: "dev",
	})
	if rc != 0 {
		t.Fatalf("update dev rc=%d err=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "dev build; skipping binary download") {
		t.Fatalf("expected dev skip message, got:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".agents", ".slophound-manifest.json")); err != nil {
		t.Fatalf("expected slophound update to sync repo manifest: %v", err)
	}

	// 2. --no-sync skips sync even when .slophound.json exists.
	noSyncRepo := initCLIRepo(t)
	writeFileCLI(t, noSyncRepo, ".slophound.json", `{"version":1}`)
	out.Reset()
	errBuf.Reset()
	if rc := app.runUpdateWithOptions([]string{"--no-sync", "--repo-dir", noSyncRepo}, upgrade.Options{
		CurrentVersion: "dev",
	}); rc != 0 {
		t.Fatalf("update --no-sync rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(noSyncRepo, ".agents", ".slophound-manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("--no-sync should not write manifest")
	}

	// 3. Uninitialized repo skips sync cleanly.
	uninitRepo := initCLIRepo(t)
	out.Reset()
	errBuf.Reset()
	if rc := app.runUpdateWithOptions([]string{"--repo-dir", uninitRepo}, upgrade.Options{
		CurrentVersion: "dev",
	}); rc != 0 {
		t.Fatalf("update uninit rc=%d err=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "skipping repo sync") {
		t.Fatalf("expected skipping repo sync message, got:\n%s", out.String())
	}

	// 4. Release build already on latest skips archive download and syncs repo.
	downloads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/LendYourAI/slophound/releases/latest" {
			_, _ = w.Write([]byte(`{"tag_name":"v0.5.0-alpha"}`))
			return
		}
		downloads++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	manifestOnlyRepo := initCLIRepo(t)
	writeFileCLI(t, manifestOnlyRepo, ".agents/.slophound-manifest.json", `{"version":1,"slophound_version":"0.3.0"}`)
	out.Reset()
	errBuf.Reset()
	rc = app.runUpdateWithOptions([]string{"--repo-dir", manifestOnlyRepo}, upgrade.Options{
		CurrentVersion:  "0.5.0-alpha",
		ExecPath:        filepath.Join(t.TempDir(), "slophound"),
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if rc != 0 {
		t.Fatalf("update latest rc=%d err=%s", rc, errBuf.String())
	}
	if downloads != 0 {
		t.Fatalf("expected zero binary downloads when already on latest, got %d", downloads)
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("expected already up to date output:\n%s", out.String())
	}
	manBytes, err := os.ReadFile(filepath.Join(manifestOnlyRepo, ".agents", ".slophound-manifest.json"))
	if err != nil || !strings.Contains(string(manBytes), `"slophound_version": "0.5.0-alpha"`) {
		t.Fatalf("expected manifest synced to 0.5.0-alpha (err=%v):\n%s", err, string(manBytes))
	}

	// 5. --check skips sync even when initialized.
	checkRepo := initCLIRepo(t)
	writeFileCLI(t, checkRepo, ".slophound.json", `{"version":1}`)
	out.Reset()
	errBuf.Reset()
	rc = app.runUpdateWithOptions([]string{"--check", "--repo-dir", checkRepo}, upgrade.Options{
		CurrentVersion:  "0.5.0-alpha",
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if rc != 0 {
		t.Fatalf("update --check rc=%d err=%s", rc, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(checkRepo, ".agents", ".slophound-manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("--check should not sync repo")
	}
}

func TestCLIUninstallDryRunAndValidation(t *testing.T) {
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)

	if rc := app.Run([]string{"uninstall", "--bogus"}); rc != 2 {
		t.Fatalf("expected rc=2 on unknown flag, got %d", rc)
	}

	dummy := filepath.Join(t.TempDir(), "slophound")
	_ = os.WriteFile(dummy, []byte("x"), 0o755)
	out.Reset()
	errBuf.Reset()
	if rc := app.runUninstallWithOptions([]string{"--dry-run"}, upgrade.UninstallOptions{
		GOOS:     "linux",
		ExecPath: dummy,
	}); rc != 0 {
		t.Fatalf("uninstall --dry-run rc=%d err=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), dummy) {
		t.Fatalf("expected executable path in dry-run output:\n%s", out.String())
	}
	if _, err := os.Stat(dummy); err != nil {
		t.Fatalf("dry-run deleted dummy binary: %v", err)
	}
}

func buildCLITestTarGz(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	hdr := &tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(data)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpdateAndUpgradePrereleaseFlags(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho slophound 0.5.0-alpha\n")
	archive := buildCLITestTarGz(t, "slophound", newBin)
	sum := sha256.Sum256(archive)
	checksums := fmt.Sprintf("%s  slophound_0.5.0-alpha_linux_amd64.tar.gz\n", hex.EncodeToString(sum[:]))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/LendYourAI/slophound/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v0.4.1"}`))
		case "/repos/LendYourAI/slophound/releases":
			if r.URL.Query().Get("per_page") != "20" {
				t.Errorf("expected per_page=20, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[
				{"tag_name":"v0.6.0-draft","draft":true,"prerelease":true},
				{"tag_name":"v0.5.0-alpha","draft":false,"prerelease":true},
				{"tag_name":"v0.4.1","draft":false,"prerelease":false}
			]`))
		case "/LendYourAI/slophound/releases/download/v0.5.0-alpha/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		case "/LendYourAI/slophound/releases/download/v0.5.0-alpha/slophound_0.5.0-alpha_linux_amd64.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Default upgrade --check stays on stable v0.4.1.
	var out, errBuf bytes.Buffer
	app := NewApp(&out, &errBuf)
	rc := app.runUpgradeWithOptions([]string{"--check"}, upgrade.Options{
		CurrentVersion:  "0.4.1",
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if rc != 0 || !strings.Contains(out.String(), "up to date (latest 0.4.1)") {
		t.Fatalf("upgrade --check rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	// 2. upgrade --pre --check resolves v0.5.0-alpha (skipping draft).
	out.Reset()
	errBuf.Reset()
	rc = app.runUpgradeWithOptions([]string{"--pre", "--check"}, upgrade.Options{
		CurrentVersion:  "0.4.1",
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if rc != 0 || !strings.Contains(out.String(), "0.4.1 -> 0.5.0-alpha (v0.5.0-alpha)") {
		t.Fatalf("upgrade --pre --check rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	// 3. upgrade --prerelease upgrades binary to 0.5.0-alpha.
	exePath := filepath.Join(t.TempDir(), "slophound")
	if err := os.WriteFile(exePath, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	rc = app.runUpgradeWithOptions([]string{"--prerelease"}, upgrade.Options{
		CurrentVersion:  "0.4.1",
		GOOS:            "linux",
		GOARCH:          "amd64",
		ExecPath:        exePath,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if rc != 0 || !strings.Contains(out.String(), "Upgraded slophound 0.4.1 -> 0.5.0-alpha") {
		t.Fatalf("upgrade --prerelease rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	// 4. update --pre --check resolves v0.5.0-alpha without modifying repo.
	repo := initCLIRepo(t)
	writeFileCLI(t, repo, ".slophound.json", `{"version":1}`)
	out.Reset()
	errBuf.Reset()
	rc = app.runUpdateWithOptions([]string{"--pre", "--check", "--repo-dir", repo}, upgrade.Options{
		CurrentVersion:  "0.4.1",
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
	})
	if rc != 0 || !strings.Contains(out.String(), "0.4.1 -> 0.5.0-alpha") {
		t.Fatalf("update --pre --check rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".agents", ".slophound-manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("update --pre --check must not sync repo")
	}

	// 5. update --prerelease upgrades binary and invokes sync callback with updated=true.
	exePath2 := filepath.Join(t.TempDir(), "slophound")
	if err := os.WriteFile(exePath2, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	syncCalled := false
	syncUpdated := false
	out.Reset()
	errBuf.Reset()
	rc = app.runUpdateWithOptions([]string{"--prerelease", "--repo-dir", repo}, upgrade.Options{
		CurrentVersion:  "0.4.1",
		GOOS:            "linux",
		GOARCH:          "amd64",
		ExecPath:        exePath2,
		HTTPClient:      srv.Client(),
		APIBaseURL:      srv.URL,
		DownloadBaseURL: srv.URL,
		RunSync: func(dir string, updated bool, path string) int {
			syncCalled = true
			syncUpdated = updated
			return 0
		},
	})
	if rc != 0 || !syncCalled || !syncUpdated {
		t.Fatalf("update --prerelease rc=%d syncCalled=%v syncUpdated=%v out=%q err=%q", rc, syncCalled, syncUpdated, out.String(), errBuf.String())
	}
}
