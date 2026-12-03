package phpvanilla

import (
	"encoding/json"
	"fmt"
	"github.com/LendYourAI/slophound/internal/config"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Config holds all configuration for the 21 php-vanilla checks.
type Config struct {
	Paths                      PathsConfig
	TokensCSSPath              string
	Namespaces                 NamespacesConfig
	KernelDir                  string
	ModulesDir                 string
	DataDirs                   []string
	DatabaseDir                string
	DomainSubdir               string
	ContractsSubdir            string
	DependsOn                  map[string][]string
	ModuleAllowedKernelImports []string
	Owners                     OwnersConfig
	Policy                     PolicyConfig
	FinalClass                 FinalClassConfig
	Templates                  TemplatesConfig
	CSS                        CSSConfig
	AllowedExternalHosts       []string
	Migration                  MigrationConfig
	SelectedChecks             []string
	ExceptionsPath             string
	Enabled                    *bool
}

// PathsConfig specifies directory prefixes scanned by check category.
type PathsConfig struct {
	PHP        []string
	Source     []string
	Templates  []string
	Migrations []string
	CSS        []string
	JS         []string
	HTML       []string
	Bin        []string
}

// NamespacesConfig specifies generic PSR-4 namespace prefixes.
type NamespacesConfig struct {
	Root    string
	Kernel  string
	Modules string
}

// OwnersConfig specifies architectural owner allowlists.
type OwnersConfig struct {
	HTTPRequest         []string
	Env                 []string
	Clock               []string
	ProcessAllowlist    []string
	RawOutputAllowlist  []string
	PolicyExemptionDirs []string
}

// PolicyConfig specifies authorization enforcement rules for Domain handlers and services.
type PolicyConfig struct {
	ActorClass             string
	HandlerSuffixes        []string
	ServiceSuffixes        []string
	MutatingMethodPrefixes []string
}

// FinalClassConfig specifies exemptions for non-final classes.
type FinalClassConfig struct {
	AbstractExceptionBases []string
}

// TemplatesConfig specifies allowed escaping helpers in PHP templates.
type TemplatesConfig struct {
	AllowedEchoHelpers []string
}

// CSSConfig specifies CSS architecture layers, breakpoints, and keyword allowlists.
type CSSConfig struct {
	AllowedLayers      []string
	AllowedBreakpoints []string
	AllowedKeywords    []string
}

// MigrationConfig specifies SQL migration filename and safety settings.
type MigrationConfig struct {
	FilenamePattern     string
	RequireTimeouts     bool
	NoTransactionMarker string
}

// DefaultConfig returns generic App\Kernel / App\Modules defaults without product-specific namespaces.
func DefaultConfig() Config {
	return Config{
		Paths: PathsConfig{
			PHP:        []string{"src", "bin", "tests"},
			Source:     []string{"src", "bin", "tools"},
			Templates:  []string{"ui"},
			Migrations: []string{"database/migrations"},
			CSS:        []string{"public/assets/css"},
			JS:         []string{"public/assets/js"},
			HTML:       []string{"ui", "public"},
			Bin:        []string{"bin"},
		},
		TokensCSSPath: "public/assets/css/tokens.css",
		Namespaces: NamespacesConfig{
			Root:    `App\`,
			Kernel:  `App\Kernel\`,
			Modules: `App\Modules\`,
		},
		KernelDir:                  "src/Kernel",
		ModulesDir:                 "src/Modules",
		DataDirs:                   []string{"Data", "src/Kernel/Database"},
		DatabaseDir:                "src/Kernel/Database",
		DomainSubdir:               "Domain",
		ContractsSubdir:            "Domain/Contracts",
		DependsOn:                  map[string][]string{},
		ModuleAllowedKernelImports: []string{`App\Kernel\`},
		Owners: OwnersConfig{
			HTTPRequest:         []string{"src/Kernel/Http/"},
			Env:                 []string{"src/Kernel/Config/Env.php"},
			Clock:               []string{"src/Kernel/Clock/"},
			ProcessAllowlist:    []string{"tools/Git/GitRunner.php"},
			RawOutputAllowlist:  []string{"ui/copy.php"},
			PolicyExemptionDirs: []string{},
		},
		Policy: PolicyConfig{
			ActorClass:             "Actor",
			HandlerSuffixes:        []string{"Handler", "UseCase"},
			ServiceSuffixes:        []string{"Service"},
			MutatingMethodPrefixes: []string{"create", "update", "delete", "save", "store", "revoke", "grant", "assign", "release", "submit", "approve", "reject", "cancel"},
		},
		FinalClass: FinalClassConfig{
			AbstractExceptionBases: []string{"ProblemException", "DomainException", "RuntimeException", "LogicException"},
		},
		Templates: TemplatesConfig{
			AllowedEchoHelpers: []string{"e", "url", "asset", "component", "slot", "asset_tags"},
		},
		CSS: CSSConfig{
			AllowedLayers:      []string{"tokens", "reset", "base", "layout", "components", "utilities"},
			AllowedBreakpoints: []string{"30rem", "48rem", "64rem", "80rem"},
			AllowedKeywords:    []string{"0", "100%", "auto", "none", "inherit", "initial", "unset", "currentColor", "transparent"},
		},
		AllowedExternalHosts: []string{"https://avatars.githubusercontent.com"},
		Migration: MigrationConfig{
			FilenamePattern:     `^\d{14}_[a-z0-9_]+\.sql$`,
			RequireTimeouts:     true,
			NoTransactionMarker: "-- migrate:no-transaction",
		},
	}
}

// LoadConfig loads defaults, legacy guardrails.config.php (if present), and .slophound.json php_vanilla overrides.
func LoadConfig(repoDir string) (Config, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	cfg := DefaultConfig()

	baseCfg, err := config.Load(repoDir)
	if err != nil {
		return Config{}, err
	}

	var explicitPHPConfig string
	if baseCfg.PHPVanilla != nil {
		cfg.Enabled = baseCfg.PHPVanilla.Enabled
		explicitPHPConfig = baseCfg.PHPVanilla.ConfigPath
		cfg.ExceptionsPath = baseCfg.PHPVanilla.ExceptionsPath
		cfg.SelectedChecks = append([]string(nil), baseCfg.PHPVanilla.Checks...)
	}

	// Load legacy guardrails.config.php if explicitly configured or present at repo root.
	var phpConfigAbs string
	if explicitPHPConfig != "" {
		resolved, err := confineRepoFile(repoDir, explicitPHPConfig)
		if err != nil {
			return Config{}, fmt.Errorf("php-vanilla config_path: %w", err)
		}
		phpConfigAbs = resolved
	} else {
		candidate := filepath.Join(repoDir, "guardrails.config.php")
		if info, statErr := os.Lstat(candidate); statErr == nil && !info.IsDir() {
			resolved, err := confineRepoFile(repoDir, "guardrails.config.php")
			if err != nil {
				return Config{}, fmt.Errorf("guardrails.config.php: %w", err)
			}
			phpConfigAbs = resolved
		}
	}

	if phpConfigAbs != "" {
		rawPHP, err := os.ReadFile(phpConfigAbs)
		if err != nil {
			return Config{}, fmt.Errorf("read %s: %w", phpConfigAbs, err)
		}
		phpMap, err := ParsePHPConfigArray(string(rawPHP))
		if err != nil {
			return Config{}, fmt.Errorf("parse %s: %w", phpConfigAbs, err)
		}
		applyMapOverrides(&cfg, phpMap)
	}

	// Apply any inline overrides inside .slophound.json "php_vanilla": { ... }.
	slopPath := filepath.Join(repoDir, ".slophound.json")
	if rawJSON, readErr := os.ReadFile(slopPath); readErr == nil {
		var envelope struct {
			PHPVanilla map[string]any `json:"php_vanilla"`
		}
		if json.Unmarshal(rawJSON, &envelope) == nil && envelope.PHPVanilla != nil {
			applyMapOverrides(&cfg, envelope.PHPVanilla)
		}
	}

	// Validate selected checks against known rule IDs.
	for _, id := range cfg.SelectedChecks {
		if !IsKnownCheckID(id) {
			return Config{}, fmt.Errorf("unknown php-vanilla check %q", id)
		}
	}

	// Validate migration filename regex early so malformed patterns fail as config errors.
	if _, err := compileMigrationPattern(cfg.Migration.FilenamePattern); err != nil {
		return Config{}, fmt.Errorf("invalid migration.filenamePattern %q: %w", cfg.Migration.FilenamePattern, err)
	}

	return cfg, nil
}

// confineRepoFile ensures relPath resolves inside repoDir without symlink escape.
func confineRepoFile(repoDir, relPath string) (string, error) {
	if err := config.ValidateRelativePath(relPath, "path"); err != nil {
		return "", err
	}
	rootReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(rootReal, filepath.FromSlash(relPath))
	linfo, err := os.Lstat(joined)
	if err != nil {
		return "", err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("symlink path forbidden: %s", relPath)
	}
	if linfo.IsDir() {
		return "", fmt.Errorf("expected file, got directory: %s", relPath)
	}
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootReal, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository root: %s", relPath)
	}
	return resolved, nil
}

// ParsePHPConfigArray parses a PHP `return [ ... ];` or `return array( ... );` config file without executing PHP.

func getMap(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if sub, ok := v.(map[string]any); ok {
				return sub
			}
		}
	}
	return nil
}

func getString(m map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if s, ok := v.(string); ok {
				return s, true
			}
		}
	}
	return "", false
}

func getBool(m map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if b, ok := v.(bool); ok {
				return b, true
			}
		}
	}
	return false, false
}

func getPathList(m map[string]any, keys ...string) ([]string, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if list, ok := toStringSlice(v, true); ok {
				return list, true
			}
		}
	}
	return nil, false
}

func getRawStringList(m map[string]any, keys ...string) ([]string, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if list, ok := toStringSlice(v, false); ok {
				return list, true
			}
		}
	}
	return nil, false
}

func toStringSlice(raw any, normalizeSlashes bool) ([]string, bool) {
	switch arr := raw.(type) {
	case []any:
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok && s != "" {
				if normalizeSlashes {
					s = normalizeSlash(s)
				}
				out = append(out, s)
			}
		}
		return out, true
	case []string:
		out := make([]string, 0, len(arr))
		for _, s := range arr {
			if s != "" {
				if normalizeSlashes {
					s = normalizeSlash(s)
				}
				out = append(out, s)
			}
		}
		return out, true
	case map[string]any:
		if len(arr) == 0 {
			return []string{}, true
		}
	}
	return nil, false
}

func normalizeSlash(s string) string {
	return strings.ReplaceAll(s, "\\", "/")
}

// compileMigrationPattern converts an optional PCRE-delimited pattern (e.g. `/^\d{14}_[a-z0-9_]+\.sql$/`) to Go RE2.
func compileMigrationPattern(pat string) (*regexp.Regexp, error) {
	p := strings.TrimSpace(pat)
	if len(p) >= 2 && (p[0] == '/' || p[0] == '#') {
		delim := p[0]
		last := strings.LastIndexByte(p[1:], delim)
		if last >= 0 {
			body := p[1 : 1+last]
			flags := p[2+last:]
			if strings.ContainsRune(flags, 'i') {
				body = "(?i)" + body
			}
			p = body
		}
	}
	return regexp.Compile(p)
}
