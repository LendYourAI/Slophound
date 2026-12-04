package slop

import (
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

func TestDepLockfileDrift(t *testing.T) {
	cases := []struct {
		name         string
		entries      []gitdiff.Entry
		tracked      []string
		added        []gitdiff.AddedLine
		wantFindings int
	}{
		{
			name:         "package_json_with_tracked_npm_lock_drift",
			entries:      []gitdiff.Entry{{Status: "M", Path: "apps/web/package.json"}},
			tracked:      []string{"apps/web/package.json", "apps/web/package-lock.json"},
			added:        []gitdiff.AddedLine{{Path: "apps/web/package.json", Line: 12, Text: `    "lodash": "^4.17.21"`}},
			wantFindings: 1,
		},
		{
			name: "package_json_with_pnpm_lock_updated_ok",
			entries: []gitdiff.Entry{
				{Status: "M", Path: "package.json"},
				{Status: "M", Path: "pnpm-lock.yaml"},
			},
			tracked:      []string{"package.json", "pnpm-lock.yaml"},
			wantFindings: 0,
		},
		{
			name:         "cargo_toml_with_tracked_cargo_lock_drift",
			entries:      []gitdiff.Entry{{Status: "M", Path: "Cargo.toml"}},
			tracked:      []string{"Cargo.toml", "Cargo.lock"},
			wantFindings: 1,
		},
		{
			name:         "pyproject_with_tracked_uv_lock_drift",
			entries:      []gitdiff.Entry{{Status: "M", Path: "pyproject.toml"}},
			tracked:      []string{"pyproject.toml", "uv.lock"},
			wantFindings: 1,
		},
		{
			name:         "composer_json_with_tracked_composer_lock_drift",
			entries:      []gitdiff.Entry{{Status: "M", Path: "composer.json"}},
			tracked:      []string{"composer.json", "composer.lock"},
			wantFindings: 1,
		},
		{
			name:         "go_mod_with_tracked_go_sum_drift",
			entries:      []gitdiff.Entry{{Status: "M", Path: "go.mod"}},
			tracked:      []string{"go.mod", "go.sum"},
			wantFindings: 1,
		},
		{
			name:         "repo_without_tracked_lockfile_skipped",
			entries:      []gitdiff.Entry{{Status: "M", Path: "go.mod"}},
			tracked:      []string{"go.mod", "cmd/app/main.go"},
			wantFindings: 0,
		},
		{
			name:         "other_dir_lockfile_does_not_trigger",
			entries:      []gitdiff.Entry{{Status: "M", Path: "pkg/a/package.json"}},
			tracked:      []string{"pkg/a/package.json", "pkg/b/package-lock.json"},
			wantFindings: 0,
		},
		{
			name:         "testdata_manifest_skipped",
			entries:      []gitdiff.Entry{{Status: "M", Path: "internal/slop/testdata/package.json"}},
			tracked:      []string{"internal/slop/testdata/package.json", "internal/slop/testdata/package-lock.json"},
			wantFindings: 0,
		},
		{
			name:         "deleted_manifest_skipped",
			entries:      []gitdiff.Entry{{Status: "D", Path: "package.json"}},
			tracked:      []string{"package.json", "package-lock.json"},
			wantFindings: 0,
		},
		{
			name:    "suppressed_lockfile_drift",
			entries: []gitdiff.Entry{{Status: "M", Path: "Cargo.toml"}},
			tracked: []string{"Cargo.toml", "Cargo.lock"},
			added: []gitdiff.AddedLine{
				{Path: "Cargo.toml", Line: 5, Text: "# slophound-ignore: DEP-LOCKFILE-DRIFT metadata-only bump"},
				{Path: "Cargo.toml", Line: 6, Text: `description = "updated"`},
			},
			wantFindings: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &gitdiff.DiffResult{
				Entries:      tc.entries,
				TrackedPaths: tc.tracked,
				AddedLines:   tc.added,
			}
			got := filterFindingsByRule(Scan(res), "DEP-LOCKFILE-DRIFT")
			if len(got) != tc.wantFindings {
				t.Fatalf("got %d DEP-LOCKFILE-DRIFT findings, want %d: %+v", len(got), tc.wantFindings, got)
			}
		})
	}
}

func TestDepUntrustedSource(t *testing.T) {
	bad := []gitdiff.AddedLine{
		{Path: "package.json", Line: 10, Text: `    "bad-http": "http://registry.example.org/pkg.json",`},
		{Path: "package.json", Line: 11, Text: `    "bad-tgz": "https://cdn.example.org/evil-1.0.0.tgz",`},
		{Path: "package.json", Line: 12, Text: `    "bad-git": "git+https://github.com/org/repo.git#main",`},
		{Path: "package.json", Line: 13, Text: `    "bad-git-ssh": "git+ssh://git@github.com/org/repo.git",`},
		{Path: "package.json", Line: 14, Text: `    "bad-git-proto": "git://github.com/org/repo.git#v1.2.3",`},
		{Path: "requirements-dev.txt", Line: 3, Text: `mylib @ https://files.example.org/mylib-0.1.tar.gz`},
		{Path: "requirements.txt", Line: 4, Text: `git+https://github.com/org/lib.git@main`},
		{Path: "pyproject.toml", Line: 9, Text: `  "dep @ https://example.org/dep.zip",`},
		{Path: "composer.json", Line: 7, Text: `    "url": "http://satis.example.org/packages.json"`},
		{Path: "go.mod", Line: 6, Text: `replace example.com/mod => http://mirror.example.org/mod v1.0.0`},
		{Path: "Cargo.toml", Line: 12, Text: `foo = { url = "https://example.org/foo.tar.gz" }`},
	}

	gotBad := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: bad}), "DEP-UNTRUSTED-SOURCE")
	if len(gotBad) != len(bad) {
		t.Fatalf("got %d DEP-UNTRUSTED-SOURCE findings, want %d: %+v", len(gotBad), len(bad), gotBad)
	}

	clean := []gitdiff.AddedLine{
		// Pinned 40-hex commit SHA is allowed.
		{Path: "package.json", Line: 10, Text: `    "pinned-git": "git+https://github.com/org/repo.git#0123456789abcdef0123456789abcdef01234567",`},
		{Path: "requirements.txt", Line: 2, Text: `pinned @ git+https://github.com/org/repo.git#0123456789abcdef0123456789abcdef01234567`},
		// Harmless metadata/schema/comment lines must not false-trigger.
		{Path: "package.json", Line: 2, Text: `  "$schema": "http://json-schema.org/draft-07/schema#",`},
		{Path: "package.json", Line: 3, Text: `  "homepage": "http://example.org/docs",`},
		{Path: "package.json", Line: 4, Text: `  "description": "See http://example.org for usage",`},
		{Path: "composer.json", Line: 4, Text: `  "license": "http://spdx.org/licenses/MIT.html",`},
		{Path: "pyproject.toml", Line: 1, Text: `# Upstream guide: http://example.org/guide.tar.gz`},
		{Path: "requirements.txt", Line: 1, Text: `# Mirror docs: http://example.org/simple`},
		{Path: "requirements.txt", Line: 3, Text: `requests==2.32.3 # see http://example.org`},
		{Path: "go.mod", Line: 3, Text: `// mirror note: http://example.org`},
		{Path: "Cargo.toml", Line: 5, Text: `homepage = "http://crates.example.org"`},
		// Testdata and docs paths excluded.
		{Path: "internal/slop/testdata/package.json", Line: 1, Text: `  "x": "http://evil.example.org/a.tgz"`},
		{Path: "docs/deps.md", Line: 1, Text: `package.json: "http://evil.example.org/a.tgz"`},
		// Suppressed line.
		{Path: "requirements.txt", Line: 8, Text: `# slophound-ignore: DEP-UNTRUSTED-SOURCE internal airgapped artifact`},
		{Path: "requirements.txt", Line: 9, Text: `internal @ https://artifacts.internal.local/pkg.tar.gz`},
	}

	gotClean := filterFindingsByRule(Scan(&gitdiff.DiffResult{AddedLines: clean}), "DEP-UNTRUSTED-SOURCE")
	if len(gotClean) != 0 {
		t.Fatalf("expected 0 DEP-UNTRUSTED-SOURCE findings on clean/pinned/metadata/suppressed lines, got %+v", gotClean)
	}
}
