package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestHygieneConfigDefaultsOverridesAndValidation(t *testing.T) {
	def := Default()
	if def.TestHygieneWarnTestFiles() != 0 {
		t.Fatalf("default TestHygieneWarnTestFiles = %d, want 0", def.TestHygieneWarnTestFiles())
	}
	if def.TestHygieneWarnRatio() != DefaultWarnTestToSourceRatio {
		t.Fatalf("default TestHygieneWarnRatio = %v, want %v", def.TestHygieneWarnRatio(), DefaultWarnTestToSourceRatio)
	}
	if def.TestHygieneWarnRegressionFiles() != DefaultWarnRegressionFiles {
		t.Fatalf("default TestHygieneWarnRegressionFiles = %d, want %d", def.TestHygieneWarnRegressionFiles(), DefaultWarnRegressionFiles)
	}

	dir := t.TempDir()
	raw := `{"version":1,"test_hygiene":{"warn_test_files":80,"warn_test_to_source_ratio":1.75,"warn_regression_files":0}}`
	if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load custom test_hygiene: %v", err)
	}
	if cfg.TestHygieneWarnTestFiles() != 80 || cfg.TestHygieneWarnRatio() != 1.75 || cfg.TestHygieneWarnRegressionFiles() != 0 {
		t.Fatalf("unexpected custom test_hygiene: files=%d ratio=%v reg=%d",
			cfg.TestHygieneWarnTestFiles(), cfg.TestHygieneWarnRatio(), cfg.TestHygieneWarnRegressionFiles())
	}

	for _, bad := range []struct {
		json string
		want string
	}{
		{`{"version":1,"test_hygiene":{"warn_test_files":-1}}`, "warn_test_files"},
		{`{"version":1,"test_hygiene":{"warn_test_to_source_ratio":-0.5}}`, "warn_test_to_source_ratio"},
		{`{"version":1,"test_hygiene":{"warn_regression_files":-2}}`, "warn_regression_files"},
	} {
		badDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(badDir, ".slophound.json"), []byte(bad.json), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Load(badDir)
		if err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Fatalf("Load(%s) err=%v, want error mentioning %q", bad.json, err, bad.want)
		}
	}

	// Direct programmatic Config.Validate() must enforce the same non-negative invariants.
	negInt := -1
	negFloat := -0.1
	for _, tc := range []struct {
		th   *TestHygieneConfig
		want string
	}{
		{&TestHygieneConfig{WarnTestFiles: &negInt}, "warn_test_files"},
		{&TestHygieneConfig{WarnTestToSourceRatio: &negFloat}, "warn_test_to_source_ratio"},
		{&TestHygieneConfig{WarnRegressionFiles: &negInt}, "warn_regression_files"},
	} {
		c := Default()
		c.TestHygiene = tc.th
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Config.Validate(%+v) err=%v, want %q", tc.th, err, tc.want)
		}
	}
}
