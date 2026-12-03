package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSemver(t *testing.T) {
	valid := []struct {
		in   string
		want Semver
	}{
		{"0.4.0", Semver{0, 4, 0, ""}},
		{"v0.4.0", Semver{0, 4, 0, ""}},
		{" 1.2.3-rc.1 ", Semver{1, 2, 3, "rc.1"}},
		{"v2.10.0-alpha.beta+exp.sha", Semver{2, 10, 0, "alpha.beta"}},
		{"0.0.0", Semver{0, 0, 0, ""}},
	}
	for _, tc := range valid {
		got, err := ParseSemver(tc.in)
		if err != nil {
			t.Fatalf("ParseSemver(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseSemver(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"v",
		"0.4",
		"0.4.0.1",
		"01.2.3",
		"0.4.0-",
		"0.4.0+",
		"0.4.0-01",
		"abc.def.ghi",
		"-1.0.0",
	}
	for _, in := range invalid {
		if _, err := ParseSemver(in); err == nil {
			t.Fatalf("ParseSemver(%q) expected error, got nil", in)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.4.0", "0.4.0", 0},
		{"v0.4.0", "0.4.0", 0},
		{"0.3.1", "0.4.0", -1},
		{"0.4.1", "0.4.0", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.4.0-rc.1", "0.4.0", -1},
		{"0.4.0", "0.4.0-rc.1", 1},
		{"0.4.0-alpha.1", "0.4.0-alpha.beta", -1},
		{"0.4.0-rc.2", "0.4.0-rc.10", -1},
		{"0.4.0-rc.1", "0.4.0-rc.1.1", -1},
	}
	for _, tc := range cases {
		sa, err := ParseSemver(tc.a)
		if err != nil {
			t.Fatalf("ParseSemver(%q): %v", tc.a, err)
		}
		sb, err := ParseSemver(tc.b)
		if err != nil {
			t.Fatalf("ParseSemver(%q): %v", tc.b, err)
		}
		if got := CompareSemver(sa, sb); got != tc.want {
			t.Fatalf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckMinVersion(t *testing.T) {
	if err := CheckMinVersion("0.3.1", ""); err != nil {
		t.Fatalf("empty min_version should pass: %v", err)
	}
	if err := CheckMinVersion("dev", "0.9.0"); err != nil {
		t.Fatalf("dev version should bypass min_version: %v", err)
	}
	if err := CheckMinVersion("0.4.0", "0.4.0"); err != nil {
		t.Fatalf("equal version should pass: %v", err)
	}
	if err := CheckMinVersion("0.5.0", "v0.4.0"); err != nil {
		t.Fatalf("newer version should pass: %v", err)
	}
	if err := CheckMinVersion("0.3.1", "0.4.0"); err == nil {
		t.Fatalf("older version should fail min_version")
	} else if !strings.Contains(err.Error(), "below required min_version") {
		t.Fatalf("unexpected error message: %v", err)
	}
	if err := CheckMinVersion("0.4.0-rc.1", "0.4.0"); err == nil {
		t.Fatalf("prerelease should be below release min_version")
	}
}

func TestLoadMinVersionValidation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".slophound.json")

	if err := os.WriteFile(cfgPath, []byte(`{"version":1,"min_version":"v0.4.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load valid min_version failed: %v", err)
	}
	if cfg.MinVersion != "v0.4.0" {
		t.Fatalf("MinVersion = %q, want v0.4.0", cfg.MinVersion)
	}

	if err := os.WriteFile(cfgPath, []byte(`{"version":1,"min_version":""}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatalf("expected error for empty min_version")
	}

	if err := os.WriteFile(cfgPath, []byte(`{"version":1,"min_version":"not-semver"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatalf("expected error for invalid min_version")
	}
}
