package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/LendYourAI/slophound/internal/webui"
)

func (a *App) printUIUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: slophound ui [options]

Start the read-only local web dashboard bound strictly to 127.0.0.1.

Options:
  --port <N>         Loopback TCP port (default 7400; 0 picks an ephemeral port)
  --no-open          Do not automatically open the browser
  --repo-dir <dir>   Target repository directory (default '.')
  -h, --help         Show ui usage
`)
}

func (a *App) runUI(args []string) int {
	port := webui.DefaultPort
	noOpen := false
	repoDir := "."

	requireVal := func(i int, flag string) (string, int, bool) {
		if i+1 >= len(args) {
			fmt.Fprintf(a.Stderr, "slophound ui: %s requires a value\n", flag)
			return "", i, false
		}
		return args[i+1], i + 1, true
	}

	parsePort := func(raw string) (int, bool) {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < 0 || n > 65535 {
			fmt.Fprintf(a.Stderr, "slophound ui: invalid --port %q (expected 0-65535)\n", raw)
			return 0, false
		}
		return n, true
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			a.printUIUsage(a.Stdout)
			return 0
		case arg == "--no-open":
			noOpen = true
		case arg == "--port":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			p, ok := parsePort(val)
			if !ok {
				return 2
			}
			port = p
			i = next
		case strings.HasPrefix(arg, "--port="):
			p, ok := parsePort(strings.TrimPrefix(arg, "--port="))
			if !ok {
				return 2
			}
			port = p
		case arg == "--repo-dir":
			val, next, ok := requireVal(i, arg)
			if !ok {
				return 2
			}
			repoDir = val
			i = next
		case strings.HasPrefix(arg, "--repo-dir="):
			repoDir = strings.TrimPrefix(arg, "--repo-dir=")
		default:
			fmt.Fprintf(a.Stderr, "slophound ui: unknown option: %s\n", arg)
			return 2
		}
	}

	resolvedDir := resolveCLIRepoDir(a.WorkDir, repoDir)
	info, err := os.Stat(resolvedDir)
	if err != nil || !info.IsDir() {
		fmt.Fprintf(a.Stderr, "slophound ui: invalid --repo-dir %q\n", repoDir)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = webui.ListenAndServe(ctx, webui.ServerConfig{
		RepoDir: resolvedDir,
		Runner:  a.Runner,
		Now:     a.Now,
		Port:    port,
	}, func(baseURL string) {
		fmt.Fprintf(a.Stdout, "slophound ui: listening on %s/ (read-only 127.0.0.1 loopback; Ctrl+C to stop)\n", baseURL)
		if !noOpen {
			openBrowserURL(baseURL + "/")
		}
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound ui: %v\n", err)
		return 2
	}
	return 0
}

func openBrowserURL(targetURL string) {
	if !strings.HasPrefix(targetURL, "http://127.0.0.1:") {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	case "darwin":
		cmd = exec.Command("open", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	_ = cmd.Start()
}
