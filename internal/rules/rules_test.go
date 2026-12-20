package rules

import (
	"strconv"
	"strings"
	"testing"
)

func TestCatalogCompletenessAndMetadata(t *testing.T) {
	all := All()
	if len(all) < 90 {
		t.Fatalf("expected at least 90 catalog rules, got %d", len(all))
	}

	seen := make(map[string]bool, len(all))
	for i, r := range all {
		if strings.TrimSpace(r.ID) == "" {
			t.Fatalf("rule[%d] has empty ID", i)
		}
		key := strings.ToLower(r.ID)
		if seen[key] {
			t.Fatalf("duplicate rule ID %q", r.ID)
		}
		seen[key] = true

		if strings.TrimSpace(r.Title) == "" {
			t.Fatalf("rule %s missing Title", r.ID)
		}
		if strings.TrimSpace(r.Category) == "" {
			t.Fatalf("rule %s missing Category", r.ID)
		}
		switch r.Severity {
		case "error", "warning", "note":
		default:
			t.Fatalf("rule %s has invalid Severity %q", r.ID, r.Severity)
		}
		if score, err := strconv.ParseFloat(r.SecuritySeverity, 64); err != nil || score < 0 || score > 10 {
			t.Fatalf("rule %s has invalid SecuritySeverity %q: %v", r.ID, r.SecuritySeverity, err)
		}
		if strings.TrimSpace(r.Pack) == "" {
			t.Fatalf("rule %s missing Pack", r.ID)
		}
		if strings.TrimSpace(r.Rationale) == "" {
			t.Fatalf("rule %s missing Rationale", r.ID)
		}
		if strings.TrimSpace(r.BadExample) == "" {
			t.Fatalf("rule %s missing BadExample", r.ID)
		}
		if strings.TrimSpace(r.GoodExample) == "" {
			t.Fatalf("rule %s missing GoodExample", r.ID)
		}
		if i > 0 && strings.ToLower(all[i-1].ID) > key {
			t.Fatalf("All() not sorted deterministically at index %d: %q > %q", i, all[i-1].ID, r.ID)
		}
	}

	// Mutating returned slice must not mutate internal catalog.
	origID := all[0].ID
	all[0].ID = "MUTATED"
	if All()[0].ID != origID {
		t.Fatalf("All() returned non-defensive slice")
	}
}

func TestCatalogCoversAllExistingAndV05RuleIDs(t *testing.T) {
	required := []string{
		// gitdiff + drift
		"no-node", "git-symlink", "git-submodule", "path-safety",
		"protected-path", "held-path", "allowed-path", "max-files", "max-changed-lines", "min-version",
		// secrets
		"github-pat", "github-token", "aws-access-key", "pem-private-key",
		"lya-service-token", "slack-token", "provider-api-key", "secret-assignment", "sensitive-file",
		// universal slop + v0.5
		"SLOP-CONFLICT", "SLOP-STUB", "SLOP-SILENCE", "SLOP-TEST-SKIP", "SLOP-TEST-EMPTY",
		"SLOP-SWALLOW", "SLOP-DEBUG", "SLOP-NARRATION", "SLOP-CONFIG-WEAKEN",
		"SLOP-DUP-BLOCK", "SLOP-MEGA-FUNC", "DEP-LOCKFILE-DRIFT", "DEP-UNTRUSTED-SOURCE",
		// typescript, python, go, rust, sql-migrations, github-actions
		"TS-UNPINNED-DEP", "TS-PUBLIC-SECRET", "TS-ANY", "TS-EVAL", "TS-DANGEROUS-HTML",
		"PY-SHELL-INJECT", "PY-UNSAFE-EVAL", "PY-MUTABLE-DEFAULT", "PY-WILDCARD-IMPORT", "PY-FSTRING-SQL",
		"GO-SQL-SPRINTF", "GO-PROD-PANIC", "GO-TODO-CONTEXT", "GO-DEFAULT-HTTP",
		"RS-UNWRAP", "RS-PLACEHOLDER", "RS-UNSAFE-SAFETY",
		"SQL-MIGRATION-IMMUTABLE", "SQL-DESTRUCTIVE-DDL", "SQL-SELECT-STAR", "SQL-OFFSET-PAGINATION",
		"GHA-SCRIPT-INJECT", "GHA-PR-TARGET", "GHA-UNPINNED-ACTION",
		// php-vanilla
		"php-vanilla-config", "strict-types", "final-class", "loose-comparison", "banned-functions",
		"domain-io", "kernel-imports-module", "cross-module", "superglobals", "env-access", "clock",
		"policy-first", "sql-outside-data", "sql-interpolation", "select-star-offset",
		"migration-immutable", "migration-safety", "raw-output", "inline-script-style", "js-sinks", "css-architecture",
		// plan
		"PLAN-VERSION", "PLAN-TITLE", "PLAN-EMPTY", "PLAN-SLICE-ID", "PLAN-DUPLICATE-ID",
		"PLAN-SLICE-TYPE", "PLAN-CONTRACT-INVALID", "PLAN-ESTIMATE-NEGATIVE", "PLAN-WAVE-NEGATIVE",
		"PLAN-CYCLE", "PLAN-UNKNOWN-DEP", "PLAN-WAVE-MISMATCH", "PLAN-TOO-LARGE",
		"PLAN-TOO-COARSE", "PLAN-MICRO-SLICE", "PLAN-MISSING-TESTS", "PLAN-WAVE-COLLISION",
	}
	for _, id := range required {
		if _, ok := Lookup(id); !ok {
			t.Fatalf("missing rule %q in catalog", id)
		}
	}
}

func TestLookupCaseInsensitiveAndTrimmed(t *testing.T) {
	cases := []struct {
		query  string
		wantID string
		wantOK bool
	}{
		{"GO-PROD-PANIC", "GO-PROD-PANIC", true},
		{"  go-prod-panic \t", "GO-PROD-PANIC", true},
		{"SENSITIVE-FILE", "sensitive-file", true},
		{"SECRET-PATTERN", "secret-assignment", true},
		{"slop-dup-block", "SLOP-DUP-BLOCK", true},
		{"", "", false},
		{"   ", "", false},
		{"DOES-NOT-EXIST", "", false},
	}
	for _, tc := range cases {
		got, ok := Lookup(tc.query)
		if ok != tc.wantOK {
			t.Fatalf("Lookup(%q) ok=%v, want %v", tc.query, ok, tc.wantOK)
		}
		if ok && got.ID != tc.wantID {
			t.Fatalf("Lookup(%q) ID=%q, want %q", tc.query, got.ID, tc.wantID)
		}
	}
}

func TestFilterByPackAndCategory(t *testing.T) {
	if len(Filter("", "")) != len(All()) {
		t.Fatalf("Filter(\"\", \"\") should return all rules")
	}

	goRules := Filter("go", "")
	if len(goRules) != 4 {
		t.Fatalf("expected 4 go rules, got %d", len(goRules))
	}
	aliasGo := Filter("  GOLANG ", "")
	if len(aliasGo) != len(goRules) {
		t.Fatalf("alias filter golang returned %d rules, want %d", len(aliasGo), len(goRules))
	}

	ghaCI := Filter("gha", "CI")
	if len(ghaCI) != 3 {
		t.Fatalf("expected 3 github-actions ci rules, got %d", len(ghaCI))
	}

	phpArch := Filter("phpvanilla", "architecture")
	if len(phpArch) == 0 {
		t.Fatalf("expected php-vanilla architecture rules")
	}
	for _, r := range phpArch {
		if r.Pack != "php-vanilla" || r.Category != "architecture" {
			t.Fatalf("unexpected rule in filtered result: %+v", r)
		}
	}

	none := Filter("nonexistent-pack", "")
	if none == nil || len(none) != 0 {
		t.Fatalf("expected non-nil empty slice for unmatched filter, got %#v", none)
	}
}
