package cmdrun

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/fspath"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	cp := make([]byte, l.buf.Len())
	copy(cp, l.buf.Bytes())
	return cp
}

// Run executes opts.Command, stores the secret-redacted raw log under .slophound/logs/,
// compresses the output within MaxTokens, and optionally writes ProofOfExecution JSON.
func Run(opts Options) (Result, error) {
	if len(opts.Command) == 0 || strings.TrimSpace(opts.Command[0]) == "" {
		return Result{}, fmt.Errorf("command is required")
	}
	repoDir, _, err := fspath.ConfineRoot(opts.RepoDir)
	if err != nil {
		return Result{}, err
	}
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	if opts.ProofOut != "" {
		if _, pErr := fspath.ConfineOutputFile(repoDir, opts.ProofOut); pErr != nil {
			return Result{}, pErr
		}
	}

	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmd.Dir = repoDir
	if opts.ScrubEnv {
		cmd.Env = ScrubEnviron(os.Environ())
	}

	var stdoutBuf bytes.Buffer
	var combined lockedBuffer
	cmd.Stdout = &multiWriter{a: &stdoutBuf, b: &combined}
	cmd.Stderr = &combined

	start := time.Now()
	runErr := cmd.Run()
	durationMS := time.Since(start).Milliseconds()

	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return Result{}, fmt.Errorf("execute %s: %w", opts.Command[0], runErr)
		}
	}

	rawCombined := combined.Bytes()
	redactedLog := RedactSecrets(StripANSI(string(rawCombined)))
	logRel, err := writeRunLog(repoDir, nowFn().UTC(), redactedLog)
	if err != nil {
		return Result{}, err
	}

	digest, summary := Compress(opts.Command, string(rawCombined), exitCode, durationMS, logRel, maxTokens)
	stdoutRedacted := RedactSecrets(StripANSI(stdoutBuf.String()))
	sum := sha256.Sum256([]byte(stdoutRedacted))
	proof := ProofOfExecution{
		Command:      strings.Join(opts.Command, " "),
		ExitCode:     exitCode,
		StdoutSHA256: hex.EncodeToString(sum[:]),
		Summary:      summary,
		DurationMS:   durationMS,
		LogPath:      logRel,
	}

	if opts.ProofOut != "" {
		proofTarget, cErr := fspath.ConfineOutputFile(repoDir, opts.ProofOut)
		if cErr != nil {
			return Result{}, cErr
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if eErr := enc.Encode(proof); eErr != nil {
			return Result{}, fmt.Errorf("encode proof_out: %w", eErr)
		}
		if wErr := contract.WriteFileAtomic(proofTarget, buf.Bytes(), 0o644); wErr != nil {
			return Result{}, fmt.Errorf("write proof_out: %w", wErr)
		}
	}

	return Result{
		ExitCode: exitCode,
		Digest:   digest,
		Summary:  summary,
		LogPath:  logRel,
		Proof:    proof,
	}, nil
}

type multiWriter struct {
	a *bytes.Buffer
	b *lockedBuffer
}

func (m *multiWriter) Write(p []byte) (int, error) {
	_, _ = m.a.Write(p)
	return m.b.Write(p)
}

func writeRunLog(repoDir string, ts time.Time, content string) (string, error) {
	name := fmt.Sprintf("%s-%d.log", ts.Format("20060102T150405.000000Z"), os.Getpid())
	rel := LogsDirRel + "/" + name
	target, err := fspath.ConfineJoinedFile(repoDir, []string{".slophound", "logs"}, name, true)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(content, "\n") && content != "" {
		content += "\n"
	}
	if err := contract.WriteFileAtomic(target, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}
	return rel, nil
}
