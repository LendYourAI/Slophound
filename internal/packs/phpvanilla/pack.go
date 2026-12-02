package phpvanilla

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

// Pack implements all 21 php-vanilla architectural, SQL, migration, HTML, CSS, JS, and no-node checks.
type Pack struct{}

// New returns a new php-vanilla pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier.
func (p *Pack) Name() string {
	return "php-vanilla"
}

// Detect reports whether repoDir is a zero-framework php-vanilla project or explicitly enables php-vanilla.
func (p *Pack) Detect(repoDir string) bool {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}

	// Check explicit configuration in .slophound.json first.
	slopPath := filepath.Join(repoDir, ".slophound.json")
	if data, err := os.ReadFile(slopPath); err == nil {
		var raw struct {
			Packs      []string `json:"packs"`
			PHPVanilla *struct {
				Enabled *bool `json:"enabled"`
			} `json:"php_vanilla"`
		}
		if json.Unmarshal(data, &raw) == nil {
			if raw.PHPVanilla != nil && raw.PHPVanilla.Enabled != nil {
				return *raw.PHPVanilla.Enabled
			}
			for _, name := range raw.Packs {
				low := strings.ToLower(strings.TrimSpace(name))
				if low == "php-vanilla" || low == "phpvanilla" {
					return true
				}
			}
		}
	}

	if !packs.FileExists(repoDir, "composer.json") {
		return false
	}
	return packs.FileExists(repoDir, "guardrails.config.php") ||
		dirExists(filepath.Join(repoDir, "src", "Modules")) ||
		dirExists(filepath.Join(repoDir, "src", "Kernel"))
}

// Check runs all configured php-vanilla checks and returns findings (implementing packs.Pack).
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	findings, err := p.CheckWithError(ctx)
	if err != nil {
		return []packs.Finding{{
			RuleID:   "php-vanilla-config",
			Severity: "error",
			Message:  err.Error(),
		}}
	}
	return findings
}

// CheckWithError runs all configured php-vanilla checks and surfaces config/exceptions errors.
func (p *Pack) CheckWithError(ctx packs.CheckInput) ([]packs.Finding, error) {
	return Run(ctx.RepoDir, RunOptions{
		Diff: ctx.Diff,
	})
}

// RunOptions configures standalone or CLI-driven execution of php-vanilla checks.
type RunOptions struct {
	Diff           *gitdiff.DiffResult
	BaseRef        string
	HeadRef        string
	RangeSpec      string
	Staged         bool
	SelectedChecks []string
}

type checkFunc func(sc *repoScanner, cfg Config, opts RunOptions) []packs.Finding

var allChecks = []struct {
	id string
	fn checkFunc
}{
	{"strict-types", checkStrictTypes},
	{"final-class", checkFinalClass},
	{"banned-functions", checkBannedFunctions},
	{"loose-comparison", checkLooseComparison},
	{"superglobals", checkSuperglobals},
	{"env-access", checkEnvAccess},
	{"clock", checkClock},
	{"kernel-imports-module", checkKernelImportsModule},
	{"cross-module", checkCrossModule},
	{"domain-io", checkDomainIO},
	{"policy-first", checkPolicyFirst},
	{"sql-outside-data", checkSQLOutsideData},
	{"sql-interpolation", checkSQLInterpolation},
	{"select-star-offset", checkSelectStarOffset},
	{"migration-immutable", checkMigrationImmutable},
	{"migration-safety", checkMigrationSafety},
	{"raw-output", checkRawOutput},
	{"inline-script-style", checkInlineScriptStyle},
	{"js-sinks", checkJSSinks},
	{"no-node", checkNoNode},
	{"css-architecture", checkCSSArchitecture},
}

var knownCheckSet = func() map[string]bool {
	m := make(map[string]bool, len(allChecks))
	for _, c := range allChecks {
		m[c.id] = true
	}
	return m
}()

// IsKnownCheckID reports whether id matches one of the 21 php-vanilla check IDs.
func IsKnownCheckID(id string) bool {
	return knownCheckSet[id]
}

// Run executes php-vanilla checks against repoDir with configuration and exception filtering.
func Run(repoDir string, opts RunOptions) ([]packs.Finding, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}

	cfg, err := LoadConfig(repoDir)
	if err != nil {
		return nil, err
	}

	exceptions, err := LoadExceptions(repoDir, cfg.ExceptionsPath)
	if err != nil {
		return nil, err
	}

	selected := opts.SelectedChecks
	if len(selected) == 0 {
		selected = cfg.SelectedChecks
	}
	var selectedMap map[string]bool
	if len(selected) > 0 {
		selectedMap = make(map[string]bool, len(selected))
		for _, id := range selected {
			if !IsKnownCheckID(id) {
				return nil, &ConfigError{Message: "unknown php-vanilla check: " + id}
			}
			selectedMap[id] = true
		}
	}

	sc := newRepoScanner(repoDir)
	var findings []packs.Finding

	for _, chk := range allChecks {
		if selectedMap != nil && !selectedMap[chk.id] {
			continue
		}
		found := chk.fn(sc, cfg, opts)
		for _, f := range found {
			if f.Line <= 0 {
				f.Line = 1
			}
			f.Path = strings.ReplaceAll(f.Path, "\\", "/")
			if f.Severity == "" {
				f.Severity = "error"
			}
			if exceptions.IsSuppressed(f.Path, f.RuleID, f.Line) {
				continue
			}
			findings = append(findings, f)
		}
	}

	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.RuleID != b.RuleID {
			return a.RuleID < b.RuleID
		}
		return a.Message < b.Message
	})

	return findings, nil
}

// ConfigError represents a php-vanilla configuration or exception-registry error.
type ConfigError struct {
	Message string
}

func (e *ConfigError) Error() string {
	return e.Message
}

type repoScanner struct {
	repoDir    string
	repoReal   string
	fileCache  map[string]string
	tokenCache map[string][]Token
}

func newRepoScanner(repoDir string) *repoScanner {
	realRoot, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		realRoot = repoDir
	}
	return &repoScanner{
		repoDir:    repoDir,
		repoReal:   realRoot,
		fileCache:  make(map[string]string),
		tokenCache: make(map[string][]Token),
	}
}

var shebangPHPRe = regexp.MustCompile(`^#![^\n]*\bphp\b`)

func (s *repoScanner) findFiles(dirPrefixes []string, extensions []string, includeExtensionlessPHP bool) []string {
	extSet := make(map[string]bool, len(extensions))
	for _, e := range extensions {
		extSet[strings.ToLower(e)] = true
	}

	seen := make(map[string]bool)
	for _, prefix := range dirPrefixes {
		normPrefix := strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/")
		if normPrefix == "" {
			continue
		}
		absRoot := filepath.Join(s.repoDir, filepath.FromSlash(normPrefix))
		linfo, err := os.Lstat(absRoot)
		if err != nil || linfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !linfo.IsDir() {
			if s.matchesFile(absRoot, normPrefix, extSet, includeExtensionlessPHP) {
				seen[normPrefix] = true
			}
			continue
		}

		_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "vendor" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(s.repoDir, p)
			if err != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if s.matchesFile(p, relSlash, extSet, includeExtensionlessPHP) {
				seen[relSlash] = true
			}
			return nil
		})
	}

	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *repoScanner) matchesFile(absPath, relSlash string, extSet map[string]bool, includeExtensionlessPHP bool) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(relSlash), "."))
	if extSet[ext] {
		return true
	}
	if includeExtensionlessPHP && ext == "" {
		return looksLikePHPScript(absPath)
	}
	return false
}

func looksLikePHPScript(absPath string) bool {
	f, err := os.Open(absPath)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 128)
	n, _ := f.Read(buf)
	if n <= 0 {
		return false
	}
	head := buf[:n]
	return bytes.Contains(head, []byte("<?php")) || shebangPHPRe.Match(head)
}

func (s *repoScanner) findAllEntriesExcludingGit() []string {
	info, err := os.Stat(s.repoDir)
	if err != nil || !info.IsDir() {
		return nil
	}
	var entries []string
	_ = filepath.WalkDir(s.repoDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == s.repoDir {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(s.repoDir, p)
		if err != nil {
			return nil
		}
		entries = append(entries, filepath.ToSlash(rel))
		if d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		return nil
	})
	sort.Strings(entries)
	return entries
}

func (s *repoScanner) readFile(relPath string) string {
	if cached, ok := s.fileCache[relPath]; ok {
		return cached
	}
	abs := filepath.Join(s.repoDir, filepath.FromSlash(relPath))
	data, err := os.ReadFile(abs)
	if err != nil {
		s.fileCache[relPath] = ""
		return ""
	}
	content := string(data)
	s.fileCache[relPath] = content
	return content
}

func (s *repoScanner) tokenize(relPath string) []Token {
	if cached, ok := s.tokenCache[relPath]; ok {
		return cached
	}
	tokens := Tokenize(s.readFile(relPath))
	s.tokenCache[relPath] = tokens
	return tokens
}

func pathMatchesAnyPrefix(relPath string, prefixes []string) bool {
	norm := strings.TrimLeft(strings.ReplaceAll(relPath, "\\", "/"), "./")
	for _, prefix := range prefixes {
		p := strings.TrimLeft(strings.ReplaceAll(prefix, "\\", "/"), "./")
		if p == "" {
			continue
		}
		if norm == p {
			return true
		}
		dirPrefix := strings.TrimRight(p, "/") + "/"
		if strings.HasPrefix(norm, dirPrefix) {
			return true
		}
	}
	return false
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func mergePathLists(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}
