package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load missing file failed: %v", err)
	}
	if cfg.Version != 1 || cfg.MaxFiles != 40 || cfg.MaxChangedLines != 1200 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.LeaseTTLHours != 3 || cfg.QuotaPauseTTLHours != 6 {
		t.Fatalf("unexpected TTL defaults: %+v", cfg)
	}
	if !cfg.NoNodeEnabled() {
		t.Fatalf("expected NoNodeEnabled default to be true")
	}
	if len(cfg.AllowedPaths) != 2 || len(cfg.ProtectedPaths) == 0 || len(cfg.HeldPaths) == 0 {
		t.Fatalf("expected non-empty default path lists: %+v", cfg)
	}
}

func TestLoadValidConfigWithPHPVanilla(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "version": 1,
  "packs": ["php-vanilla"],
  "max_files": 25,
  "max_changed_lines": 800,
  "allowed_paths": ["src/**", "ui/**"],
  "protected_paths": [".github/workflows/**"],
  "held_paths": ["**/*.lock"],
  "php_vanilla": {
    "enabled": true,
    "config_path": "guardrails.config.php",
    "exceptions_path": "guardrails.exceptions",
    "checks": ["policy", "sql"]
  }
}`
	if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(raw), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load valid config failed: %v", err)
	}
	if cfg.MaxFiles != 25 || cfg.MaxChangedLines != 800 {
		t.Fatalf("unexpected limits: %+v", cfg)
	}
	if cfg.PHPVanilla == nil || cfg.PHPVanilla.Enabled == nil || !*cfg.PHPVanilla.Enabled {
		t.Fatalf("expected php_vanilla enabled=true, got %+v", cfg.PHPVanilla)
	}
	if cfg.PHPVanilla.ConfigPath != "guardrails.config.php" {
		t.Fatalf("unexpected php_vanilla config_path: %q", cfg.PHPVanilla.ConfigPath)
	}
	if !reflect.DeepEqual(cfg.PHPVanilla.Checks, []string{"policy", "sql"}) {
		t.Fatalf("unexpected php_vanilla checks: %v", cfg.PHPVanilla.Checks)
	}
}

func TestLoadRejectsMalformedAndUnsafeConfigs(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "malformed_json", body: `{"version": `},
		{name: "null_json", body: `null`},
		{name: "array_json", body: `[]`},
		{name: "trailing_garbage", body: `{"version":1}{"extra":2}`},
		{name: "zero_max_files", body: `{"max_files": 0}`},
		{name: "negative_max_lines", body: `{"max_changed_lines": -5}`},
		{name: "dotdot_allowed", body: `{"allowed_paths": ["../secrets/**"]}`},
		{name: "nested_dotdot_protected", body: `{"protected_paths": ["src/../../etc/passwd"]}`},
		{name: "leading_slash_held", body: `{"held_paths": ["/etc/**"]}`},
		{name: "php_vanilla_traversal", body: `{"php_vanilla": {"config_path": "../bad.php"}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(tc.body), 0o644); err != nil {
				t.Fatalf("write config: %v", err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatalf("Load(%s) expected error, got nil", tc.name)
			}
		})
	}
}

func TestDetectStacks(t *testing.T) {
	t.Run("empty_dir", func(t *testing.T) {
		dir := t.TempDir()
		if got := DetectStacks(dir); len(got) != 0 {
			t.Fatalf("DetectStacks(empty) = %v, want empty", got)
		}
	})

	t.Run("all_supported_stacks_sorted", func(t *testing.T) {
		dir := t.TempDir()
		for _, f := range []string{"tsconfig.json", "pyproject.toml", "go.mod", "Cargo.toml", "composer.json", "guardrails.config.php"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(""), 0o644); err != nil {
				t.Fatalf("write %s: %v", f, err)
			}
		}
		got := DetectStacks(dir)
		want := []string{"go", "php-vanilla", "python", "rust", "typescript"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("DetectStacks = %v, want %v", got, want)
		}
	})

	t.Run("composer_without_vanilla_markers_not_php_vanilla", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte("{}"), 0o644); err != nil {
			t.Fatalf("write composer.json: %v", err)
		}
		if got := DetectStacks(dir); len(got) != 0 {
			t.Fatalf("expected no php-vanilla without markers, got %v", got)
		}
	})

	t.Run("composer_with_src_kernel_detects_php_vanilla", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte("{}"), 0o644); err != nil {
			t.Fatalf("write composer.json: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "src", "Kernel"), 0o755); err != nil {
			t.Fatalf("mkdir src/Kernel: %v", err)
		}
		got := DetectStacks(dir)
		want := []string{"php-vanilla"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("DetectStacks = %v, want %v", got, want)
		}
	})

	t.Run("alternate_python_and_ts_markers", func(t *testing.T) {
		dir := t.TempDir()
		for _, f := range []string{"package.json", "requirements.txt"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(""), 0o644); err != nil {
				t.Fatalf("write %s: %v", f, err)
			}
		}
		got := DetectStacks(dir)
		want := []string{"python", "typescript"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("DetectStacks = %v, want %v", got, want)
		}
	})
}
