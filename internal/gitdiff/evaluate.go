package gitdiff

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"strings"
)

// Evaluate checks diff entries, tracked paths, and change volume against cfg.
func Evaluate(res *DiffResult, cfg config.Config) []Violation {
	if res == nil {
		return nil
	}
	var violations []Violation

	seenNode := make(map[string]bool)
	if cfg.NoNodeEnabled() {
		for _, p := range res.TrackedPaths {
			if IsNodePath(p) && !seenNode[p] {
				seenNode[p] = true
				violations = append(violations, Violation{
					RuleID:  "no-node",
					Path:    p,
					Message: fmt.Sprintf("tracked Node/npm path forbidden: %s", p),
				})
			}
		}
	}

	for _, e := range res.Entries {
		if e.OldMode == "120000" || e.NewMode == "120000" {
			violations = append(violations, Violation{
				RuleID:  "git-symlink",
				Path:    e.Path,
				Message: fmt.Sprintf("mode 120000: git symlink forbidden: %s", e.Path),
			})
		}
		if e.OldMode == "160000" || e.NewMode == "160000" {
			violations = append(violations, Violation{
				RuleID:  "git-submodule",
				Path:    e.Path,
				Message: fmt.Sprintf("mode 160000: git submodule forbidden: %s", e.Path),
			})
		}

		if cfg.NoNodeEnabled() && !strings.HasPrefix(e.Status, "D") && IsNodePath(e.Path) && !seenNode[e.Path] {
			seenNode[e.Path] = true
			violations = append(violations, Violation{
				RuleID:  "no-node",
				Path:    e.Path,
				Message: fmt.Sprintf("Node/npm path forbidden: %s", e.Path),
			})
		}

		checkTargets := []struct {
			role string
			path string
		}{
			{role: "path", path: e.Path},
		}
		if e.PreviousPath != "" && e.PreviousPath != e.Path {
			checkTargets = append(checkTargets, struct {
				role string
				path string
			}{role: "previous_filename", path: e.PreviousPath})
		}

		for _, target := range checkTargets {
			p := target.path
			if hasTraversalOrAbs(p) {
				violations = append(violations, Violation{
					RuleID:  "path-safety",
					Path:    p,
					Message: fmt.Sprintf("invalid %s traversal or root anchor: %s", target.role, p),
				})
				continue
			}
			if pat, matched := matchesAny(p, cfg.ProtectedPaths); matched {
				violations = append(violations, Violation{
					RuleID:  "protected-path",
					Path:    p,
					Message: fmt.Sprintf("protected_paths (%s): %s %s requires protected-path approval", pat, target.role, p),
				})
				continue
			}
			if pat, matched := matchesAny(p, cfg.HeldPaths); matched {
				violations = append(violations, Violation{
					RuleID:  "held-path",
					Path:    p,
					Message: fmt.Sprintf("held_paths (%s): %s %s is held", pat, target.role, p),
				})
				continue
			}
			if _, matched := matchesAny(p, cfg.AllowedPaths); !matched {
				violations = append(violations, Violation{
					RuleID:  "allowed-path",
					Path:    p,
					Message: fmt.Sprintf("allowed_paths: %s %s is outside allowed_paths", target.role, p),
				})
			}
		}
	}

	if cfg.MaxFiles > 0 && len(res.Entries) > cfg.MaxFiles {
		violations = append(violations, Violation{
			RuleID:  "max-files",
			Message: fmt.Sprintf("%d changed files exceeds limit %d", len(res.Entries), cfg.MaxFiles),
		})
	}
	if cfg.MaxChangedLines > 0 && res.TotalChangedLines > cfg.MaxChangedLines {
		violations = append(violations, Violation{
			RuleID:  "max-changed-lines",
			Message: fmt.Sprintf("%d changed lines exceeds limit %d", res.TotalChangedLines, cfg.MaxChangedLines),
		})
	}

	return violations
}

// ParseRawDiff parses NUL-delimited output from `git diff --raw -M -C -z`.

// MatchGlob matches a repo-relative path against a Slophound glob pattern without regex compilation.
// Supported wildcards: **/, **, *, ?, and trailing /.
func MatchGlob(pattern, target string) bool {
	pat := strings.TrimPrefix(pattern, "./")
	if strings.HasSuffix(pat, "/") {
		pat += "**"
	}

	pn := len(pat)
	sn := len(target)
	// Memoize states: 0=unknown, 1=false, 2=true.
	memo := make([]uint8, (pn+1)*(sn+1))
	var match func(pi, si int) bool
	match = func(pi, si int) bool {
		idx := pi*(sn+1) + si
		if memo[idx] != 0 {
			return memo[idx] == 2
		}

		res := false
		switch {
		case pi == pn:
			res = si == sn
		case strings.HasPrefix(pat[pi:], "**/"):
			if match(pi+3, si) {
				res = true
			} else {
				for k := si; k < sn; k++ {
					if target[k] == '/' && k > si {
						if match(pi+3, k+1) {
							res = true
							break
						}
					}
				}
			}
		case strings.HasPrefix(pat[pi:], "**"):
			for k := si; k <= sn; k++ {
				if match(pi+2, k) {
					res = true
					break
				}
			}
		case pat[pi] == '*':
			for k := si; k <= sn; k++ {
				if match(pi+1, k) {
					res = true
					break
				}
				if k < sn && target[k] == '/' {
					break
				}
			}
		case pat[pi] == '?':
			if si < sn && target[si] != '/' {
				res = match(pi+1, si+1)
			}
		default:
			if si < sn && pat[pi] == target[si] {
				res = match(pi+1, si+1)
			}
		}

		if res {
			memo[idx] = 2
		} else {
			memo[idx] = 1
		}
		return res
	}

	return match(0, 0)
}

// IsNodePath reports whether path is a forbidden Node/npm manifest, lockfile, or node_modules entry.
func IsNodePath(p string) bool {
	norm := strings.ReplaceAll(p, "\\", "/")
	parts := strings.Split(norm, "/")
	base := parts[len(parts)-1]
	switch base {
	case "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock":
		return true
	}
	for _, seg := range parts {
		if seg == "node_modules" {
			return true
		}
	}
	return false
}

func matchesAny(path string, patterns []string) (string, bool) {
	for _, pat := range patterns {
		if MatchGlob(pat, path) {
			return pat, true
		}
	}
	return "", false
}

func hasTraversalOrAbs(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return true
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
