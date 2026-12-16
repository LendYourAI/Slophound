package gitdiff

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"strings"
)

// EvaluateOptions controls optional behavior in EvaluateWithOptions.
type EvaluateOptions struct {
	// SkipScopeVolume bypasses scope and volume checks (protected-path, held-path,
	// allowed-path, max-files, max-changed-lines, max-total-changed-lines) while
	// preserving all security invariants (git-symlink, git-submodule, path-safety, no-node).
	SkipScopeVolume bool
}

// Evaluate checks diff entries, tracked paths, and change volume against cfg.
func Evaluate(res *DiffResult, cfg config.Config) []Violation {
	return EvaluateWithOptions(res, cfg, EvaluateOptions{})
}

// EvaluateWithOptions checks diff entries, tracked paths, and change volume against cfg.
func EvaluateWithOptions(res *DiffResult, cfg config.Config, opts EvaluateOptions) []Violation {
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
			if opts.SkipScopeVolume {
				continue
			}
			if pat, protected := matchesProtectedPath(p, cfg); protected {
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

	if !opts.SkipScopeVolume {
		if cfg.MaxFiles > 0 && len(res.Entries) > cfg.MaxFiles {
			violations = append(violations, Violation{
				RuleID:  "max-files",
				Message: fmt.Sprintf("%d changed files exceeds limit %d", len(res.Entries), cfg.MaxFiles),
			})
		}

		bd := countVolumeLines(res, cfg)
		effectiveMaxChanged := cfg.MaxChangedLines
		if effectiveMaxChanged > 0 && bd.addedLogic > 0 && bd.uiAddedLogic*100 >= bd.addedLogic*70 {
			effectiveMaxChanged = cfg.UIMaxChangedLines
		}
		if effectiveMaxChanged > 0 && bd.addedLogic > effectiveMaxChanged {
			diffLabel := res.DiffSpec
			if diffLabel == "" {
				diffLabel = "none"
			}
			violations = append(violations, Violation{
				RuleID:  "max-changed-lines",
				Message: fmt.Sprintf("%d added logic lines exceeds limit %d (diff=%s; excluded: tests=%d, assets=%d, deletions=%d; set SLOPHOUND_BASE=<ref> or --base <ref> if stacked)", bd.addedLogic, effectiveMaxChanged, diffLabel, bd.excludedTests, bd.excludedAssets, bd.totalDeleted),
			})
		}
		if cfg.MaxTotalChangedLines > 0 && bd.totalChanged > cfg.MaxTotalChangedLines {
			violations = append(violations, Violation{
				RuleID:  "max-total-changed-lines",
				Message: fmt.Sprintf("%d total changed lines exceeds limit %d", bd.totalChanged, cfg.MaxTotalChangedLines),
			})
		}
	}

	return violations
}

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

func matchesProtectedPath(p string, cfg config.Config) (string, bool) {
	hasExplicitAllow := matchesExplicitNonGlobalAllowed(p, cfg.AllowedPaths)
	isImmutable := MatchGlob(".github/workflows/**", p) || MatchGlob(".slophound.json", p)

	for _, pat := range cfg.ProtectedPaths {
		if !MatchGlob(pat, p) {
			continue
		}
		if isImmutable || !isDefaultOverridableProtectedPattern(pat) || !hasExplicitAllow {
			return pat, true
		}
	}
	return "", false
}

func matchesExplicitNonGlobalAllowed(p string, allowed []string) bool {
	for _, pat := range allowed {
		if isGlobalWildcardPattern(pat) {
			continue
		}
		if MatchGlob(pat, p) {
			return true
		}
	}
	return false
}

func isGlobalWildcardPattern(pat string) bool {
	norm := strings.TrimSpace(pat)
	norm = strings.TrimPrefix(norm, "./")
	norm = strings.TrimSuffix(norm, "/")
	if norm == "" {
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "" {
			continue
		}
		if seg != "*" && seg != "**" {
			return false
		}
	}
	return true
}

func isDefaultOverridableProtectedPattern(pat string) bool {
	switch pat {
	case "guardrails.config.php", ".agents/**", ".claude/**", "bin/**", "lib/**", "packs/**":
		return true
	default:
		return false
	}
}

type volumeBreakdown struct {
	addedLogic     int
	uiAddedLogic   int
	excludedTests  int
	excludedAssets int
	totalDeleted   int
	totalChanged   int
}

type volumeExclusionKind uint8

const (
	volumeExcludeNone volumeExclusionKind = iota
	volumeExcludeTest
	volumeExcludeAsset
)

func countVolumeLines(res *DiffResult, cfg config.Config) volumeBreakdown {
	hasEntryNumstat := false
	entryTotal := 0
	entryDeleted := 0
	for _, e := range res.Entries {
		if e.Additions > 0 || e.Deletions > 0 {
			hasEntryNumstat = true
			entryTotal += e.Additions + e.Deletions
			entryDeleted += e.Deletions
		}
	}

	bd := volumeBreakdown{
		totalDeleted: res.TotalDeleted,
		totalChanged: res.TotalChangedLines,
	}
	if bd.totalChanged == 0 && hasEntryNumstat {
		bd.totalChanged = entryTotal
	}
	if bd.totalDeleted == 0 && hasEntryNumstat {
		bd.totalDeleted = entryDeleted
	}

	if !hasEntryNumstat {
		if res.TotalAdded > 0 {
			bd.addedLogic = res.TotalAdded
		} else if res.TotalDeleted == 0 && res.TotalChangedLines > 0 {
			bd.addedLogic = res.TotalChangedLines
		}
		return bd
	}

	for _, e := range res.Entries {
		if e.Additions <= 0 {
			continue
		}
		switch classifyVolumeExclusion(e.Path) {
		case volumeExcludeTest:
			bd.excludedTests += e.Additions
		case volumeExcludeAsset:
			bd.excludedAssets += e.Additions
		default:
			bd.addedLogic += e.Additions
			if isUIPath(e.Path, cfg.UIPaths) {
				bd.uiAddedLogic += e.Additions
			}
		}
	}
	return bd
}

func classifyVolumeExclusion(p string) volumeExclusionKind {
	norm := strings.ReplaceAll(p, "\\", "/")
	low := strings.ToLower(norm)
	if MatchGlob("tests/**", low) || MatchGlob("**/__tests__/**", low) {
		return volumeExcludeTest
	}
	if MatchGlob("**/*_test.go", low) || MatchGlob("**/*.test.*", low) || MatchGlob("**/*.spec.*", low) {
		return volumeExcludeTest
	}
	if MatchGlob("**/*.lock", low) || MatchGlob("**/*.snap", low) || MatchGlob("**/*.min.*", low) || MatchGlob("**/*.svg", low) {
		return volumeExcludeAsset
	}
	base := low
	if idx := strings.LastIndexByte(low, '/'); idx >= 0 {
		base = low[idx+1:]
	}
	switch base {
	case "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "cargo.lock":
		return volumeExcludeAsset
	}
	return volumeExcludeNone
}

func isUIPath(p string, uiPaths []string) bool {
	if _, matched := matchesAny(p, uiPaths); matched {
		return true
	}
	low := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	for _, ext := range []string{".css", ".scss", ".html", ".tsx", ".jsx", ".svelte", ".vue"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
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
