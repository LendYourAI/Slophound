package cli

import (
	"fmt"
	"strings"

	"github.com/LendYourAI/slophound/internal/ctxcompile"
)

func (a *App) runContextCompile(repoDir, taskRef, format string, paths []string, maxTokens int) int {
	if format == "" || format == "text" {
		format = "markdown"
	}
	if format != "markdown" && format != "json" {
		fmt.Fprintf(a.Stderr, "slophound context: invalid --format %q for compiled context (expected markdown or json)\n", format)
		return 2
	}

	compiled, err := ctxcompile.Compile(ctxcompile.CompileOptions{
		RepoDir:   repoDir,
		Paths:     paths,
		TaskRef:   taskRef,
		MaxTokens: maxTokens,
		Runner:    a.Runner,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "slophound context: %v\n", err)
		return 2
	}

	if format == "json" {
		data, jErr := ctxcompile.RenderJSON(compiled)
		if jErr != nil {
			fmt.Fprintf(a.Stderr, "slophound context: %v\n", jErr)
			return 2
		}
		_, _ = a.Stdout.Write(data)
		return 0
	}

	fmt.Fprint(a.Stdout, ctxcompile.RenderMarkdown(compiled))
	return 0
}

func splitCSVFlags(val string) []string {
	var out []string
	for _, part := range strings.Split(val, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}
