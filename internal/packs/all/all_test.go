package all

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultRegistryLookupAndDetect(t *testing.T) {
	reg := DefaultRegistry()

	wantNames := []string{"github-actions", "go", "php-vanilla", "python", "rust", "sql-migrations", "typescript"}
	if got := reg.Names(); !reflect.DeepEqual(got, wantNames) {
		t.Fatalf("Names() = %v, want %v", got, wantNames)
	}

	if p, ok := reg.Lookup("golang"); !ok || p.Name() != "go" {
		t.Fatalf("Lookup(golang) = (%v, %v), want go pack", p, ok)
	}
	if p, ok := reg.Lookup("phpvanilla"); !ok || p.Name() != "php-vanilla" {
		t.Fatalf("Lookup(phpvanilla) = (%v, %v), want php-vanilla pack", p, ok)
	}
	if p, ok := reg.Lookup("sql"); !ok || p.Name() != "sql-migrations" {
		t.Fatalf("Lookup(sql) = (%v, %v), want sql-migrations pack", p, ok)
	}
	if p, ok := reg.Lookup("gha"); !ok || p.Name() != "github-actions" {
		t.Fatalf("Lookup(gha) = (%v, %v), want github-actions pack", p, ok)
	}
	if _, ok := reg.Lookup("unknown"); ok {
		t.Fatalf("expected Lookup(unknown) to return false")
	}

	dir := t.TempDir()
	for _, marker := range []string{"go.mod", "Cargo.toml", "tsconfig.json", "requirements.txt", "composer.json", "guardrails.config.php", "migrations/0001_init.sql", ".github/workflows/ci.yml"} {
		full := filepath.Join(dir, filepath.FromSlash(marker))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	detected := reg.Detect(dir)
	var gotDetected []string
	for _, p := range detected {
		gotDetected = append(gotDetected, p.Name())
	}
	if !reflect.DeepEqual(gotDetected, wantNames) {
		t.Fatalf("Detect() = %v, want %v", gotDetected, wantNames)
	}

	// composer.json without zero-framework markers should not detect php-vanilla.
	composerOnly := t.TempDir()
	if err := os.WriteFile(filepath.Join(composerOnly, "composer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := reg.Detect(composerOnly); len(got) != 0 {
		t.Fatalf("expected no packs detected for bare composer.json, got %v", got)
	}
}
