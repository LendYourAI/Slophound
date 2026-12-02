#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
SLOPHOUND_BIN="$ROOT_DIR/bin/slophound"

TMP_ROOT=$(mktemp -d)
TMP_ROOT_HOST=$TMP_ROOT
if command -v cygpath >/dev/null 2>&1; then
  TMP_ROOT_HOST=$(cygpath -m -- "$TMP_ROOT")
fi
trap 'rm -rf -- "$TMP_ROOT"' EXIT

PASS_COUNT=0
FAIL_COUNT=0

pass() {
  PASS_COUNT=$((PASS_COUNT + 1))
  printf '[PASS] %s\n' "$1"
}

fail() {
  FAIL_COUNT=$((FAIL_COUNT + 1))
  printf '[FAIL] %s: %s\n' "$1" "$2" >&2
}

init_test_repo() {
  repo_path=$1
  mkdir -p -- "$repo_path"
  (
    cd -- "$repo_path"
    git init -q
    git config user.name "Slophound Test"
    git config user.email "test@slophound.local"
    git checkout -b main -q 2>/dev/null || git checkout -q main
  )
}

commit_all() {
  repo_path=$1
  msg=$2
  (
    cd -- "$repo_path"
    git add -A
    git commit -q -m "$msg"
  )
}

# 1. I1: Renaming a protected file (protected/secret.txt -> src/innocent.txt) fails on previous_filename.
RENAME_REPO="$TMP_ROOT_HOST/repo-i1-rename"
init_test_repo "$RENAME_REPO"
mkdir -p -- "$RENAME_REPO/protected" "$RENAME_REPO/src"
cat >"$RENAME_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": ["protected/**"],
  "held_paths": ["**/*.lock"]
}
EOF
printf 'sensitive rule\n' >"$RENAME_REPO/protected/secret.txt"
printf 'base\n' >"$RENAME_REPO/src/base.txt"
commit_all "$RENAME_REPO" "chore: base"
(
  cd -- "$RENAME_REPO"
  git checkout -q -b feat/1-rename-bypass
  git mv -- "protected/secret.txt" "src/innocent.txt"
  git commit -q -m "feat: try rename bypass"
)
set +e
rename_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$RENAME_REPO" --base main --head HEAD 2>&1)
rename_rc=$?
set -e
if [ "$rename_rc" -eq 1 ] && printf '%s' "$rename_out" | grep -q 'protected/secret.txt'; then
  pass "i1_rename_protected_file_to_allowed_fails_on_previous_filename"
else
  fail "i1_rename_protected_file_to_allowed_fails_on_previous_filename" "rc=$rename_rc out=$rename_out"
fi

# 1b. I1: Copying a protected file into an allowed directory also fails on previous_filename.
COPY_REPO="$TMP_ROOT_HOST/repo-i1-copy"
init_test_repo "$COPY_REPO"
mkdir -p -- "$COPY_REPO/protected" "$COPY_REPO/src"
cat >"$COPY_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": ["protected/**"],
  "held_paths": []
}
EOF
printf 'line 1\nline 2\nline 3\nline 4\nline 5\n' >"$COPY_REPO/protected/key.txt"
commit_all "$COPY_REPO" "chore: base"
(
  cd -- "$COPY_REPO"
  git checkout -q -b feat/2-copy-bypass
  cp -- "protected/key.txt" "src/copied.txt"
  git add -- "src/copied.txt"
  git commit -q -m "feat: copy protected file"
)
set +e
copy_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$COPY_REPO" --base main --head HEAD 2>&1)
copy_rc=$?
set -e
if [ "$copy_rc" -eq 1 ] && printf '%s' "$copy_out" | grep -q 'protected/key.txt'; then
  pass "i1_copy_protected_file_to_allowed_fails_on_previous_filename"
else
  fail "i1_copy_protected_file_to_allowed_fails_on_previous_filename" "rc=$copy_rc out=$copy_out"
fi

# 2. I2: Git symlink (120000) and submodule (160000) are rejected.
SYM_REPO="$TMP_ROOT_HOST/repo-i2-symlink"
init_test_repo "$SYM_REPO"
mkdir -p -- "$SYM_REPO/src"
cat >"$SYM_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": [".github/workflows/**"],
  "held_paths": []
}
EOF
printf 'ok\n' >"$SYM_REPO/src/ok.txt"
commit_all "$SYM_REPO" "chore: base"
(
  cd -- "$SYM_REPO"
  target_blob=$(printf '.github/workflows/ci.yml' | git hash-object -w --stdin)
  git update-index --add --cacheinfo 120000 "$target_blob" "src/evil-link"
)
set +e
sym_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SYM_REPO" --staged 2>&1)
sym_rc=$?
set -e
if [ "$sym_rc" -eq 1 ] && printf '%s' "$sym_out" | grep -q '120000'; then
  pass "i2_rejects_git_symlink_120000"
else
  fail "i2_rejects_git_symlink_120000" "rc=$sym_rc out=$sym_out"
fi

SUBMOD_REPO="$TMP_ROOT_HOST/repo-i2-submodule"
init_test_repo "$SUBMOD_REPO"
mkdir -p -- "$SUBMOD_REPO/src"
cat >"$SUBMOD_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf 'ok\n' >"$SUBMOD_REPO/src/ok.txt"
commit_all "$SUBMOD_REPO" "chore: base"
(
  cd -- "$SUBMOD_REPO"
  head_sha=$(git rev-parse HEAD)
  git update-index --add --cacheinfo 160000 "$head_sha" "src/submod"
)
set +e
sub_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SUBMOD_REPO" --staged 2>&1)
sub_rc=$?
set -e
if [ "$sub_rc" -eq 1 ] && printf '%s' "$sub_out" | grep -q '160000'; then
  pass "i2_rejects_git_submodule_160000"
else
  fail "i2_rejects_git_submodule_160000" "rc=$sub_rc out=$sub_out"
fi

# 3. I3: Secret scanner detects all secret classes without echoing secret values.
SECRET_REPO="$TMP_ROOT_HOST/repo-i3-secrets"
init_test_repo "$SECRET_REPO"
mkdir -p -- "$SECRET_REPO/src"
cat >"$SECRET_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf 'base\n' >"$SECRET_REPO/src/config.txt"
commit_all "$SECRET_REPO" "chore: base"

tok_ghp="ghp_""AbCdEfGhIjKlMnOpQrStUvWxYz123456"
tok_pat="github_pat_""11AA22BB33CC44DD55EE66FF778899"
tok_aws="AKIA""1234567890ABCDEF"
tok_pem="-----BEGIN RSA ""PRIVATE KEY-----"
tok_lya="lya_at_""AbCdEfGhIjKlMnOpQrStUv99"
tok_sk="sk-""AbCdEfGhIjKlMnOpQrStUvWx12"
tok_xox="xoxb-""1234567890-AbCdEfGhIjKl"
tok_assign_val="SuperSecretTokenValue987654"

check_secret_case() {
  case_name=$1
  payload_line=$2
  leak_needle=$3
  (
    cd -- "$SECRET_REPO"
    git checkout -q -f main
    printf '%s\n' "$payload_line" >"src/config.txt"
    git add -- "src/config.txt"
  )
  set +e
  sec_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SECRET_REPO" --staged 2>&1)
  sec_rc=$?
  set -e
  if [ "$sec_rc" -eq 1 ] \
    && printf '%s' "$sec_out" | grep -q 'potential secret detected' \
    && ! printf '%s' "$sec_out" | grep -Fq -- "$leak_needle"; then
    pass "$case_name"
  else
    fail "$case_name" "rc=$sec_rc leaked=$(printf '%s' "$sec_out" | grep -Fq -- "$leak_needle" && echo yes || echo no) out=$sec_out"
  fi
}

check_secret_case "i3_detects_ghp_without_echoing" "GH=$tok_ghp" "$tok_ghp"
check_secret_case "i3_detects_github_pat_without_echoing" "PAT=$tok_pat" "$tok_pat"
check_secret_case "i3_detects_aws_akia_without_echoing" "AWS=$tok_aws" "$tok_aws"
check_secret_case "i3_detects_pem_key_without_echoing" "$tok_pem" "$tok_pem"
check_secret_case "i3_detects_lya_token_without_echoing" "LYA=$tok_lya" "$tok_lya"
check_secret_case "i3_detects_sk_provider_key_without_echoing" "OPENAI=$tok_sk" "$tok_sk"
check_secret_case "i3_detects_slack_token_without_echoing" "SLACK=$tok_xox" "$tok_xox"
check_secret_case "i3_detects_secret_assignment_without_echoing" "api_key = \"$tok_assign_val\"" "$tok_assign_val"

# 3b. Placeholder secret assignments and normal prose with task- prefix do NOT false-positive.
(
  cd -- "$SECRET_REPO"
  git checkout -q -f main
  cat >"src/config.txt" <<'EOF'
api_key = "example_changeme_placeholder"
note = "task-123456789012345678901234"
EOF
  git add -- "src/config.txt"
)
set +e
placeholder_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SECRET_REPO" --staged 2>&1)
placeholder_rc=$?
set -e
if [ "$placeholder_rc" -eq 0 ]; then
  pass "i3_ignores_placeholder_assignments_and_non_secret_hyphens"
else
  fail "i3_ignores_placeholder_assignments_and_non_secret_hyphens" "rc=$placeholder_rc out=$placeholder_out"
fi

# 4. I4: Filenames with spaces and leading dashes work safely without flag injection.
SPACE_REPO="$TMP_ROOT_HOST/repo-i4-names"
init_test_repo "$SPACE_REPO"
mkdir -p -- "$SPACE_REPO/src"
cat >"$SPACE_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": ["protected/**"],
  "held_paths": []
}
EOF
printf 'init\n' >"$SPACE_REPO/src/init.txt"
commit_all "$SPACE_REPO" "chore: base"
(
  cd -- "$SPACE_REPO"
  git checkout -q -b feat/4-special-names
  printf 'hello world\n' >"src/my file.txt"
  printf 'leading dash safe\n' >"src/-dash.txt"
  git add -- "src/my file.txt" "src/-dash.txt"
  git commit -q -m "feat: add files with space and leading dash"
)
set +e
space_ok_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SPACE_REPO" --base main --head HEAD 2>&1)
space_ok_rc=$?
set -e
if [ "$space_ok_rc" -eq 0 ]; then
  pass "i4_allows_spaces_and_leading_dashes_in_allowed_paths"
else
  fail "i4_allows_spaces_and_leading_dashes_in_allowed_paths" "rc=$space_ok_rc out=$space_ok_out"
fi

(
  cd -- "$SPACE_REPO"
  printf 'outside allowed\n' >"./-outside-dash.txt"
  git add -- "./-outside-dash.txt"
)
set +e
dash_bad_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SPACE_REPO" --staged 2>&1)
dash_bad_rc=$?
set -e
if [ "$dash_bad_rc" -eq 1 ] && printf '%s' "$dash_bad_out" | grep -Fq -- '-outside-dash.txt'; then
  pass "i4_rejects_unallowed_leading_dash_file_safely"
else
  fail "i4_rejects_unallowed_leading_dash_file_safely" "rc=$dash_bad_rc out=$dash_bad_out"
fi

# 5. held_paths (composer.json, foo.lock) and no_node (package.json, node_modules/x.js) fail cleanly.
HELD_REPO="$TMP_ROOT_HOST/repo-held-node"
init_test_repo "$HELD_REPO"
mkdir -p -- "$HELD_REPO/src"
cat >"$HELD_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["**"],
  "protected_paths": [],
  "held_paths": ["**/*.lock", "**/composer.json"]
}
EOF
printf 'ok\n' >"$HELD_REPO/src/ok.txt"
commit_all "$HELD_REPO" "chore: base"

for held_file in "composer.json" "foo.lock" "sub/bar.lock"; do
  (
    cd -- "$HELD_REPO"
    git checkout -q -f main
    git clean -fdq
    mkdir -p -- "$(dirname -- "$held_file")"
    printf 'held\n' >"$held_file"
    git add -- "$held_file"
  )
  set +e
  held_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$HELD_REPO" --staged 2>&1)
  held_rc=$?
  set -e
  if [ "$held_rc" -eq 1 ] && printf '%s' "$held_out" | grep -Fq -- "$held_file"; then
    pass "held_path_rejected_$held_file"
  else
    fail "held_path_rejected_$held_file" "rc=$held_rc out=$held_out"
  fi
done

for node_file in "package.json" "package-lock.json" "node_modules/x.js"; do
  (
    cd -- "$HELD_REPO"
    git checkout -q -f main
    git clean -fdq
    mkdir -p -- "$(dirname -- "$node_file")"
    printf '{"name":"bad"}\n' >"$node_file"
    git add -- "$node_file"
  )
  set +e
  node_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$HELD_REPO" --staged 2>&1)
  node_rc=$?
  set -e
  if [ "$node_rc" -eq 1 ] && printf '%s' "$node_out" | grep -q 'no-node'; then
    pass "no_node_rejected_$node_file"
  else
    fail "no_node_rejected_$node_file" "rc=$node_rc out=$node_out"
  fi
done

# 6. max_files and max_changed_lines enforcement.
LIMIT_REPO="$TMP_ROOT_HOST/repo-limits"
init_test_repo "$LIMIT_REPO"
mkdir -p -- "$LIMIT_REPO/src"
cat >"$LIMIT_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "max_files": 2,
  "max_changed_lines": 5,
  "allowed_paths": ["src/**"],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf '0\n' >"$LIMIT_REPO/src/f1.txt"
commit_all "$LIMIT_REPO" "chore: base"

(
  cd -- "$LIMIT_REPO"
  printf 'a\n' >"src/f1.txt"
  printf 'b\n' >"src/f2.txt"
  printf 'c\n' >"src/f3.txt"
  git add -- "src/f1.txt" "src/f2.txt" "src/f3.txt"
)
set +e
mf_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$LIMIT_REPO" --staged 2>&1)
mf_rc=$?
set -e
if [ "$mf_rc" -eq 1 ] && printf '%s' "$mf_out" | grep -q 'max_files'; then
  pass "enforces_max_files_limit"
else
  fail "enforces_max_files_limit" "rc=$mf_rc out=$mf_out"
fi

(
  cd -- "$LIMIT_REPO"
  git reset -q HEAD -- .
  git checkout -q -- src/f1.txt
  rm -f -- src/f2.txt src/f3.txt
  printf '1\n2\n3\n4\n5\n6\n' >"src/f1.txt"
  git add -- "src/f1.txt"
)
set +e
ml_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$LIMIT_REPO" --staged 2>&1)
ml_rc=$?
set -e
if [ "$ml_rc" -eq 1 ] && printf '%s' "$ml_out" | grep -q 'max_changed_lines'; then
  pass "enforces_max_changed_lines_limit"
else
  fail "enforces_max_changed_lines_limit" "rc=$ml_rc out=$ml_out"
fi

# 7. History-narrating comments & bare TODOs fail; Why comments & linked TODO(#N): pass.
COMMENT_REPO="$TMP_ROOT_HOST/repo-comments"
init_test_repo "$COMMENT_REPO"
mkdir -p -- "$COMMENT_REPO/src"
cat >"$COMMENT_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf '<?php\n' >"$COMMENT_REPO/src/app.php"
commit_all "$COMMENT_REPO" "chore: base"

(
  cd -- "$COMMENT_REPO"
  printf '<?php\n// fixed old bug in sorting\n' >"src/app.php"
  git add -- "src/app.php"
)
set +e
hist_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$COMMENT_REPO" --staged 2>&1)
hist_rc=$?
set -e
if [ "$hist_rc" -eq 1 ] && printf '%s' "$hist_out" | grep -q 'history-comment'; then
  pass "rejects_history_narrating_comment"
else
  fail "rejects_history_narrating_comment" "rc=$hist_rc out=$hist_out"
fi

(
  cd -- "$COMMENT_REPO"
  printf '<?php\n// TODO: clean this up later\n' >"src/app.php"
  git add -- "src/app.php"
)
set +e
todo_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$COMMENT_REPO" --staged 2>&1)
todo_rc=$?
set -e
if [ "$todo_rc" -eq 1 ] && printf '%s' "$todo_out" | grep -q 'bare-todo'; then
  pass "rejects_bare_todo_comment"
else
  fail "rejects_bare_todo_comment" "rc=$todo_rc out=$todo_out"
fi

(
  cd -- "$COMMENT_REPO"
  cat >"src/app.php" <<'EOF'
<?php
// Why: keeps ordering deterministic across retries
// TODO(#12): add keyset cursor fallback
EOF
  git add -- "src/app.php"
)
set +e
why_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$COMMENT_REPO" --staged 2>&1)
why_rc=$?
set -e
if [ "$why_rc" -eq 0 ]; then
  pass "allows_why_comment_and_linked_todo"
else
  fail "allows_why_comment_and_linked_todo" "rc=$why_rc out=$why_out"
fi

# 8. pr-meta validation and CODEOWNERS flagging.
PR_REPO="$TMP_ROOT_HOST/repo-pr-meta"
init_test_repo "$PR_REPO"
mkdir -p -- "$PR_REPO/.github" "$PR_REPO/src" "$PR_REPO/lib"
cat >"$PR_REPO/.github/CODEOWNERS" <<'EOF'
/lib/   @alice @bob
EOF
printf 'init\n' >"$PR_REPO/src/a.txt"
printf 'init\n' >"$PR_REPO/lib/core.sh"
commit_all "$PR_REPO" "chore: base"
(
  cd -- "$PR_REPO"
  git checkout -q -b feat/3-universal-guardrails
  printf 'updated\n' >"lib/core.sh"
  git add -- "lib/core.sh"
  git commit -q -m "feat: update lib"
)

VALID_BODY="$TMP_ROOT_HOST/pr_valid.md"
cat >"$VALID_BODY" <<'EOF'
## Summary
Implement universal path, secret, and PR metadata checks.

Closes #3

## Verification
```text
RAN: ./tests/run.sh
RESULT: all stages passed
TESTS: cli 48/48, php-vanilla 0/0
SEEDS: n/a
NOT RUN: php-vanilla (tests/php-vanilla/run.php not yet present)
```
EOF

set +e
pr_ok_out=$(sh -- "$SLOPHOUND_BIN" pr-meta \
  --repo-dir "$PR_REPO" \
  --base main \
  --head HEAD \
  --title "feat(guardrails): add universal checks" \
  --branch "feat/3-universal-guardrails" \
  --body-file "$VALID_BODY" 2>&1)
pr_ok_rc=$?
set -e
if [ "$pr_ok_rc" -eq 0 ] && printf '%s' "$pr_ok_out" | grep -q 'CODEOWNERS' && printf '%s' "$pr_ok_out" | grep -q 'lib/core.sh'; then
  pass "pr_meta_valid_passes_and_flags_codeowners"
else
  fail "pr_meta_valid_passes_and_flags_codeowners" "rc=$pr_ok_rc out=$pr_ok_out"
fi

# 8b. Bad branch (>60 chars) fails.
set +e
sh -- "$SLOPHOUND_BIN" pr-meta \
  --title "feat: short" \
  --branch "feat/3-this-branch-name-is-definitely-way-longer-than-sixty-characters" \
  --body-file "$VALID_BODY" >/dev/null 2>&1
bad_br_rc=$?
set -e
if [ "$bad_br_rc" -eq 1 ]; then
  pass "pr_meta_rejects_branch_over_60_chars"
else
  fail "pr_meta_rejects_branch_over_60_chars" "expected 1, got $bad_br_rc"
fi

# 8c. Trailing period or >72 char title fails.
set +e
sh -- "$SLOPHOUND_BIN" pr-meta \
  --title "feat: trailing period." \
  --branch "feat/3-ok" \
  --body-file "$VALID_BODY" >/dev/null 2>&1
period_rc=$?
sh -- "$SLOPHOUND_BIN" pr-meta \
  --title "feat: this pull request title is definitely over seventy-two characters long" \
  --branch "feat/3-ok" \
  --body-file "$VALID_BODY" >/dev/null 2>&1
long_title_rc=$?
set -e
if [ "$period_rc" -eq 1 ] && [ "$long_title_rc" -eq 1 ]; then
  pass "pr_meta_rejects_trailing_period_and_over_72_char_title"
else
  fail "pr_meta_rejects_trailing_period_and_over_72_char_title" "period_rc=$period_rc long_rc=$long_title_rc"
fi

# 8d. feat missing Closes/Refs #N fails; chore without issue link passes.
NO_LINK_BODY="$TMP_ROOT_HOST/pr_nolink.md"
cat >"$NO_LINK_BODY" <<'EOF'
## Summary
Update docs cleanly.

Closes #

## Verification
RAN: ./tests/run.sh
RESULT: all stages passed
TESTS: cli 10/10
SEEDS: n/a
NOT RUN: none
EOF
set +e
feat_nolink_rc=0
sh -- "$SLOPHOUND_BIN" pr-meta --title "feat: missing link" --branch "feat/3-ok" --body-file "$NO_LINK_BODY" >/dev/null 2>&1 || feat_nolink_rc=$?
chore_nolink_rc=0
sh -- "$SLOPHOUND_BIN" pr-meta --title "chore: cleanup" --branch "chore/cleanup" --body-file "$NO_LINK_BODY" >/dev/null 2>&1 || chore_nolink_rc=$?
set -e
if [ "$feat_nolink_rc" -eq 1 ] && [ "$chore_nolink_rc" -eq 0 ]; then
  pass "pr_meta_requires_issue_link_only_on_feat_and_fix"
else
  fail "pr_meta_requires_issue_link_only_on_feat_and_fix" "feat=$feat_nolink_rc chore=$chore_nolink_rc"
fi

# 8e. Empty ## Summary (HTML comment only) and unfilled <bin/check> placeholder fail.
EMPTY_SUMMARY_BODY="$TMP_ROOT_HOST/pr_empty_summary.md"
cat >"$EMPTY_SUMMARY_BODY" <<'EOF'
## Summary
<!-- Concise technical summary of what changed and why. -->

Closes #3

## Verification
RAN: ./tests/run.sh
RESULT: all stages passed
TESTS: cli 10/10
SEEDS: n/a
NOT RUN: none
EOF

UNFILLED_VERIF_BODY="$TMP_ROOT_HOST/pr_unfilled_verif.md"
cat >"$UNFILLED_VERIF_BODY" <<'EOF'
## Summary
Real summary here.

Closes #3

## Verification
RAN: <bin/check>
RESULT: all stages passed
TESTS: cli 10/10
SEEDS: n/a
NOT RUN: none
EOF

set +e
empty_sum_rc=0
sh -- "$SLOPHOUND_BIN" pr-meta --title "feat: empty summary" --branch "feat/3-ok" --body-file "$EMPTY_SUMMARY_BODY" >/dev/null 2>&1 || empty_sum_rc=$?
unfilled_ver_rc=0
sh -- "$SLOPHOUND_BIN" pr-meta --title "feat: unfilled verif" --branch "feat/3-ok" --body-file "$UNFILLED_VERIF_BODY" >/dev/null 2>&1 || unfilled_ver_rc=$?
set -e
if [ "$empty_sum_rc" -eq 1 ] && [ "$unfilled_ver_rc" -eq 1 ]; then
  pass "pr_meta_rejects_empty_summary_and_unfilled_verification"
else
  fail "pr_meta_rejects_empty_summary_and_unfilled_verification" "empty_sum=$empty_sum_rc unfilled_ver=$unfilled_ver_rc"
fi

# 9. Unknown --pack skips gracefully when pack runner is absent; traversal flags fail with exit 2.
set +e
pack_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$COMMENT_REPO" --staged --pack unknown-pack 2>&1)
pack_rc=$?
trav_rc=0
sh -- "$SLOPHOUND_BIN" check --repo-dir "$COMMENT_REPO" --staged --allowed "../evil/**" >/dev/null 2>&1 || trav_rc=$?
set -e
if [ "$pack_rc" -eq 0 ] && [ "$trav_rc" -eq 2 ]; then
  pass "check_pack_skips_missing_and_rejects_traversal_flags"
else
  fail "check_pack_skips_missing_and_rejects_traversal_flags" "pack_rc=$pack_rc trav_rc=$trav_rc out=$pack_out"
fi

# 9b. I4: Non-PHP repo without php-vanilla enabled passes slophound check cleanly;
#     with php-vanilla enabled (via .slophound.json or --pack), PHP violations fail and clean PHP passes.
NON_PHP_REPO="$TMP_ROOT_HOST/repo-i4-non-php"
init_test_repo "$NON_PHP_REPO"
mkdir -p -- "$NON_PHP_REPO/src"
cat >"$NON_PHP_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "packs": [],
  "allowed_paths": ["src/**"],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf 'print("hello")\n' >"$NON_PHP_REPO/src/main.py"
commit_all "$NON_PHP_REPO" "chore: base"
(
  cd -- "$NON_PHP_REPO"
  printf 'print("updated")\n' >"src/main.py"
  git add -- "src/main.py"
)
set +e
non_php_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$NON_PHP_REPO" --staged 2>&1)
non_php_rc=$?
set -e
if [ "$non_php_rc" -eq 0 ]; then
  pass "i4_non_php_repo_without_pack_passes_cleanly"
else
  fail "i4_non_php_repo_without_pack_passes_cleanly" "rc=$non_php_rc out=$non_php_out"
fi

PHP_PACK_REPO="$TMP_ROOT_HOST/repo-php-pack-enabled"
init_test_repo "$PHP_PACK_REPO"
mkdir -p -- "$PHP_PACK_REPO/src"
cat >"$PHP_PACK_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "packs": ["php-vanilla"],
  "allowed_paths": ["src/**"],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf '<?php\ndeclare(strict_types=1);\nfinal class Base {}\n' >"$PHP_PACK_REPO/src/Base.php"
commit_all "$PHP_PACK_REPO" "chore: base"
(
  cd -- "$PHP_PACK_REPO"
  printf '<?php\nclass Bad {}\n' >"src/Bad.php"
  git add -- "src/Bad.php"
)
set +e
php_bad_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$PHP_PACK_REPO" --staged 2>&1)
php_bad_rc=$?
set -e
if [ "$php_bad_rc" -eq 1 ] && printf '%s' "$php_bad_out" | grep -q 'strict-types'; then
  pass "php_vanilla_pack_enforced_when_enabled_in_config"
else
  fail "php_vanilla_pack_enforced_when_enabled_in_config" "rc=$php_bad_rc out=$php_bad_out"
fi

(
  cd -- "$PHP_PACK_REPO"
  printf '<?php\ndeclare(strict_types=1);\nfinal class Good {}\n' >"src/Bad.php"
  git add -- "src/Bad.php"
)
set +e
php_good_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$PHP_PACK_REPO" --staged 2>&1)
php_good_rc=$?
set -e
if [ "$php_good_rc" -eq 0 ]; then
  pass "php_vanilla_pack_passes_clean_php_when_enabled"
else
  fail "php_vanilla_pack_passes_clean_php_when_enabled" "rc=$php_good_rc out=$php_good_out"
fi

# 10. CLI --allowed/--protected overrides, --skip-paths/--skip-secrets, secret in -dash.txt, and pr-meta via stdin.
(
  cd -- "$SPACE_REPO"
  git checkout -q -f feat/4-special-names
  printf 'PW=%s\n' "$tok_ghp" >"src/-dash.txt"
  git add -- "src/-dash.txt"
)
set +e
dash_sec_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SPACE_REPO" --staged 2>&1)
dash_sec_rc=$?
skip_sec_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SPACE_REPO" --staged --skip-secrets 2>&1)
skip_sec_rc=$?
cli_override_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$RENAME_REPO" --base main --head HEAD --allowed "src/**" --allowed "protected/**" --protected "" 2>&1)
cli_override_rc=$?
stdin_pr_out=$(cat -- "$VALID_BODY" | sh -- "$SLOPHOUND_BIN" pr-meta --title "feat(guardrails): stdin body check" --branch "feat/3-stdin-check" 2>&1)
stdin_pr_rc=$?
set -e
if [ "$dash_sec_rc" -eq 1 ] \
  && ! printf '%s' "$dash_sec_out" | grep -Fq -- "$tok_ghp" \
  && [ "$skip_sec_rc" -eq 0 ] \
  && [ "$cli_override_rc" -eq 0 ] \
  && [ "$stdin_pr_rc" -eq 0 ]; then
  pass "cli_overrides_skip_flags_dash_secret_and_pr_meta_stdin"
else
  fail "cli_overrides_skip_flags_dash_secret_and_pr_meta_stdin" "dash_sec=$dash_sec_rc skip_sec=$skip_sec_rc override=$cli_override_rc stdin=$stdin_pr_rc"
fi

# 11. Regression tests for review findings:
#     (a) Embedded CR (\r) inside an added diff line cannot split off the secret.
#     (b) ++-prefixed added line inside a hunk (+++... in unified diff) is scanned.
#     (c) sk-ant-api03-... and sk-proj-... with hyphens/underscores are detected.
#     (d) Explicit empty allowed_paths: [] denies non-empty diffs.
(
  cd -- "$SECRET_REPO"
  git checkout -q -f main
  printf '// safe\r%s\n' "$tok_ghp" >"src/config.txt"
  git add -- "src/config.txt"
)
set +e
cr_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$SECRET_REPO" --staged 2>&1)
cr_rc=$?
set -e
if [ "$cr_rc" -eq 1 ] \
  && printf '%s' "$cr_out" | grep -q 'potential secret detected' \
  && ! printf '%s' "$cr_out" | grep -Fq -- "$tok_ghp"; then
  pass "secrets_detects_token_after_embedded_cr"
else
  fail "secrets_detects_token_after_embedded_cr" "rc=$cr_rc out=$cr_out"
fi

check_secret_case "secrets_detects_plus_plus_prefixed_hunk_line" "++$tok_ghp" "$tok_ghp"

tok_sk_ant="sk-ant-""api03-AbCd_EfGh-IjKlMnOpQrStUv"
check_secret_case "secrets_detects_hyphenated_sk_ant_key" "ANTHROPIC=$tok_sk_ant" "$tok_sk_ant"

EMPTY_ALLOW_REPO="$TMP_ROOT_HOST/repo-empty-allow"
init_test_repo "$EMPTY_ALLOW_REPO"
mkdir -p -- "$EMPTY_ALLOW_REPO/src"
cat >"$EMPTY_ALLOW_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": [],
  "protected_paths": [],
  "held_paths": []
}
EOF
printf 'base\n' >"$EMPTY_ALLOW_REPO/src/base.txt"
commit_all "$EMPTY_ALLOW_REPO" "chore: base"
(
  cd -- "$EMPTY_ALLOW_REPO"
  printf 'edit\n' >"src/new.txt"
  git add -- "src/new.txt"
)
set +e
empty_allow_out=$(sh -- "$SLOPHOUND_BIN" check --repo-dir "$EMPTY_ALLOW_REPO" --staged 2>&1)
empty_allow_rc=$?
set -e
if [ "$empty_allow_rc" -eq 1 ] && printf '%s' "$empty_allow_out" | grep -q 'outside allowed_paths'; then
  pass "paths_empty_allowed_paths_denies_non_empty_diff"
else
  fail "paths_empty_allowed_paths_denies_non_empty_diff" "rc=$empty_allow_rc out=$empty_allow_out"
fi

if [ "$FAIL_COUNT" -ne 0 ]; then
  exit 1
fi
exit 0
