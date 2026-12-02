package all

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultRegistryLookupAndDetect(t *testing.T) {
	reg := DefaultRegistry()

	wantNames := []string{"go", "python", "rust", "typescript"}
	if got := reg.Names(); !reflect.DeepEqual(got, wantNames) {
		t.Fatalf("Names() = %v, want %v", got, wantNames)
	}

	if p, ok := reg.Lookup("golang"); !ok || p.Name() != "go" {
		t.Fatalf("Lookup(golang) = (%v, %v), want go pack", p, ok)
	}
	if _, ok := reg.Lookup("unknown"); ok {
		t.Fatalf("expected Lookup(unknown) to return false")
	}

	dir := t.TempDir()
	for _, marker := range []string{"go.mod", "Cargo.toml", "tsconfig.json", "requirements.txt"} {
		if err := os.WriteFile(filepath.Join(dir, marker), []byte(""), 0o644); err != nil {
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
}
