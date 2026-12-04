package webui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/board"
)

// DefaultPort is the default loopback HTTP port for `slophound ui`.
const DefaultPort = 7400

// CSPHeader is the strict Content-Security-Policy applied to all dashboard responses.
const CSPHeader = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'"

//go:embed assets/*
var embeddedAssets embed.FS

// ServerConfig configures the read-only local dashboard HTTP server.
type ServerConfig struct {
	RepoDir string
	Runner  board.Runner
	Now     func() time.Time
	Port    int
}

type appServer struct {
	repoDir  string
	runner   board.Runner
	now      func() time.Time
	assetsFS fs.FS
}

// NewHandler constructs the read-only HTTP handler with strict security headers and GET/HEAD enforcement.
func NewHandler(cfg ServerConfig) http.Handler {
	repoDir := strings.TrimSpace(cfg.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	runner := cfg.Runner
	if runner == nil {
		runner = board.ExecRunner{}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		sub = embeddedAssets
	}
	s := &appServer{
		repoDir:  repoDir,
		runner:   runner,
		now:      nowFn,
		assetsFS: sub,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/index.html", s.handleIndex)
	mux.HandleFunc("/assets/style.css", s.handleAsset("style.css", "text/css; charset=utf-8"))
	mux.HandleFunc("/assets/app.js", s.handleAsset("app.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/board", s.handleBoard)
	mux.HandleFunc("/api/reviews", s.handleReviews)
	mux.HandleFunc("/api/rules", s.handleRules)

	return withSecurityAndReadOnly(mux)
}

// ListenAndServe binds strictly to 127.0.0.1:<Port> and serves until ctx is cancelled.
func ListenAndServe(ctx context.Context, cfg ServerConfig, onReady func(baseURL string)) error {
	if cfg.Port < 0 || cfg.Port > 65535 {
		return fmt.Errorf("invalid port %d (expected 0-65535)", cfg.Port)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	defer ln.Close()

	baseURL := fmt.Sprintf("http://%s", ln.Addr().String())
	if onReady != nil {
		onReady(baseURL)
	}

	srv := &http.Server{
		Handler:           NewHandler(cfg),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if sErr := srv.Serve(ln); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
			errCh <- sErr
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return <-errCh
	case sErr := <-errCh:
		return sErr
	}
}

func withSecurityAndReadOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", CSPHeader)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed: read-only dashboard accepts GET and HEAD only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *appServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	s.serveEmbeddedFile(w, r, "index.html", "text/html; charset=utf-8")
}

func (s *appServer) handleAsset(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serveEmbeddedFile(w, r, name, contentType)
	}
}

func (s *appServer) serveEmbeddedFile(w http.ResponseWriter, r *http.Request, name, contentType string) {
	data, err := fs.ReadFile(s.assetsFS, name)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "asset not found")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, payload any) {
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to encode JSON response")
		return
	}
	data = append(data, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	payload := map[string]any{
		"error": msg,
	}
	data, _ := json.Marshal(payload)
	data = append(data, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
