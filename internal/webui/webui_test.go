package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type mockRunner struct {
	ghOnline bool
	prList   string
	prView   string
}

func (m mockRunner) Run(dir string, _ []byte, name string, args ...string) ([]byte, []byte, error) {
	if name == "git" {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, out, err
		}
		return out, nil, nil
	}
	if name == "gh" {
		if !m.ghOnline {
			return nil, []byte("not logged in"), errors.New("exit 1")
		}
		if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
			return []byte("Logged in\n"), nil, nil
		}
		if len(args) >= 2 && args[0] == "repo" && args[1] == "view" {
			return []byte(`{"nameWithOwner":"LendYourAI/slophound"}`), nil, nil
		}
		if len(args) >= 2 && args[0] == "pr" && args[1] == "list" {
			return []byte(m.prList), nil, nil
		}
		if len(args) >= 2 && args[0] == "pr" && args[1] == "view" {
			return []byte(m.prView), nil, nil
		}
	}
	return nil, nil, errors.New("unsupported mock command")
}

func setupWebUIRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", repo}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "WebUI Test")
	runGit("config", "user.email", "webui@slophound.local")
	runGit("checkout", "-B", "main", "-q")

	write := func(rel, body string) {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rawSecret := "ghp_" + "SecretValueNotExposedInHealth1234"
	write(".slophound.json", `{"version":1,"max_files":15,"max_function_lines":120}`)
	write("go.mod", "module example.com/webui\n\ngo 1.21\n")
	write("pkg/service.go", "package pkg\n\nfunc Run() {\n\tpanic(\"bad\")\n}\n")
	write("pkg/leak.js", `const tok = "`+rawSecret+`";`+"\n")
	runGit("add", ".")
	runGit("commit", "-m", "init", "-q")

	// Add uncommitted dirty finding.
	write("pkg/dirty.js", "de"+"bugger;\n")

	// Add local board + worktree folder.
	write(".slophound/board.json", `{
  "version": 1,
  "repo": "local/demo",
  "next_id": 5,
  "items": [
    {"number": 1, "wave": 1, "title": "Ready slice", "status": "ready"},
    {"number": 2, "wave": 1, "title": "Active slice", "status": "in-progress", "assignee": "builder-a", "branch": "feat/2-active", "lease_expires_at": "2026-12-04T08:00:00Z"},
    {"number": 3, "wave": 2, "title": "Paused slice", "status": "paused-quota", "assignee": "builder-b", "paused_until": "2026-12-04T11:00:00Z"},
    {"number": 4, "wave": 2, "title": "Blocked slice", "status": "blocked", "depends_on": [1, 2]}
  ]
}`)
	if err := os.MkdirAll(filepath.Join(repo, ".slophound", "worktrees", "2-active"), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo, rawSecret
}

func assertSecurityHeaders(t *testing.T, h http.Header) {
	t.Helper()
	if got := h.Get("Content-Security-Policy"); got != CSPHeader {
		t.Fatalf("CSP = %q, want %q", got, CSPHeader)
	}
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := h.Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", got)
	}
}

func TestWebUIMethodEnforcementAndAssetHygiene(t *testing.T) {
	repo, _ := setupWebUIRepo(t)
	handler := NewHandler(ServerConfig{
		RepoDir: repo,
		Runner:  mockRunner{ghOnline: false},
	})

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/health status = %d, want 405", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Fatalf("%s Allow = %q, want 'GET, HEAD'", method, allow)
		}
		assertSecurityHeaders(t, rec.Header())
	}

	// HEAD succeeds cleanly without body.
	headReq := httptest.NewRequest(http.MethodHead, "/", nil)
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD / status=%d bodyLen=%d", headRec.Code, headRec.Body.Len())
	}
	assertSecurityHeaders(t, headRec.Header())

	// HTML checks: zero inline scripts/styles, zero on*= handlers, zero external URLs.
	htmlReq := httptest.NewRequest(http.MethodGet, "/", nil)
	htmlRec := httptest.NewRecorder()
	handler.ServeHTTP(htmlRec, htmlReq)
	if htmlRec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d", htmlRec.Code)
	}
	html := htmlRec.Body.String()
	if strings.Contains(html, "<style") || strings.Contains(html, "style=") || regexp.MustCompile(`(?i)\son[a-z]+\s*=`).MatchString(html) {
		t.Fatalf("index.html contains inline style or event handler attribute")
	}
	if regexp.MustCompile(`(?i)<script(?:\s[^>]*)?>\s*[^<\s]`).MatchString(html) {
		t.Fatalf("index.html contains inline script content")
	}
	if strings.Contains(html, "http://") || strings.Contains(html, "https://") {
		t.Fatalf("index.html must not reference external URLs")
	}

	// CSS palette checks.
	cssRec := httptest.NewRecorder()
	handler.ServeHTTP(cssRec, httptest.NewRequest(http.MethodGet, "/assets/style.css", nil))
	if cssRec.Code != http.StatusOK {
		t.Fatalf("GET /assets/style.css status = %d", cssRec.Code)
	}
	css := cssRec.Body.String()
	for _, want := range []string{"#0C0B0A", "#EDE4D3", "#D4956A"} {
		if !strings.Contains(css, want) {
			t.Fatalf("style.css missing palette color %s", want)
		}
	}

	// JS hygiene checks.
	jsRec := httptest.NewRecorder()
	handler.ServeHTTP(jsRec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if jsRec.Code != http.StatusOK {
		t.Fatalf("GET /assets/app.js status = %d", jsRec.Code)
	}
	js := jsRec.Body.String()
	if strings.Contains(js, "innerHTML") || strings.Contains(js, "eval(") {
		t.Fatalf("app.js must not use innerHTML or eval")
	}
}

func TestWebUIAPIEndpointsOfflineAndOnline(t *testing.T) {
	repo, rawSecret := setupWebUIRepo(t)
	fixedNow := func() time.Time { return time.Date(2026, 12, 4, 6, 0, 0, 0, time.UTC) }

	offlineHandler := NewHandler(ServerConfig{
		RepoDir: repo,
		Runner:  mockRunner{ghOnline: false},
		Now:     fixedNow,
	})

	// 1. /api/health
	hRec := httptest.NewRecorder()
	offlineHandler.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if hRec.Code != http.StatusOK {
		t.Fatalf("/api/health status = %d: %s", hRec.Code, hRec.Body.String())
	}
	assertSecurityHeaders(t, hRec.Header())
	if strings.Contains(hRec.Body.String(), rawSecret) {
		t.Fatalf("/api/health leaked raw secret value")
	}
	var health HealthResponse
	if err := json.Unmarshal(hRec.Body.Bytes(), &health); err != nil {
		t.Fatalf("unmarshal /api/health: %v", err)
	}
	if health.Score >= 100 || health.Score < 0 || len(health.AuditFindings) == 0 {
		t.Fatalf("unexpected health response: %+v", health)
	}
	if health.AuditFindings[0].GoodExample == "" || health.AuditFindings[0].BadExample == "" {
		t.Fatalf("expected enriched Bad/Good examples on finding: %+v", health.AuditFindings[0])
	}
	if health.Dirty.FindingCount == 0 {
		t.Fatalf("expected dirty finding for pkg/dirty.js, got %+v", health.Dirty)
	}

	// 2. /api/board (local fallback offline + worktrees)
	bRec := httptest.NewRecorder()
	offlineHandler.ServeHTTP(bRec, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	if bRec.Code != http.StatusOK {
		t.Fatalf("/api/board status = %d: %s", bRec.Code, bRec.Body.String())
	}
	var boardResp BoardResponse
	if err := json.Unmarshal(bRec.Body.Bytes(), &boardResp); err != nil {
		t.Fatalf("unmarshal /api/board: %v", err)
	}
	if boardResp.Mode != "local" || boardResp.Counts.Ready != 1 || boardResp.Counts.InProgress != 1 || boardResp.Counts.PausedQuota != 1 || boardResp.Counts.Blocked != 1 {
		t.Fatalf("unexpected board response: %+v", boardResp)
	}
	if len(boardResp.Worktrees) == 0 {
		t.Fatalf("expected discovered worktrees in /api/board")
	}

	// 3. /api/reviews offline gracefully returns empty
	rRec := httptest.NewRecorder()
	offlineHandler.ServeHTTP(rRec, httptest.NewRequest(http.MethodGet, "/api/reviews", nil))
	if rRec.Code != http.StatusOK {
		t.Fatalf("/api/reviews offline status = %d", rRec.Code)
	}
	var revOff ReviewsResponse
	if err := json.Unmarshal(rRec.Body.Bytes(), &revOff); err != nil {
		t.Fatalf("unmarshal /api/reviews offline: %v", err)
	}
	if revOff.Online || len(revOff.PullRequests) != 0 {
		t.Fatalf("unexpected offline reviews: %+v", revOff)
	}

	// 4. /api/reviews online with mock gh
	onlineHandler := NewHandler(ServerConfig{
		RepoDir: repo,
		Now:     fixedNow,
		Runner: mockRunner{
			ghOnline: true,
			prList:   `[{"number":12,"title":"feat: test","author":{"login":"alice"},"headRefName":"feat/12-test","headRefOid":"abcdef1234567","labels":[{"name":"status:needs-review"}],"isDraft":false,"url":"https://github.com/LendYourAI/slophound/pull/12"}]`,
			prView:   `{"number":12,"url":"https://github.com/LendYourAI/slophound/pull/12","headRefOid":"abcdef1234567","labels":[{"name":"status:needs-review"}],"reviews":[{"author":{"login":"bob"},"state":"APPROVED","submittedAt":"2026-12-04T05:00:00Z","body":"## Independent AI PR Review\n**Checked Head:** ` + "`abcdef1`" + `\n**Verdict:** ` + "`APPROVE`" + `\n### Findings\n- None\n","commit":{"oid":"abcdef1234567"}}],"comments":[]}`,
		},
	})
	rOnRec := httptest.NewRecorder()
	onlineHandler.ServeHTTP(rOnRec, httptest.NewRequest(http.MethodGet, "/api/reviews", nil))
	if rOnRec.Code != http.StatusOK {
		t.Fatalf("/api/reviews online status = %d", rOnRec.Code)
	}
	var revOn ReviewsResponse
	if err := json.Unmarshal(rOnRec.Body.Bytes(), &revOn); err != nil {
		t.Fatalf("unmarshal /api/reviews online: %v", err)
	}
	if !revOn.Online || len(revOn.PullRequests) != 1 || revOn.PullRequests[0].GateStatus != "PASS" || revOn.PullRequests[0].Rounds != 1 {
		t.Fatalf("unexpected online reviews: %+v", revOn)
	}

	// 5. /api/rules
	ruRec := httptest.NewRecorder()
	offlineHandler.ServeHTTP(ruRec, httptest.NewRequest(http.MethodGet, "/api/rules?q=GO-PROD-PANIC", nil))
	if ruRec.Code != http.StatusOK {
		t.Fatalf("/api/rules status = %d", ruRec.Code)
	}
	var rulesResp RulesResponse
	if err := json.Unmarshal(ruRec.Body.Bytes(), &rulesResp); err != nil {
		t.Fatalf("unmarshal /api/rules: %v", err)
	}
	if rulesResp.Count != 1 || rulesResp.Rules[0].ID != "GO-PROD-PANIC" || rulesResp.Config.MaxFiles != 15 {
		t.Fatalf("unexpected /api/rules response: %+v", rulesResp)
	}
}

func TestWebUIListenAndServeLoopbackOnly(t *testing.T) {
	repo, _ := setupWebUIRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- ListenAndServe(ctx, ServerConfig{
			RepoDir: repo,
			Runner:  mockRunner{ghOnline: false},
			Port:    0,
		}, func(baseURL string) {
			addrCh <- baseURL
		})
	}()

	var baseURL string
	select {
	case baseURL = <-addrCh:
	case err := <-errCh:
		t.Fatalf("ListenAndServe failed early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for server ready")
	}

	if !strings.HasPrefix(baseURL, "http://127.0.0.1:") {
		t.Fatalf("server bound to non-loopback address %q", baseURL)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(baseURL + "/api/rules")
	if err != nil {
		t.Fatalf("GET /api/rules: %v", err)
	}
	defer res.Body.Close()
	assertSecurityHeaders(t, res.Header)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "GO-PROD-PANIC") {
		t.Fatalf("unexpected GET /api/rules response: status=%d body=%s", res.StatusCode, string(body))
	}

	postRes, err := client.Post(baseURL+"/api/health", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST /api/health: %v", err)
	}
	postRes.Body.Close()
	if postRes.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/health status = %d, want 405", postRes.StatusCode)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ListenAndServe shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for server shutdown")
	}
}
