package phpvanilla

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadLegacyPHPConfigAndSlophoundJSON(t *testing.T) {
	dir := t.TempDir()
	rawLegacy, err := os.ReadFile(filepath.Join("testdata", "legacy_config.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "guardrails.config.php"), rawLegacy, 0o644); err != nil {
		t.Fatalf("write guardrails.config.php: %v", err)
	}

	slophoundJSON := `{
  "version": 1,
  "packs": ["php-vanilla"],
  "php_vanilla": {
    "enabled": true,
    "checks": ["cross-module", "final-class"],
    "exceptions_path": "guardrails.exceptions"
  }
}`
	if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(slophoundJSON), 0o644); err != nil {
		t.Fatalf("write .slophound.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "guardrails.exceptions"), []byte("# ok\n"), 0o644); err != nil {
		t.Fatalf("write guardrails.exceptions: %v", err)
	}

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.Namespaces.Root != `Custom\` || cfg.Namespaces.Kernel != `Custom\Kernel\` || cfg.Namespaces.Modules != `Custom\Modules\` {
		t.Fatalf("unexpected namespaces: %+v", cfg.Namespaces)
	}
	if !reflect.DeepEqual(cfg.DependsOn["Billing"], []string{"Auth"}) {
		t.Fatalf("unexpected dependsOn: %+v", cfg.DependsOn)
	}
	if !reflect.DeepEqual(cfg.SelectedChecks, []string{"cross-module", "final-class"}) {
		t.Fatalf("unexpected SelectedChecks: %v", cfg.SelectedChecks)
	}
	if cfg.Enabled == nil || !*cfg.Enabled {
		t.Fatalf("expected Enabled=true")
	}
}

func TestParsePHPConfigRejectsInvalidSyntax(t *testing.T) {
	cases := []string{
		`<?php return "not-an-array";`,
		`<?php return ['a' => ];`,
		`<?php $x = 1;`,
	}
	for _, raw := range cases {
		if _, err := ParsePHPConfigArray(raw); err == nil {
			t.Fatalf("expected error parsing invalid PHP config: %s", raw)
		}
	}
}

func TestExceptionsValidAndMalformed(t *testing.T) {
	reg, err := ParseExceptions("# comment\n\n./src/Legacy.php:1-5 final-class #12: temporary adapter\n", "guardrails.exceptions")
	if err != nil {
		t.Fatalf("ParseExceptions failed: %v", err)
	}
	if !reg.IsSuppressed("src/Legacy.php", "final-class", 3) {
		t.Fatalf("expected src/Legacy.php:3 final-class to be suppressed")
	}
	if reg.IsSuppressed("src/Legacy.php", "final-class", 6) {
		t.Fatalf("expected line 6 outside range 1-5 not to be suppressed")
	}
	if reg.IsSuppressed("src/Legacy.php", "strict-types", 3) {
		t.Fatalf("expected different check not to be suppressed")
	}

	if _, err := ParseExceptions("src/Bad.php missing range and ref\n", "guardrails.exceptions"); err == nil {
		t.Fatalf("expected error on malformed exceptions line")
	} else if !strings.Contains(err.Error(), "guardrails.exceptions") {
		t.Fatalf("expected guardrails.exceptions in error, got %v", err)
	}

	if _, err := ParseExceptions("src/Bad.php:10-5 final-class #12: inverted range\n", "guardrails.exceptions"); err == nil {
		t.Fatalf("expected error on inverted line range")
	}
}
