package phpvanilla

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ExceptionEntry represents a single approved suppression in guardrails.exceptions.
type ExceptionEntry struct {
	Path   string
	Start  int
	End    int
	Check  string
	Ref    string
	Reason string
}

// ExceptionRegistry stores parsed exception entries and suppresses matching findings.
type ExceptionRegistry struct {
	entries []ExceptionEntry
}

var exceptionLineRe = regexp.MustCompile(`^([^\s:]+):(\d+)-(\d+)\s+([a-z0-9-]+)\s+(#[A-Za-z0-9_.-]+):\s+(.+)$`)

// LoadExceptions reads explicitPath (if non-empty) or <repoDir>/guardrails.exceptions (if present).
func LoadExceptions(repoDir, explicitPath string) (*ExceptionRegistry, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}

	var targetAbs string
	if strings.TrimSpace(explicitPath) != "" {
		resolved, err := confineRepoFile(repoDir, explicitPath)
		if err != nil {
			return nil, fmt.Errorf("guardrails.exceptions (%s): %w", explicitPath, err)
		}
		targetAbs = resolved
	} else {
		candidate := filepath.Join(repoDir, "guardrails.exceptions")
		if info, err := os.Lstat(candidate); err == nil && !info.IsDir() {
			resolved, err := confineRepoFile(repoDir, "guardrails.exceptions")
			if err != nil {
				return nil, fmt.Errorf("guardrails.exceptions: %w", err)
			}
			targetAbs = resolved
		}
	}

	if targetAbs == "" {
		return &ExceptionRegistry{}, nil
	}

	raw, err := os.ReadFile(targetAbs)
	if err != nil {
		return nil, fmt.Errorf("unable to read guardrails.exceptions %s: %w", targetAbs, err)
	}

	return ParseExceptions(string(raw), targetAbs)
}

// ParseExceptions parses guardrails.exceptions text and rejects malformed lines.
func ParseExceptions(content, sourceName string) (*ExceptionRegistry, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	var entries []ExceptionEntry
	for idx, rawLine := range lines {
		lineNo := idx + 1
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		m := exceptionLineRe.FindStringSubmatch(trimmed)
		if m == nil {
			return nil, fmt.Errorf(
				"invalid guardrails.exceptions line %d in %s: expected '<path>:<start>-<end> <check> #<ref>: <reason>'",
				lineNo,
				sourceName,
			)
		}

		start, err1 := strconv.Atoi(m[2])
		end, err2 := strconv.Atoi(m[3])
		if err1 != nil || err2 != nil || start < 1 || end < start {
			return nil, fmt.Errorf(
				"invalid line range on guardrails.exceptions line %d in %s: %s-%s",
				lineNo,
				sourceName,
				m[2],
				m[3],
			)
		}

		entries = append(entries, ExceptionEntry{
			Path:   normalizeRelPath(m[1]),
			Start:  start,
			End:    end,
			Check:  m[4],
			Ref:    m[5],
			Reason: strings.TrimSpace(m[6]),
		})
	}

	return &ExceptionRegistry{entries: entries}, nil
}

// IsSuppressed reports whether a finding matches an entry in guardrails.exceptions.
func (r *ExceptionRegistry) IsSuppressed(path, check string, line int) bool {
	if r == nil || len(r.entries) == 0 {
		return false
	}
	vPath := normalizeRelPath(path)
	for _, entry := range r.entries {
		if entry.Path == vPath && entry.Check == check && line >= entry.Start && line <= entry.End {
			return true
		}
	}
	return false
}

func normalizeRelPath(p string) string {
	norm := strings.ReplaceAll(p, "\\", "/")
	for {
		trimmed := strings.TrimPrefix(norm, "./")
		trimmed = strings.TrimLeft(trimmed, "/")
		if trimmed == norm {
			return trimmed
		}
		norm = trimmed
	}
}
