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
	if cfg.Version != 1 || cfg.MaxFiles != 40 || cfg.MaxChangedLines != 1200 || cfg.MaxFunctionLines != 150 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.LeaseTTLHours != 3 || cfg.QuotaPauseTTLHours != 6 {
		t.Fatalf("unexpected TTL defaults: %+v", cfg)
	}
	if cfg.NoNodeEnabled() {
		t.Fatalf("expected NoNodeEnabled default to be false")
	}
	if !reflect.DeepEqual(cfg.AllowedPaths, []string{"**"}) {
		t.Fatalf("expected default AllowedPaths [**], got %v", cfg.AllowedPaths)
	}
	if len(cfg.ProtectedPaths) == 0 || len(cfg.HeldPaths) == 0 {
		t.Fatalf("expected non-empty default path lists: %+v", cfg)
	}

	// Explicit "no_node": true in .slophound.json still enforces no-node.
	strictDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(strictDir, ".slophound.json"), []byte(`{"no_node": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	strictCfg, err := Load(strictDir)
	if err != nil {
		t.Fatalf("Load explicit no_node=true failed: %v", err)
	}
	if !strictCfg.NoNodeEnabled() {
		t.Fatalf("expected NoNodeEnabled=true when explicitly set in .slophound.json")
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
		{name: "negative_max_function_lines", body: `{"max_function_lines": -1}`},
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

	t.Run("monorepo_and_surface_packs", func(t *testing.T) {
		dir := t.TempDir()
		files := []string{
			"apps/web/package.json",
			"services/api/go.mod",
			"crates/core/Cargo.toml",
			"backend/requirements.txt",
			"migrations/0001_init.sql",
			".github/workflows/ci.yml",
		}
		for _, rel := range files {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", rel, err)
			}
			if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
				t.Fatalf("write %s: %v", rel, err)
			}
		}
		got := DetectStacks(dir)
		want := []string{"github-actions", "go", "python", "rust", "sql-migrations", "typescript"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("DetectStacks(monorepo) = %v, want %v", got, want)
		}
	})
}

func TestLoadCustomRulesAndSurfaceFlags(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "version": 1,
  "ui_paths": ["public/**", "templates/**"],
  "require_ui_evidence": true,
  "require_sha_pins": true,
  "custom_rules": [
    {
      "id": "CUSTOM-NO-RAW-EVAL",
      "message": "avoid eval() in src",
      "glob": "src/**/*.js",
      "pattern": "\\beval\\s*\\(",
      "severity": "warning"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.RequireUIEvidence || !cfg.RequireSHAPins || len(cfg.UIPaths) != 2 || len(cfg.CustomRules) != 1 {
		t.Fatalf("unexpected surface fields: %+v", cfg)
	}
	if cfg.CustomRules[0].Severity != "warning" {
		t.Fatalf("unexpected custom rule severity: %+v", cfg.CustomRules[0])
	}

	for _, bad := range []struct {
		name string
		body string
	}{
		{"invalid_ui_path", `{"ui_paths": ["../escape/**"]}`},
		{"empty_rule_id", `{"custom_rules": [{"message":"m","pattern":"x"}]}`},
		{"bad_rule_regex", `{"custom_rules": [{"id":"R1","message":"m","pattern":"["}]}`},
		{"bad_rule_severity", `{"custom_rules": [{"id":"R1","message":"m","pattern":"x","severity":"critical"}]}`},
		{"bad_rule_glob", `{"custom_rules": [{"id":"R1","message":"m","pattern":"x","glob":"/etc/*"}]}`},
	} {
		t.Run(bad.name, func(t *testing.T) {
			bdir := t.TempDir()
			if err := os.WriteFile(filepath.Join(bdir, ".slophound.json"), []byte(bad.body), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(bdir); err == nil {
				t.Fatalf("expected error for %s", bad.name)
			}
		})
	}
}

func TestDetectCodeRootsAndInitConfigForDir(t *testing.T) {
	t.Run("empty_dir_falls_back_to_wildcard", func(t *testing.T) {
		dir := t.TempDir()
		if got := DetectCodeRoots(dir); !reflect.DeepEqual(got, []string{"**"}) {
			t.Fatalf("DetectCodeRoots(empty) = %v, want [**]", got)
		}
		cfg := InitConfigForDir(dir, nil)
		if !reflect.DeepEqual(cfg.AllowedPaths, []string{"**"}) {
			t.Fatalf("InitConfigForDir AllowedPaths = %v, want [**]", cfg.AllowedPaths)
		}
		if cfg.NoNode != nil || cfg.NoNodeEnabled() {
			t.Fatalf("expected NoNode=nil and NoNodeEnabled=false, got %v", cfg.NoNode)
		}
	})

	t.Run("nextjs_repo_detects_app_and_explicit_no_node_false", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "app"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "__tests__"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"web"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		want := []string{"app/**", "__tests__/**"}
		if got := DetectCodeRoots(dir); !reflect.DeepEqual(got, want) {
			t.Fatalf("DetectCodeRoots(nextjs) = %v, want %v", got, want)
		}
		cfg := InitConfigForDir(dir, []string{"typescript"})
		if !reflect.DeepEqual(cfg.AllowedPaths, want) || cfg.NoNode == nil || *cfg.NoNode {
			t.Fatalf("unexpected InitConfigForDir for nextjs: %+v", cfg)
		}
	})

	t.Run("go_repo_detects_cmd_internal_pkg_and_skips_symlink", func(t *testing.T) {
		dir := t.TempDir()
		for _, sub := range []string{"cmd", "internal", "pkg"} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.Symlink(t.TempDir(), filepath.Join(dir, "src"))

		want := []string{"cmd/**", "internal/**", "pkg/**"}
		if got := DetectCodeRoots(dir); !reflect.DeepEqual(got, want) {
			t.Fatalf("DetectCodeRoots(go) = %v, want %v", got, want)
		}
		cfg := InitConfigForDir(dir, []string{"go"})
		if !reflect.DeepEqual(cfg.AllowedPaths, want) || cfg.NoNode != nil || cfg.NoNodeEnabled() {
			t.Fatalf("unexpected InitConfigForDir for go: %+v", cfg)
		}
	})
}

func TestLoadMaxFunctionLines(t *testing.T) {
	t.Run("explicit_zero_disables_threshold", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(`{"max_function_lines": 0}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load(max_function_lines=0) unexpected error: %v", err)
		}
		if cfg.MaxFunctionLines != 0 {
			t.Fatalf("MaxFunctionLines = %d, want 0", cfg.MaxFunctionLines)
		}
	})

	t.Run("positive_custom_threshold", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(`{"max_function_lines": 90}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load(max_function_lines=90) unexpected error: %v", err)
		}
		if cfg.MaxFunctionLines != 90 {
			t.Fatalf("MaxFunctionLines = %d, want 90", cfg.MaxFunctionLines)
		}
	})

	t.Run("validate_rejects_negative", func(t *testing.T) {
		cfg := Default()
		cfg.MaxFunctionLines = -5
		if err := cfg.Validate(); err == nil {
			t.Fatalf("expected Validate() error for negative MaxFunctionLines")
		}
	})
}
