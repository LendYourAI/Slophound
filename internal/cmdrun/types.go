package cmdrun

import "time"

const (
	// DefaultMaxTokens is the default token budget for `slophound run` failure digests.
	DefaultMaxTokens = 1200
	// LogsDirRel is the gitignored directory holding full raw command logs.
	LogsDirRel = ".slophound/logs"
)

// Options configures `slophound run` command execution and output compression.
type Options struct {
	RepoDir   string
	Command   []string
	MaxTokens int
	ProofOut  string
	ScrubEnv  bool
	Now       func() time.Time
}

// ProofOfExecution is the deterministic execution digest compatible with `slophound work`.
type ProofOfExecution struct {
	Command      string `json:"command"`
	ExitCode     int    `json:"exit_code"`
	StdoutSHA256 string `json:"stdout_sha256"`
	Summary      string `json:"summary"`
	DurationMS   int64  `json:"duration_ms"`
	LogPath      string `json:"log_path,omitempty"`
}

// Result contains the compressed digest, exact child exit code, log path, and execution proof.
type Result struct {
	ExitCode int              `json:"exit_code"`
	Digest   string           `json:"digest"`
	Summary  string           `json:"summary"`
	LogPath  string           `json:"log_path"`
	Proof    ProofOfExecution `json:"proof"`
}
