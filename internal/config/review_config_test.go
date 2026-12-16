package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReviewAndVolumeDefaultsAndBackwardCompat(t *testing.T) {
	def := Default()
	if def.UIMaxChangedLines != 2000 || def.MaxTotalChangedLines != 5000 || def.MaxJSXComponentLines != 250 {
		t.Fatalf("unexpected volume defaults: %+v", def)
	}
	if def.ReviewAllowSameUser() {
		t.Fatalf("expected ReviewAllowSameUser default false")
	}
	if !def.ReviewAllowRebaseCarryover() {
		t.Fatalf("expected ReviewAllowRebaseCarryover default true")
	}
	if got := def.ReviewMaxRounds(); got != 3 {
		t.Fatalf("ReviewMaxRounds() = %d, want 3", got)
	}
	for _, p := range def.ProtectedPaths {
		if p == "tests/**" {
			t.Fatalf("expected tests/** removed from Default().ProtectedPaths, got %v", def.ProtectedPaths)
		}
	}

	// Legacy .slophound.json without new fields must load cleanly with backward-compatible defaults.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(`{"version":1,"max_files":15}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load legacy config failed: %v", err)
	}
	if cfg.MaxFiles != 15 {
		t.Fatalf("MaxFiles = %d, want 15", cfg.MaxFiles)
	}
	if cfg.UIMaxChangedLines != 2000 || cfg.MaxTotalChangedLines != 5000 || cfg.MaxJSXComponentLines != 250 {
		t.Fatalf("legacy config lost volume defaults: %+v", cfg)
	}
	if cfg.ReviewAllowSameUser() || !cfg.ReviewAllowRebaseCarryover() || cfg.ReviewMaxRounds() != 3 {
		t.Fatalf("legacy config lost review defaults: %+v", cfg.Review)
	}
}

func TestLoadReviewAndVolumeCustomAndZeroValues(t *testing.T) {
	t.Run("custom_values", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{
  "version": 1,
  "ui_max_changed_lines": 2500,
  "max_total_changed_lines": 8000,
  "max_jsx_component_lines": 300,
  "review": {
    "allow_same_user": true,
    "allow_rebase_carryover": false,
    "max_rounds": 5
  }
}`
		if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if cfg.UIMaxChangedLines != 2500 || cfg.MaxTotalChangedLines != 8000 || cfg.MaxJSXComponentLines != 300 {
			t.Fatalf("unexpected custom volume limits: %+v", cfg)
		}
		if !cfg.ReviewAllowSameUser() {
			t.Fatalf("expected ReviewAllowSameUser() true")
		}
		if cfg.ReviewAllowRebaseCarryover() {
			t.Fatalf("expected ReviewAllowRebaseCarryover() false")
		}
		if cfg.ReviewMaxRounds() != 5 {
			t.Fatalf("ReviewMaxRounds() = %d, want 5", cfg.ReviewMaxRounds())
		}
	})

	t.Run("zero_disables_volume_and_review_max_rounds_falls_back", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{
  "version": 1,
  "ui_max_changed_lines": 0,
  "max_total_changed_lines": 0,
  "max_jsx_component_lines": 0,
  "review": {
    "max_rounds": 0
  }
}`
		if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load zero values failed: %v", err)
		}
		if cfg.UIMaxChangedLines != 0 || cfg.MaxTotalChangedLines != 0 || cfg.MaxJSXComponentLines != 0 {
			t.Fatalf("expected zero volume caps, got %+v", cfg)
		}
		if cfg.ReviewMaxRounds() != 3 {
			t.Fatalf("ReviewMaxRounds() = %d, want fallback 3 when 0", cfg.ReviewMaxRounds())
		}
		if !cfg.ReviewAllowRebaseCarryover() || cfg.ReviewAllowSameUser() {
			t.Fatalf("expected unset review bools to use defaults, got %+v", cfg.Review)
		}
	})
}

func TestRejectNegativeVolumeAndReviewFields(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "negative_ui_max_changed_lines", body: `{"ui_max_changed_lines": -1}`},
		{name: "negative_max_total_changed_lines", body: `{"max_total_changed_lines": -10}`},
		{name: "negative_max_jsx_component_lines", body: `{"max_jsx_component_lines": -5}`},
		{name: "negative_review_max_rounds", body: `{"review": {"max_rounds": -1}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatalf("Load(%s) expected error, got nil", tc.name)
			}
		})
	}

	t.Run("validate_direct", func(t *testing.T) {
		for _, mut := range []func(*Config){
			func(c *Config) { c.UIMaxChangedLines = -1 },
			func(c *Config) { c.MaxTotalChangedLines = -1 },
			func(c *Config) { c.MaxJSXComponentLines = -1 },
			func(c *Config) { c.Review = &ReviewConfig{MaxRounds: -2} },
		} {
			cfg := Default()
			mut(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate() expected error for %+v", cfg)
			}
		}
	})
}
