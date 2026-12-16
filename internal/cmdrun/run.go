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
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/LendYourAI/slophound/internal/contract"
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
	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	rootInfo, err := os.Lstat(repoDir)
	if err != nil {
		return Result{}, fmt.Errorf("stat repo dir %s: %w", repoDir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return Result{}, fmt.Errorf("invalid repo directory: %s", repoDir)
	}
	rootReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return Result{}, fmt.Errorf("resolve repo dir %s: %w", repoDir, err)
	}

	if opts.ProofOut != "" {
		if _, pErr := confineOutputFile(repoDir, rootReal, opts.ProofOut); pErr != nil {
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
	logRel, err := writeRunLog(repoDir, rootReal, nowFn().UTC(), redactedLog)
	if err != nil {
		return Result{}, err
	}

	digest, summary := Compress(opts.Command, string(rawCombined), exitCode, durationMS, logRel, maxTokens)
	stdoutRedacted := RedactSecrets(stdoutBuf.String())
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
		proofTarget, cErr := confineOutputFile(repoDir, rootReal, opts.ProofOut)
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

func writeRunLog(repoDir, rootReal string, ts time.Time, content string) (string, error) {
	logsDir, err := ensureConfinedLogsDir(repoDir, rootReal)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%d.log", ts.Format("20060102T150405.000000Z"), os.Getpid())
	rel := LogsDirRel + "/" + name
	target := filepath.Join(logsDir, name)
	if info, lErr := os.Lstat(target); lErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink log target: %s", rel)
	}
	if !strings.HasSuffix(content, "\n") && content != "" {
		content += "\n"
	}
	if err := contract.WriteFileAtomic(target, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}
	return rel, nil
}

func ensureConfinedLogsDir(repoDir, rootReal string) (string, error) {
	cur := repoDir
	for _, seg := range []string{".slophound", "logs"} {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if mkErr := os.MkdirAll(cur, 0o755); mkErr != nil {
				return "", fmt.Errorf("create %s: %w", cur, mkErr)
			}
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return "", fmt.Errorf("stat %s: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("refusing invalid directory component: %s", cur)
		}
		curReal, eErr := filepath.EvalSymlinks(cur)
		if eErr != nil || !isWithinRoot(rootReal, curReal) {
			return "", fmt.Errorf("%s resolves outside repository root", cur)
		}
	}
	return cur, nil
}

func confineOutputFile(repoDir, rootReal, outPath string) (string, error) {
	trimmed := strings.TrimSpace(outPath)
	if trimmed == "" {
		return "", fmt.Errorf("proof-out path must not be empty")
	}
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("proof-out %q must not contain '..' traversal", outPath)
		}
	}
	var rel string
	if filepath.IsAbs(trimmed) {
		r, err := filepath.Rel(rootReal, filepath.Clean(trimmed))
		if err != nil || !isSubRel(r) {
			return "", fmt.Errorf("proof-out %q resolves outside repository root", outPath)
		}
		rel = r
	} else {
		if filepath.VolumeName(trimmed) != "" {
			return "", fmt.Errorf("proof-out %q resolves outside repository root", outPath)
		}
		c := filepath.Clean(trimmed)
		if !isSubRel(c) {
			return "", fmt.Errorf("proof-out %q resolves outside repository root", outPath)
		}
		rel = c
	}

	cur := rootReal
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("proof-out %q has invalid segment", outPath)
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("stat proof-out %q: %w", outPath, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("proof-out %q traverses or targets a symlink", outPath)
		}
		if i == len(parts)-1 && info.IsDir() {
			return "", fmt.Errorf("proof-out %q is a directory", outPath)
		}
	}
	return filepath.Join(rootReal, rel), nil
}

func isWithinRoot(rootReal, candidateReal string) bool {
	ca := filepath.Clean(rootReal)
	cb := filepath.Clean(candidateReal)
	if runtime.GOOS == "windows" && strings.EqualFold(ca, cb) {
		return true
	}
	if ca == cb {
		return true
	}
	rel, err := filepath.Rel(ca, cb)
	return err == nil && isSubRel(rel)
}

func isSubRel(rel string) bool {
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}
