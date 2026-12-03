package board

import (
	"path/filepath"
	"testing"
)

func TestParseRefFormatsAndConflicts(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		flagRepo string
		wantNum  int
		wantRepo string
		wantErr  bool
	}{
		{name: "bare_number", raw: "42", flagRepo: "", wantNum: 42, wantRepo: ""},
		{name: "hash_number", raw: "#42", flagRepo: "acme/demo", wantNum: 42, wantRepo: "acme/demo"},
		{name: "owner_repo_hash", raw: "acme/demo#42", flagRepo: "", wantNum: 42, wantRepo: "acme/demo"},
		{name: "pr_url", raw: "https://github.com/acme/demo/pull/42", flagRepo: "", wantNum: 42, wantRepo: "acme/demo"},
		{name: "issue_url", raw: "https://github.com/acme/demo/issues/42", flagRepo: "", wantNum: 42, wantRepo: "acme/demo"},
		{name: "issue_url_trailing_and_fragment", raw: "https://github.com/acme/demo/issues/42/#issuecomment-99", flagRepo: "", wantNum: 42, wantRepo: "acme/demo"},
		{name: "matching_flag_repo_case_insensitive", raw: "https://github.com/Acme/Demo/pull/42", flagRepo: "acme/demo", wantNum: 42, wantRepo: "acme/demo"},
		{name: "conflicting_flag_repo_url", raw: "https://github.com/other/repo/pull/42", flagRepo: "acme/demo", wantErr: true},
		{name: "conflicting_flag_repo_shorthand", raw: "other/repo#42", flagRepo: "acme/demo", wantErr: true},
		{name: "empty_ref", raw: "", flagRepo: "", wantErr: true},
		{name: "zero_ref", raw: "#0", flagRepo: "", wantErr: true},
		{name: "negative_ref", raw: "-5", flagRepo: "", wantErr: true},
		{name: "non_github_url", raw: "https://gitlab.com/acme/demo/issues/42", flagRepo: "", wantErr: true},
		{name: "unsupported_url_kind", raw: "https://github.com/acme/demo/commit/42", flagRepo: "", wantErr: true},
		{name: "invalid_flag_repo", raw: "42", flagRepo: "badrepo", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			num, repo, err := ParseRef(tc.raw, tc.flagRepo)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseRef(%q, %q) = (%d, %q, nil), want error", tc.raw, tc.flagRepo, num, repo)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRef(%q, %q) unexpected error: %v", tc.raw, tc.flagRepo, err)
			}
			if num != tc.wantNum || repo != tc.wantRepo {
				t.Fatalf("ParseRef(%q, %q) = (%d, %q), want (%d, %q)", tc.raw, tc.flagRepo, num, repo, tc.wantNum, tc.wantRepo)
			}
		})
	}
}

func TestBoardCommandsAcceptFlexibleRefs(t *testing.T) {
	_, work := setupOriginAndWorkRepo(t)
	m := &mockRunner{
		issues: []Issue{{
			Number: 20,
			Title:  "feat: support flexible refs",
			Labels: []Label{{Name: "status:ready"}},
		}},
	}

	deps, _, errBuf := makeDeps(work, m)
	if rc := RunPing([]string{"https://github.com/other/project/issues/20", "--", "hello"}, deps); rc != 0 {
		t.Fatalf("RunPing URL ref rc=%d err=%s", rc, errBuf.String())
	}
	if !m.hasCallPrefix("issue comment 20 --repo other/project") {
		t.Fatalf("expected inferred repo other/project, got calls=%+v", m.calls)
	}

	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunPause([]string{
		"other/project#20",
		"--pr", "https://github.com/other/project/pull/99",
		"--completed", "done",
		"--next", "next",
		"--verification", "ok",
		"--now", "2026-01-10T12:00:00Z",
	}, deps); rc != 0 {
		t.Fatalf("RunPause ref rc=%d err=%s", rc, errBuf.String())
	}
	if !m.hasCallPrefix("issue edit 20 --repo other/project") {
		t.Fatalf("expected inferred repo other/project in RunPause, got calls=%+v", m.calls)
	}

	// Conflicting --repo must fail with exit 2 and zero gh mutations.
	m.calls = nil
	deps, _, errBuf = makeDeps(work, m)
	if rc := RunClaim([]string{"https://github.com/other/project/issues/20", "--repo", "acme/demo", "--no-sweep"}, deps); rc != 2 {
		t.Fatalf("RunClaim repo mismatch rc=%d, want 2 (err=%s)", rc, errBuf.String())
	}
	if len(m.calls) != 0 {
		t.Fatalf("expected zero gh calls on repo conflict, got %+v", m.calls)
	}

	// Valid shorthand claim succeeds without --repo.
	deps, _, errBuf = makeDeps(filepath.Clean(work), m)
	if rc := RunClaim([]string{"acme/demo#20", "--no-sweep", "--now", "2026-01-10T12:00:00Z"}, deps); rc != 0 {
		t.Fatalf("RunClaim shorthand ref rc=%d err=%s", rc, errBuf.String())
	}
	if !m.hasCallPrefix("issue view 20 --repo acme/demo") {
		t.Fatalf("expected inferred acme/demo in RunClaim, calls=%+v", m.calls)
	}
}
