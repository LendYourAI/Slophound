package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	Packs              []string          `json:"packs"`
	LeaseTTLHours      int               `json:"lease_ttl_hours"`
	QuotaPauseTTLHours int               `json:"quota_pause_ttl_hours"`
	MaxFiles           int               `json:"max_files"`
	MaxChangedLines    int               `json:"max_changed_lines"`
	AllowedPaths       []string          `json:"allowed_paths"`
	ProtectedPaths     []string          `json:"protected_paths"`
	HeldPaths          []string          `json:"held_paths"`
	NoNode             *bool             `json:"no_node,omitempty"`
	PHPVanilla         *PHPVanillaConfig `json:"php_vanilla,omitempty"`
}

type rawConfig struct {
	Version            *int              `json:"version"`
	Packs              *[]string         `json:"packs"`
	LeaseTTLHours      *int              `json:"lease_ttl_hours"`
	QuotaPauseTTLHours *int              `json:"quota_pause_ttl_hours"`
	MaxFiles           *int              `json:"max_files"`
	MaxChangedLines    *int              `json:"max_changed_lines"`
	AllowedPaths       *[]string         `json:"allowed_paths"`
	ProtectedPaths     *[]string         `json:"protected_paths"`
	HeldPaths          *[]string         `json:"held_paths"`
	NoNode             *bool             `json:"no_node"`
	PHPVanilla         *PHPVanillaConfig `json:"php_vanilla"`
}

// Default returns the documented default Slophound configuration.
func Default() Config {
	noNode := true
	return Config{
		Version:            1,
		Packs:              nil,
		LeaseTTLHours:      3,
		QuotaPauseTTLHours: 6,
		MaxFiles:           40,
		MaxChangedLines:    1200,
		AllowedPaths: []string{
			"src/**",
			"tests/**",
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
			"tests/**",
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
		return true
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
	if raw.Packs != nil {
		cfg.Packs = append([]string(nil), (*raw.Packs)...)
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

// DetectStacks inspects repository marker files in dir and returns sorted detected stack names.
func DetectStacks(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	var stacks []string

	if fileExists(filepath.Join(dir, "tsconfig.json")) || fileExists(filepath.Join(dir, "package.json")) {
		stacks = append(stacks, "typescript")
	}
	if fileExists(filepath.Join(dir, "pyproject.toml")) ||
		fileExists(filepath.Join(dir, "setup.py")) ||
		fileExists(filepath.Join(dir, "requirements.txt")) {
		stacks = append(stacks, "python")
	}
	if fileExists(filepath.Join(dir, "go.mod")) {
		stacks = append(stacks, "go")
	}
	if fileExists(filepath.Join(dir, "Cargo.toml")) {
		stacks = append(stacks, "rust")
	}
	if fileExists(filepath.Join(dir, "composer.json")) &&
		(fileExists(filepath.Join(dir, "guardrails.config.php")) ||
			dirExists(filepath.Join(dir, "src", "Modules")) ||
			dirExists(filepath.Join(dir, "src", "Kernel"))) {
		stacks = append(stacks, "php-vanilla")
	}

	sort.Strings(stacks)
	return stacks
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
