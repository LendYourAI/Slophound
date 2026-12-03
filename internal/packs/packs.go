package packs

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/slop"
)

// Finding represents a single language-pack guardrail violation.
type Finding struct {
	RuleID   string
	Severity string
	Path     string
	Line     int
	Message  string
}

// CheckInput supplies repository context and parsed git diff lines to a Pack.
type CheckInput struct {
	RepoDir        string
	Diff           *gitdiff.DiffResult
	RequireSHAPins bool
}

// Pack defines a language or stack guardrail analyzer.
type Pack interface {
	Name() string
	Detect(repoDir string) bool
	Check(ctx CheckInput) []Finding
}

// ErrorPack is an optional Pack extension for packs that validate configuration
// or exception files and surface runtime/configuration errors (CLI exit code 2).
type ErrorPack interface {
	Pack
	CheckWithError(ctx CheckInput) ([]Finding, error)
}

// Registry stores registered packs and optional aliases (such as golang -> go).
type Registry struct {
	packs   map[string]Pack
	aliases map[string]string
}

// NewRegistry builds a Registry populated with the provided packs.
func NewRegistry(items ...Pack) *Registry {
	r := &Registry{
		packs:   make(map[string]Pack, len(items)),
		aliases: make(map[string]string),
	}
	for _, p := range items {
		r.Register(p)
	}
	return r
}

// Register adds or replaces a pack keyed by its canonical lowercase Name().
func (r *Registry) Register(p Pack) {
	if p == nil {
		return
	}
	key := strings.ToLower(strings.TrimSpace(p.Name()))
	if key == "" {
		return
	}
	r.packs[key] = p
}

// RegisterAlias maps an alternate pack name to a canonical registered pack name.
func (r *Registry) RegisterAlias(alias, target string) {
	a := strings.ToLower(strings.TrimSpace(alias))
	t := strings.ToLower(strings.TrimSpace(target))
	if a != "" && t != "" {
		r.aliases[a] = t
	}
}

// Lookup returns a pack by canonical name or alias.
func (r *Registry) Lookup(name string) (Pack, bool) {
	if r == nil {
		return nil, false
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if p, ok := r.packs[key]; ok {
		return p, true
	}
	if canonical, ok := r.aliases[key]; ok {
		p, exists := r.packs[canonical]
		return p, exists
	}
	return nil, false
}

// Detect returns all registered packs whose Detect(repoDir) returns true, sorted by Name().
func (r *Registry) Detect(repoDir string) []Pack {
	if r == nil {
		return nil
	}
	var out []Pack
	for _, name := range r.Names() {
		p := r.packs[name]
		if p.Detect(repoDir) {
			out = append(out, p)
		}
	}
	return out
}

// Names returns sorted canonical pack names in the registry.
func (r *Registry) Names() []string {
	if r == nil {
		return nil
	}
	names := make([]string, 0, len(r.packs))
	for k := range r.packs {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// FileExists reports whether repoDir/rel exists as a regular non-directory file.
func FileExists(repoDir, rel string) bool {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	info, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(rel)))
	return err == nil && !info.IsDir()
}

// NormalizePath cleans slash separators and leading ./ from a repo-relative path.
func NormalizePath(p string) string {
	return strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "./")
}

// HasPathSegment reports whether norm contains seg as a path component.
func HasPathSegment(norm, seg string) bool {
	for _, part := range strings.Split(norm, "/") {
		if part == seg {
			return true
		}
	}
	return false
}

// IsTestdata reports whether norm resides under a testdata directory.
func IsTestdata(norm string) bool {
	return HasPathSegment(norm, "testdata")
}

// IsSuppressed checks whether ctx.Diff.AddedLines[idx] is suppressed for ruleID
// via an inline `slophound-ignore: <RULE_ID> <reason>` directive.
func IsSuppressed(ctx CheckInput, idx int, ruleID string) bool {
	if ctx.Diff == nil {
		return false
	}
	return slop.IsSuppressedWithRepo(ctx.RepoDir, ctx.Diff.AddedLines, idx, ruleID)
}
