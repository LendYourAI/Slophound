package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// PHPVanillaConfig configures optional php-vanilla pack behavior inside .slophound.json.
type PHPVanillaConfig struct {
	Enabled        *bool    `json:"enabled,omitempty"`
	ConfigPath     string   `json:"config_path,omitempty"`
	ExceptionsPath string   `json:"exceptions_path,omitempty"`
	Checks         []string `json:"checks,omitempty"`
}

// Config holds repository guardrail and task-board settings loaded from .slophound.json.
type Config struct {
	Version            int               `json:"version"`
	MinVersion         string            `json:"min_version,omitempty"`
	Packs              []string          `json:"packs"`
	BoardMode          string            `json:"board_mode,omitempty"`
	LeaseTTLHours      int               `json:"lease_ttl_hours"`
	QuotaPauseTTLHours int               `json:"quota_pause_ttl_hours"`
	MaxFiles             int               `json:"max_files"`
	MaxChangedLines      int               `json:"max_changed_lines"`
	UIMaxChangedLines    int               `json:"ui_max_changed_lines,omitempty"`
	MaxTotalChangedLines int               `json:"max_total_changed_lines,omitempty"`
	MaxFunctionLines     int               `json:"max_function_lines,omitempty"`
	MaxJSXComponentLines int               `json:"max_jsx_component_lines,omitempty"`
	AllowedPaths         []string          `json:"allowed_paths"`
	ProtectedPaths       []string          `json:"protected_paths"`
	HeldPaths            []string          `json:"held_paths"`
	NoNode               *bool             `json:"no_node,omitempty"`
	UIPaths              []string          `json:"ui_paths,omitempty"`
	RequireUIEvidence    bool              `json:"require_ui_evidence,omitempty"`
	RequireSHAPins       bool              `json:"require_sha_pins,omitempty"`
	Review               *ReviewConfig      `json:"review,omitempty"`
	TestHygiene          *TestHygieneConfig `json:"test_hygiene,omitempty"`
	CustomRules          []CustomRule       `json:"custom_rules,omitempty"`
	PHPVanilla           *PHPVanillaConfig `json:"php_vanilla,omitempty"`
}

type rawConfig struct {
	Version              *int              `json:"version"`
	MinVersion           *string           `json:"min_version"`
	Packs                *[]string         `json:"packs"`
	BoardMode            *string           `json:"board_mode"`
	LeaseTTLHours        *int              `json:"lease_ttl_hours"`
	QuotaPauseTTLHours   *int              `json:"quota_pause_ttl_hours"`
	MaxFiles             *int              `json:"max_files"`
	MaxChangedLines      *int              `json:"max_changed_lines"`
	UIMaxChangedLines    *int              `json:"ui_max_changed_lines"`
	MaxTotalChangedLines *int              `json:"max_total_changed_lines"`
	MaxFunctionLines     *int              `json:"max_function_lines"`
	MaxJSXComponentLines *int              `json:"max_jsx_component_lines"`
	AllowedPaths         *[]string         `json:"allowed_paths"`
	ProtectedPaths       *[]string         `json:"protected_paths"`
	HeldPaths            *[]string         `json:"held_paths"`
	NoNode               *bool             `json:"no_node"`
	UIPaths              *[]string         `json:"ui_paths"`
	RequireUIEvidence    *bool             `json:"require_ui_evidence"`
	RequireSHAPins       *bool             `json:"require_sha_pins"`
	Review               *ReviewConfig      `json:"review"`
	TestHygiene          *TestHygieneConfig `json:"test_hygiene"`
	CustomRules          []CustomRule       `json:"custom_rules"`
	PHPVanilla           *PHPVanillaConfig `json:"php_vanilla"`
}

// Default returns the documented default Slophound configuration.
func Default() Config {
	noNode := false
	return Config{
		Version:            1,
		Packs:              nil,
		BoardMode:          BoardModeAuto,
		LeaseTTLHours:      3,
		QuotaPauseTTLHours: 6,
		MaxFiles:             40,
		MaxChangedLines:      1200,
		UIMaxChangedLines:    2000,
		MaxTotalChangedLines: 5000,
		MaxFunctionLines:     150,
		MaxJSXComponentLines: 250,
		AllowedPaths: []string{
			"**",
		},
		ProtectedPaths: []string{
			".github/workflows/**",
			".slophound.json",
			"guardrails.config.php",
			".agents/**",
			".claude/**",
			"bin/**",
			"lib/**",
			"packs/**",
		},
		HeldPaths: []string{
			"**/*.lock",
			"**/package.json",
			"**/composer.json",
			"**/go.mod",
			"**/Cargo.toml",
			"**/pyproject.toml",
			".github/**",
		},
		NoNode: &noNode,
	}
}

// NoNodeEnabled reports whether Node/npm artifacts are forbidden by this config.
func (c Config) NoNodeEnabled() bool {
	if c.NoNode == nil {
		return false
	}
	return *c.NoNode
}

// Load reads <dir>/.slophound.json, falling back to Default() when missing.
func Load(dir string) (Config, error) {
	cfg := Default()
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	cfgPath := filepath.Join(dir, ".slophound.json")

	info, err := os.Stat(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("config: stat %s: %w", cfgPath, err)
	}
	if info.IsDir() {
		return Config{}, fmt.Errorf("config: %s is a directory, expected JSON file", cfgPath)
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return Config{}, fmt.Errorf("config: read %s: %w", cfgPath, err)
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Config{}, fmt.Errorf("config: %s must contain a JSON object", cfgPath)
	}

	var raw rawConfig
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("config: invalid JSON in %s: %w", cfgPath, err)
	}
	// Ensure no trailing non-whitespace tokens follow the top-level object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Config{}, fmt.Errorf("config: trailing data after JSON object in %s", cfgPath)
	}

	if raw.Version != nil {
		if *raw.Version <= 0 {
			return Config{}, fmt.Errorf("config: version must be a positive integer")
		}
		cfg.Version = *raw.Version
	}
	if raw.MinVersion != nil {
		mv := strings.TrimSpace(*raw.MinVersion)
		if mv == "" {
			return Config{}, fmt.Errorf("config: min_version must not be empty")
		}
		cfg.MinVersion = mv
	}
	if raw.LeaseTTLHours != nil {
		if *raw.LeaseTTLHours <= 0 {
			return Config{}, fmt.Errorf("config: lease_ttl_hours must be a positive integer")
		}
		cfg.LeaseTTLHours = *raw.LeaseTTLHours
	}
	if raw.QuotaPauseTTLHours != nil {
		if *raw.QuotaPauseTTLHours <= 0 {
			return Config{}, fmt.Errorf("config: quota_pause_ttl_hours must be a positive integer")
		}
		cfg.QuotaPauseTTLHours = *raw.QuotaPauseTTLHours
	}
	if raw.MaxFiles != nil {
		if *raw.MaxFiles <= 0 {
			return Config{}, fmt.Errorf("config: max_files must be a positive integer")
		}
		cfg.MaxFiles = *raw.MaxFiles
	}
	if raw.MaxChangedLines != nil {
		if *raw.MaxChangedLines <= 0 {
			return Config{}, fmt.Errorf("config: max_changed_lines must be a positive integer")
		}
		cfg.MaxChangedLines = *raw.MaxChangedLines
	}
	if err := applyVolumeAndReview(&cfg, raw); err != nil {
		return Config{}, err
	}
	if raw.Packs != nil {
		cfg.Packs = append([]string(nil), (*raw.Packs)...)
	}
	if raw.BoardMode != nil {
		mode, err := NormalizeBoardMode(*raw.BoardMode)
		if err != nil {
			return Config{}, err
		}
		cfg.BoardMode = mode
	}
	if raw.AllowedPaths != nil {
		if err := ValidateGlobList(*raw.AllowedPaths, "allowed_paths"); err != nil {
			return Config{}, err
		}
		cfg.AllowedPaths = append([]string(nil), (*raw.AllowedPaths)...)
	}
	if raw.ProtectedPaths != nil {
		if err := ValidateGlobList(*raw.ProtectedPaths, "protected_paths"); err != nil {
			return Config{}, err
		}
		cfg.ProtectedPaths = append([]string(nil), (*raw.ProtectedPaths)...)
	}
	if raw.HeldPaths != nil {
		if err := ValidateGlobList(*raw.HeldPaths, "held_paths"); err != nil {
			return Config{}, err
		}
		cfg.HeldPaths = append([]string(nil), (*raw.HeldPaths)...)
	}
	if raw.NoNode != nil {
		noNode := *raw.NoNode
		cfg.NoNode = &noNode
	}
	if raw.UIPaths != nil {
		if err := ValidateGlobList(*raw.UIPaths, "ui_paths"); err != nil {
			return Config{}, err
		}
		cfg.UIPaths = append([]string(nil), (*raw.UIPaths)...)
	}
	if raw.RequireUIEvidence != nil {
		cfg.RequireUIEvidence = *raw.RequireUIEvidence
	}
	if raw.RequireSHAPins != nil {
		cfg.RequireSHAPins = *raw.RequireSHAPins
	}
	if len(raw.CustomRules) > 0 {
		rules := make([]CustomRule, 0, len(raw.CustomRules))
		for idx, cr := range raw.CustomRules {
			validated, err := validateCustomRule(cr, idx)
			if err != nil {
				return Config{}, err
			}
			rules = append(rules, validated)
		}
		cfg.CustomRules = rules
	}
	if raw.PHPVanilla != nil {
		pv := *raw.PHPVanilla
		if pv.ConfigPath != "" {
			if err := ValidateRelativePath(pv.ConfigPath, "php_vanilla.config_path"); err != nil {
				return Config{}, err
			}
		}
		if pv.ExceptionsPath != "" {
			if err := ValidateRelativePath(pv.ExceptionsPath, "php_vanilla.exceptions_path"); err != nil {
				return Config{}, err
			}
		}
		pv.Checks = append([]string(nil), pv.Checks...)
		cfg.PHPVanilla = &pv
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// ValidateGlobList ensures path globs do not contain leading root anchors or .. traversal segments.
func ValidateGlobList(globs []string, fieldName string) error {
	for _, entry := range globs {
		if err := ValidateRelativePath(entry, fieldName); err != nil {
			return err
		}
	}
	return nil
}

// ValidateRelativePath rejects empty entries, leading slashes, and .. path traversal segments.
func ValidateRelativePath(entry string, fieldName string) error {
	trimmed := strings.TrimSpace(entry)
	if trimmed == "" {
		return fmt.Errorf("config: %s entry must not be empty", fieldName)
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") {
		return fmt.Errorf("config: %s entry must not start with /: %s", fieldName, entry)
	}
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("config: %s entry must not contain .. traversal: %s", fieldName, entry)
		}
	}
	return nil
}

// CustomRule defines a repo-local regex rule declared in .slophound.json.
type CustomRule struct {
	ID       string `json:"id"`
	Message  string `json:"message"`
	Glob     string `json:"glob,omitempty"`
	Pattern  string `json:"pattern"`
	Severity string `json:"severity,omitempty"`
}

func validateCustomRule(cr CustomRule, idx int) (CustomRule, error) {
	cr.ID = strings.TrimSpace(cr.ID)
	cr.Message = strings.TrimSpace(cr.Message)
	cr.Glob = strings.TrimSpace(cr.Glob)
	cr.Pattern = strings.TrimSpace(cr.Pattern)
	cr.Severity = strings.ToLower(strings.TrimSpace(cr.Severity))
	if cr.ID == "" {
		return CustomRule{}, fmt.Errorf("config: custom_rules[%d].id must not be empty", idx)
	}
	if cr.Message == "" {
		return CustomRule{}, fmt.Errorf("config: custom_rules[%d].message must not be empty", idx)
	}
	if cr.Pattern == "" {
		return CustomRule{}, fmt.Errorf("config: custom_rules[%d].pattern must not be empty", idx)
	}
	if cr.Glob != "" {
		if err := ValidateRelativePath(cr.Glob, fmt.Sprintf("custom_rules[%d].glob", idx)); err != nil {
			return CustomRule{}, err
		}
	}
	if cr.Severity == "" {
		cr.Severity = "error"
	} else if cr.Severity != "error" && cr.Severity != "warning" {
		return CustomRule{}, fmt.Errorf("config: custom_rules[%d].severity must be 'error' or 'warning', got %q", idx, cr.Severity)
	}
	if _, err := regexp.Compile(cr.Pattern); err != nil {
		return CustomRule{}, fmt.Errorf("config: custom_rules[%d].pattern invalid regexp: %w", idx, err)
	}
	return cr, nil
}

// DetectStacks inspects repository marker files in dir (including monorepo subdirs
// and SQL/GitHub Actions surfaces) and returns sorted detected stack names.
func DetectStacks(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	found := make(map[string]bool)
	detectStacksInDir(dir, found)

	for _, single := range []string{"backend", "frontend"} {
		sub := filepath.Join(dir, single)
		if dirExists(sub) {
			detectStacksInDir(sub, found)
		}
	}
	for _, group := range []string{"apps", "packages", "services", "crates"} {
		groupDir := filepath.Join(dir, group)
		entries, err := os.ReadDir(groupDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				detectStacksInDir(filepath.Join(groupDir, entry.Name()), found)
			}
		}
	}

	if hasSQLMigrations(dir) {
		found["sql-migrations"] = true
	}
	if hasGitHubWorkflows(dir) {
		found["github-actions"] = true
	}

	stacks := make([]string, 0, len(found))
	for k := range found {
		stacks = append(stacks, k)
	}
	sort.Strings(stacks)
	return stacks
}

func detectStacksInDir(dir string, found map[string]bool) {
	if fileExists(filepath.Join(dir, "tsconfig.json")) || fileExists(filepath.Join(dir, "package.json")) {
		found["typescript"] = true
	}
	if fileExists(filepath.Join(dir, "pyproject.toml")) ||
		fileExists(filepath.Join(dir, "setup.py")) ||
		fileExists(filepath.Join(dir, "requirements.txt")) {
		found["python"] = true
	}
	if fileExists(filepath.Join(dir, "go.mod")) {
		found["go"] = true
	}
	if fileExists(filepath.Join(dir, "Cargo.toml")) {
		found["rust"] = true
	}
	if fileExists(filepath.Join(dir, "composer.json")) &&
		(fileExists(filepath.Join(dir, "guardrails.config.php")) ||
			dirExists(filepath.Join(dir, "src", "Modules")) ||
			dirExists(filepath.Join(dir, "src", "Kernel"))) {
		found["php-vanilla"] = true
	}
}

func hasSQLMigrations(dir string) bool {
	roots := []string{
		filepath.Join(dir, "migrations"),
		filepath.Join(dir, "db", "migrations"),
		filepath.Join(dir, "sql", "migrations"),
		filepath.Join(dir, "prisma", "migrations"),
	}
	for _, root := range roots {
		if hasExtDepth2(root, ".sql") {
			return true
		}
	}
	return false
}

func hasGitHubWorkflows(dir string) bool {
	wfDir := filepath.Join(dir, ".github", "workflows")
	return hasExtDepth1(wfDir, ".yml", ".yaml")
}

func hasExtDepth1(dir string, exts ...string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		low := strings.ToLower(entry.Name())
		for _, ext := range exts {
			if strings.HasSuffix(low, ext) {
				return true
			}
		}
	}
	return false
}

func hasExtDepth2(dir string, exts ...string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if hasExtDepth1(filepath.Join(dir, entry.Name()), exts...) {
				return true
			}
			continue
		}
		low := strings.ToLower(entry.Name())
		for _, ext := range exts {
			if strings.HasSuffix(low, ext) {
				return true
			}
		}
	}
	return false
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
