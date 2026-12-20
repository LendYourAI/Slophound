package upgrade

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultHTTPClientHasNoFlatTimeout(t *testing.T) {
	c := newDefaultHTTPClient()
	if c.Timeout != 0 {
		t.Fatalf("newDefaultHTTPClient().Timeout = %s, want 0 (no flat total timeout)", c.Timeout)
	}
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport, got %T", c.Transport)
	}
	if tr.TLSHandshakeTimeout <= 0 || tr.ResponseHeaderTimeout <= 0 || tr.IdleConnTimeout <= 0 {
		t.Fatalf("expected positive transport timeouts, got tls=%s hdr=%s idle=%s",
			tr.TLSHandshakeTimeout, tr.ResponseHeaderTimeout, tr.IdleConnTimeout)
	}
}

func TestDownloadSucceedsAcrossSlowSteadyStreamExceedingStallTimeout(t *testing.T) {
	// Stream 6 chunks spaced 35ms apart (~210ms total) with a 120ms stall timeout.
	// A flat timeout of 120ms would fail; stall-based timeout must succeed.
	payload := []byte("chunk-0|chunk-1|chunk-2|chunk-3|chunk-4|chunk-5|")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		flusher, _ := w.(http.Flusher)
		for i := 0; i < len(payload); i += 8 {
			end := i + 8
			if end > len(payload) {
				end = len(payload)
			}
			_, _ = w.Write(payload[i:end])
			if flusher != nil {
				flusher.Flush()
			}
			if end < len(payload) {
				time.Sleep(35 * time.Millisecond)
			}
		}
	}))
	defer srv.Close()

	var prog bytes.Buffer
	got, err := httpGetWithProgress(srv.Client(), srv.URL, downloadOptions{
		limit:        1024,
		stallTimeout: 120 * time.Millisecond,
		progressOut:  &prog,
		label:        "slophound_test.tar.gz",
		forceTTY:     true,
	})
	if err != nil {
		t.Fatalf("slow steady download unexpectedly failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded bytes = %q, want %q", got, payload)
	}
	out := prog.String()
	if !strings.Contains(out, "Downloading slophound_test.tar.gz [") || !strings.Contains(out, "100%") || !strings.HasSuffix(out, "\n") {
		t.Fatalf("unexpected TTY progress output: %q", out)
	}
}

func TestDownloadFailsFastWhenConnectionStalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("partial"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	var prog bytes.Buffer
	start := time.Now()
	_, err := httpGetWithProgress(srv.Client(), srv.URL, downloadOptions{
		limit:        1024,
		stallTimeout: 80 * time.Millisecond,
		progressOut:  &prog,
		label:        "stalled.tar.gz",
		forceTTY:     true,
	})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "download stalled") {
		t.Fatalf("expected download stalled error, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("stall timeout took too long: %s", elapsed)
	}
	if !strings.HasSuffix(prog.String(), "\n") {
		t.Fatalf("expected aborted TTY progress bar to end with newline: %q", prog.String())
	}
}

func TestDownloadProgressNonTTYAndUnknownLength(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho slophound 0.7.0\n")
	archive := buildTestTarGz(t, []tarEntry{{name: "slophound", data: newBin}})
	checksums := fmt.Sprintf("%s  slophound_0.7.0_linux_amd64.tar.gz\n", sha256Hex(archive))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/LendYourAI/slophound/releases/download/v0.7.0/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		case "/LendYourAI/slophound/releases/download/v0.7.0/slophound_0.7.0_linux_amd64.tar.gz":
			// Force chunked transfer (unknown Content-Length) by flushing first.
			flusher, _ := w.(http.Flusher)
			mid := len(archive) / 2
			_, _ = w.Write(archive[:mid])
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = w.Write(archive[mid:])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	exePath := filepath.Join(dir, "slophound")
	if err := os.WriteFile(exePath, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Non-TTY stderr receives clean newline-delimited status lines without carriage returns.
	var stdout, stderr bytes.Buffer
	res, err := Run(Options{
		CurrentVersion:  "0.6.1-alpha",
		TargetVersion:   "v0.7.0",
		GOOS:            "linux",
		GOARCH:          "amd64",
		ExecPath:        exePath,
		HTTPClient:      srv.Client(),
		DownloadBaseURL: srv.URL,
		Stdout:          &stdout,
		Stderr:          &stderr,
	})
	if err != nil {
		t.Fatalf("upgrade with chunked stream failed: %v", err)
	}
	if !res.Updated {
		t.Fatalf("expected Updated=true")
	}
	errOut := stderr.String()
	if strings.Contains(errOut, "\r") {
		t.Fatalf("non-TTY stderr should not emit carriage returns: %q", errOut)
	}
	if !strings.Contains(errOut, "Downloading slophound_0.7.0_linux_amd64.tar.gz") ||
		!strings.Contains(errOut, "Downloaded slophound_0.7.0_linux_amd64.tar.gz") {
		t.Fatalf("unexpected non-TTY progress output: %q", errOut)
	}

	// ForceProgressTTY with unknown length renders indeterminate progress then Downloaded line.
	var ttyBuf bytes.Buffer
	got, err := httpGetWithProgress(srv.Client(), srv.URL+"/LendYourAI/slophound/releases/download/v0.7.0/slophound_0.7.0_linux_amd64.tar.gz", downloadOptions{
		limit:       maxBinaryBytes,
		progressOut: &ttyBuf,
		label:       "slophound_0.7.0_linux_amd64.tar.gz",
		forceTTY:    true,
	})
	if err != nil {
		t.Fatalf("chunked TTY download failed: %v", err)
	}
	if !bytes.Equal(got, archive) {
		t.Fatalf("archive mismatch")
	}
	if !strings.Contains(ttyBuf.String(), "<=>") || !strings.Contains(ttyBuf.String(), "Downloaded slophound_0.7.0_linux_amd64.tar.gz") {
		t.Fatalf("unexpected indeterminate TTY progress: %q", ttyBuf.String())
	}
}

func TestDownloadEnforcesByteLimit(t *testing.T) {
	body := bytes.Repeat([]byte("a"), 256)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chunked" {
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write(body[:128])
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = w.Write(body[128:])
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	for _, path := range []string{"/known", "/chunked"} {
		_, err := httpGetWithProgress(srv.Client(), srv.URL+path, downloadOptions{limit: 100})
		if err == nil || !strings.Contains(err.Error(), "exceeds 100 byte limit") {
			t.Fatalf("path %s: expected byte limit error, got %v", path, err)
		}
	}
}

func TestFormatProgressBarAndByteSize(t *testing.T) {
	if got := formatProgressBar(0, 100, 10); got != "----------" {
		t.Fatalf("0%% bar = %q", got)
	}
	if got := formatProgressBar(50, 100, 10); got != "====>-----" {
		t.Fatalf("50%% bar = %q", got)
	}
	if got := formatProgressBar(100, 100, 10); got != "==========" {
		t.Fatalf("100%% bar = %q", got)
	}
	if got := formatProgressBar(150, 100, 10); got != "==========" {
		t.Fatalf("overflow bar = %q", got)
	}
	if got := formatIndeterminateBar(0, 10); got != "<=>       " {
		t.Fatalf("indeterminate frame 0 = %q", got)
	}
	if got := formatByteSize(512); got != "512 B" {
		t.Fatalf("formatByteSize(512) = %q", got)
	}
	if got := formatByteSize(1536); got != "1.5 KiB" {
		t.Fatalf("formatByteSize(1536) = %q", got)
	}
	if got := formatByteSize(5 * 1024 * 1024); got != "5.0 MiB" {
		t.Fatalf("formatByteSize(5MiB) = %q", got)
	}
	if got := initialDownloadPrealloc(1<<30, 0); got != maxInitialDownloadAlloc {
		t.Fatalf("initialDownloadPrealloc(1GiB, 0) = %d, want %d", got, maxInitialDownloadAlloc)
	}
	if got := initialDownloadPrealloc(1024, 512); got != 512 {
		t.Fatalf("initialDownloadPrealloc(1024, 512) = %d, want 512", got)
	}
	if got := initialDownloadPrealloc(-1, 1024); got != 0 {
		t.Fatalf("initialDownloadPrealloc(-1, 1024) = %d, want 0", got)
	}

	// Verify unknown-length final TTY line pads to at least the widest prior frame.
	var buf bytes.Buffer
	pr := newProgressRenderer(&buf, "slophound_0.7.0_linux_amd64.tar.gz", -1, true)
	pr.renderTTY(1024*1024, false)
	pr.renderTTY(1024*1024, true)
	frames := strings.Split(strings.TrimPrefix(strings.TrimSuffix(buf.String(), "\n"), "\r"), "\r")
	if len(frames) != 2 {
		t.Fatalf("expected 2 TTY frames, got %d (%q)", len(frames), buf.String())
	}
	if len(frames[1]) < len(frames[0]) {
		t.Fatalf("final TTY frame shorter than prior frame (%d < %d): %q vs %q", len(frames[1]), len(frames[0]), frames[1], frames[0])
	}
}
