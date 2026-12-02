#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
SLOPHOUND_BIN="$ROOT_DIR/bin/slophound"

TMP_ROOT=$(mktemp -d)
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

assert_files_equal() {
  test_name=$1
  expected_file=$2
  actual_file=$3
  if [ ! -f "$actual_file" ]; then
    fail "$test_name" "missing file: $actual_file"
    return 1
  fi
  if cmp -s -- "$expected_file" "$actual_file"; then
    return 0
  fi
  fail "$test_name" "file mismatch: $actual_file != $expected_file"
  return 1
}

# 1. Argument, missing target, traversal, self-sync, and unknown pack/flag validation (exit 2).
VALID_EMPTY="$TMP_ROOT/valid-empty"
mkdir -p -- "$VALID_EMPTY"

set +e
sh -- "$SLOPHOUND_BIN" sync >/dev/null 2>&1
rc_no_arg=$?
sh -- "$SLOPHOUND_BIN" sync "$TMP_ROOT/does-not-exist" >/dev/null 2>&1
rc_missing=$?
sh -- "$SLOPHOUND_BIN" sync "$VALID_EMPTY/../valid-empty" >/dev/null 2>&1
rc_trav=$?
sh -- "$SLOPHOUND_BIN" sync "$VALID_EMPTY/..\\valid-empty" >/dev/null 2>&1
rc_trav_mix1=$?
sh -- "$SLOPHOUND_BIN" sync "$VALID_EMPTY\\../valid-empty" >/dev/null 2>&1
rc_trav_mix2=$?
sh -- "$SLOPHOUND_BIN" sync "$ROOT_DIR" >/dev/null 2>&1
rc_self=$?
sh -- "$SLOPHOUND_BIN" sync --pack nope "$VALID_EMPTY" >/dev/null 2>&1
rc_bad_pack=$?
sh -- "$SLOPHOUND_BIN" sync --bogus-flag "$VALID_EMPTY" >/dev/null 2>&1
rc_bad_flag=$?
set -e

if [ "$rc_no_arg" -eq 2 ] && [ "$rc_missing" -eq 2 ] && [ "$rc_trav" -eq 2 ] && [ "$rc_trav_mix1" -eq 2 ] && [ "$rc_trav_mix2" -eq 2 ] && [ "$rc_self" -eq 2 ] && [ "$rc_bad_pack" -eq 2 ] && [ "$rc_bad_flag" -eq 2 ]; then
  pass "sync_rejects_invalid_targets_traversal_self_and_flags"
else
  fail "sync_rejects_invalid_targets_traversal_self_and_flags" "expected exit 2 (got no_arg=$rc_no_arg missing=$rc_missing trav=$rc_trav mix1=$rc_trav_mix1 mix2=$rc_trav_mix2 self=$rc_self bad_pack=$rc_bad_pack bad_flag=$rc_bad_flag)"
fi

# 2. Invariant I1: --dry-run modifies zero files and exits 0.
DRY_DIR="$TMP_ROOT/dry-repo"
mkdir -p -- "$DRY_DIR/.agents/skills/task-board-claim" "$DRY_DIR/.github"
printf '# stale claim skill\n' >"$DRY_DIR/.agents/skills/task-board-claim/SKILL.md"
printf '# custom owners\n* @alice\n' >"$DRY_DIR/.github/CODEOWNERS"

set +e
dry_out=$(sh -- "$SLOPHOUND_BIN" sync --dry-run "$DRY_DIR" 2>&1)
dry_rc=$?
set -e

if [ "$dry_rc" -eq 0 ] &&
   [ "$(cat -- "$DRY_DIR/.agents/skills/task-board-claim/SKILL.md")" = "# stale claim skill" ] &&
   [ "$(cat -- "$DRY_DIR/.github/CODEOWNERS")" = "# custom owners
* @alice" ] &&
   [ ! -e "$DRY_DIR/.agents/.slophound-manifest.json" ] &&
   [ ! -e "$DRY_DIR/.github/pull_request_template.md" ] &&
   [ ! -e "$DRY_DIR/.claude/agents/spec-architect.md" ]; then
  case "$dry_out" in
    *UPDATE*task-board-claim/SKILL.md*PRESERVE*.github/CODEOWNERS*ADD*.github/pull_request_template.md*|*ADD*UPDATE*PRESERVE*|*UPDATE*ADD*PRESERVE*)
      pass "i1_dry_run_modifies_zero_files_and_exits_0"
      ;;
    *)
      if printf '%s\n' "$dry_out" | grep -q 'UPDATE' && printf '%s\n' "$dry_out" | grep -q 'ADD' && printf '%s\n' "$dry_out" | grep -q 'PRESERVE'; then
        pass "i1_dry_run_modifies_zero_files_and_exits_0"
      else
        fail "i1_dry_run_modifies_zero_files_and_exits_0" "dry-run output missing ADD/UPDATE/PRESERVE lines: $dry_out"
      fi
      ;;
  esac
else
  fail "i1_dry_run_modifies_zero_files_and_exits_0" "dry-run failed (rc=$dry_rc) or mutated files"
fi

# 3. Invariant I2: Real sync updates canonical assets while preserving custom files and writing manifest.
DOWN_DIR="$TMP_ROOT/downstream-repo"
mkdir -p -- \
  "$DOWN_DIR/.agents/skills/backend-slice" \
  "$DOWN_DIR/.agents/skills/frontend-ui" \
  "$DOWN_DIR/.agents/skills/task-board-claim" \
  "$DOWN_DIR/.agents/personas" \
  "$DOWN_DIR/.claude/agents" \
  "$DOWN_DIR/.github/ISSUE_TEMPLATE"

printf '# custom backend skill\nKeep SQL in Data/.\n' >"$DOWN_DIR/.agents/skills/backend-slice/SKILL.md"
printf '# custom frontend skill\nUse tokens.css.\n' >"$DOWN_DIR/.agents/skills/frontend-ui/SKILL.md"
printf '# downstream owners\n* @downstream/core\n' >"$DOWN_DIR/.github/CODEOWNERS"
printf '<?php\ndeclare(strict_types=1);\nreturn ["custom" => true];\n' >"$DOWN_DIR/guardrails.config.php"
printf '# custom claude agent\n' >"$DOWN_DIR/.claude/agents/my-custom-agent.md"
printf '# outdated claim\n' >"$DOWN_DIR/.agents/skills/task-board-claim/SKILL.md"
printf '# outdated persona\n' >"$DOWN_DIR/.agents/personas/spec-architect.md"
printf '# outdated shim\n' >"$DOWN_DIR/.claude/agents/spec-architect.md"
printf '# outdated pr template\n' >"$DOWN_DIR/.github/pull_request_template.md"

set +e
sync_out=$(sh -- "$SLOPHOUND_BIN" sync "$DOWN_DIR" 2>&1)
sync_rc=$?
set -e

if [ "$sync_rc" -eq 0 ]; then
  ok=1
  assert_files_equal "i2_core_skill" "$ROOT_DIR/skills/task-board-claim/SKILL.md" "$DOWN_DIR/.agents/skills/task-board-claim/SKILL.md" || ok=0
  assert_files_equal "i2_core_skill_verify" "$ROOT_DIR/skills/slice-spec-and-verify/SKILL.md" "$DOWN_DIR/.agents/skills/slice-spec-and-verify/SKILL.md" || ok=0
  assert_files_equal "i2_core_skill_review" "$ROOT_DIR/skills/independent-pr-review/SKILL.md" "$DOWN_DIR/.agents/skills/independent-pr-review/SKILL.md" || ok=0
  assert_files_equal "i2_core_persona" "$ROOT_DIR/personas/spec-architect.md" "$DOWN_DIR/.agents/personas/spec-architect.md" || ok=0
  assert_files_equal "i2_core_shim" "$ROOT_DIR/.claude/agents/spec-architect.md" "$DOWN_DIR/.claude/agents/spec-architect.md" || ok=0
  assert_files_equal "i2_core_shim_rev" "$ROOT_DIR/.claude/agents/independent-pr-reviewer.md" "$DOWN_DIR/.claude/agents/independent-pr-reviewer.md" || ok=0
  assert_files_equal "i2_gh_issue" "$ROOT_DIR/templates/github/ISSUE_TEMPLATE/task-slice.yml" "$DOWN_DIR/.github/ISSUE_TEMPLATE/task-slice.yml" || ok=0
  assert_files_equal "i2_gh_cfg" "$ROOT_DIR/templates/github/ISSUE_TEMPLATE/config.yml" "$DOWN_DIR/.github/ISSUE_TEMPLATE/config.yml" || ok=0
  assert_files_equal "i2_gh_pr" "$ROOT_DIR/templates/github/pull_request_template.md" "$DOWN_DIR/.github/pull_request_template.md" || ok=0

  if [ "$(cat -- "$DOWN_DIR/.agents/skills/backend-slice/SKILL.md")" != "# custom backend skill
Keep SQL in Data/." ] ||
     [ "$(cat -- "$DOWN_DIR/.agents/skills/frontend-ui/SKILL.md")" != "# custom frontend skill
Use tokens.css." ] ||
     [ "$(cat -- "$DOWN_DIR/.github/CODEOWNERS")" != "# downstream owners
* @downstream/core" ] ||
     [ "$(cat -- "$DOWN_DIR/guardrails.config.php")" != '<?php
declare(strict_types=1);
return ["custom" => true];' ] ||
     [ "$(cat -- "$DOWN_DIR/.claude/agents/my-custom-agent.md")" != "# custom claude agent" ]; then
    fail "i2_real_sync_updates_core_and_preserves_custom_files" "one or more custom files were altered"
    ok=0
  fi

  . "$ROOT_DIR/lib/json.sh"
  if [ ! -f "$DOWN_DIR/.agents/.slophound-manifest.json" ] ||
     ! json_validate_object "$DOWN_DIR/.agents/.slophound-manifest.json" ||
     ! json_has_key "$DOWN_DIR/.agents/.slophound-manifest.json" "slophound_version" ||
     ! json_has_key "$DOWN_DIR/.agents/.slophound-manifest.json" "synced_files" ||
     ! json_has_key "$DOWN_DIR/.agents/.slophound-manifest.json" "preserved_files"; then
    fail "i2_real_sync_updates_core_and_preserves_custom_files" "manifest missing or invalid"
    ok=0
  fi

  if [ "$ok" -eq 1 ]; then
    pass "i2_real_sync_updates_core_and_preserves_custom_files"
  fi
else
  fail "i2_real_sync_updates_core_and_preserves_custom_files" "sync exited $sync_rc: $sync_out"
fi

# 4. Idempotency: immediate re-sync reports UNCHANGED / PRESERVE and zero ADD/UPDATE.
set +e
resync_out=$(sh -- "$SLOPHOUND_BIN" sync "$DOWN_DIR" 2>&1)
resync_rc=$?
set -e
if [ "$resync_rc" -eq 0 ] &&
   printf '%s\n' "$resync_out" | grep -q 'UNCHANGED' &&
   printf '%s\n' "$resync_out" | grep -q 'PRESERVE' &&
   ! printf '%s\n' "$resync_out" | grep -qE '^(ADD|UPDATE) '; then
  pass "sync_is_idempotent_on_repeat_run"
else
  fail "sync_is_idempotent_on_repeat_run" "expected UNCHANGED/PRESERVE only (rc=$resync_rc): $resync_out"
fi

# 5. --pack php-vanilla syncs pack files while preserving guardrails.config.php and custom skills.
mkdir -p -- "$DOWN_DIR/packs/php-vanilla"
printf '<?php\ndeclare(strict_types=1);\nreturn ["pack_local" => true];\n' >"$DOWN_DIR/packs/php-vanilla/guardrails.config.php"
set +e
pack_out=$(sh -- "$SLOPHOUND_BIN" sync --pack php-vanilla "$DOWN_DIR" 2>&1)
pack_rc=$?
set -e

if [ "$pack_rc" -eq 0 ]; then
  pack_ok=1
  assert_files_equal "pack_runner" "$ROOT_DIR/packs/php-vanilla/bin/guardrails" "$DOWN_DIR/packs/php-vanilla/bin/guardrails" || pack_ok=0
  assert_files_equal "pack_src" "$ROOT_DIR/packs/php-vanilla/src/Runner.php" "$DOWN_DIR/packs/php-vanilla/src/Runner.php" || pack_ok=0
  assert_files_equal "pack_example" "$ROOT_DIR/packs/php-vanilla/guardrails.config.example.php" "$DOWN_DIR/packs/php-vanilla/guardrails.config.example.php" || pack_ok=0
  if [ "$(cat -- "$DOWN_DIR/guardrails.config.php")" != '<?php
declare(strict_types=1);
return ["custom" => true];' ] ||
     [ "$(cat -- "$DOWN_DIR/packs/php-vanilla/guardrails.config.php")" != '<?php
declare(strict_types=1);
return ["pack_local" => true];' ] ||
     [ "$(cat -- "$DOWN_DIR/.agents/skills/backend-slice/SKILL.md")" != "# custom backend skill
Keep SQL in Data/." ]; then
    fail "sync_pack_php_vanilla_preserves_configs_and_custom_skills" "pack sync overwrote guardrails.config.php or custom skill"
    pack_ok=0
  fi
  if [ "$pack_ok" -eq 1 ]; then
    pass "sync_pack_php_vanilla_preserves_configs_and_custom_skills"
  fi
else
  fail "sync_pack_php_vanilla_preserves_configs_and_custom_skills" "sync --pack exited $pack_rc: $pack_out"
fi

# 6. --force updates CODEOWNERS and pack skills while still keeping guardrails.config.php intact.
set +e
force_out=$(sh -- "$SLOPHOUND_BIN" sync --force --pack php-vanilla "$DOWN_DIR" 2>&1)
force_rc=$?
set -e
if [ "$force_rc" -eq 0 ]; then
  force_ok=1
  assert_files_equal "force_codeowners" "$ROOT_DIR/templates/github/CODEOWNERS.example" "$DOWN_DIR/.github/CODEOWNERS" || force_ok=0
  assert_files_equal "force_backend_skill" "$ROOT_DIR/packs/php-vanilla/skills/backend-slice/SKILL.md" "$DOWN_DIR/.agents/skills/backend-slice/SKILL.md" || force_ok=0
  assert_files_equal "force_frontend_skill" "$ROOT_DIR/packs/php-vanilla/skills/frontend-ui/SKILL.md" "$DOWN_DIR/.agents/skills/frontend-ui/SKILL.md" || force_ok=0
  if [ "$(cat -- "$DOWN_DIR/guardrails.config.php")" != '<?php
declare(strict_types=1);
return ["custom" => true];' ]; then
    fail "sync_force_updates_managed_keeps_guardrails_config" "guardrails.config.php was overwritten"
    force_ok=0
  fi
  if [ "$force_ok" -eq 1 ]; then
    pass "sync_force_updates_managed_keeps_guardrails_config"
  fi
else
  fail "sync_force_updates_managed_keeps_guardrails_config" "sync --force exited $force_rc: $force_out"
fi

# 7. Target path with spaces and tools/slophound/packs/php-vanilla auto-detection.
SPACE_DIR="$TMP_ROOT/downstream repo with spaces"
mkdir -p -- "$SPACE_DIR/tools/slophound/packs/php-vanilla" "$SPACE_DIR/skills" "$SPACE_DIR/personas"
set +e
space_out=$(sh -- "$SLOPHOUND_BIN" sync -- "$SPACE_DIR" 2>&1)
space_rc=$?
set -e
if [ "$space_rc" -eq 0 ] &&
   [ -f "$SPACE_DIR/tools/slophound/packs/php-vanilla/bin/guardrails" ] &&
   [ -f "$SPACE_DIR/skills/task-board-claim/SKILL.md" ] &&
   [ -f "$SPACE_DIR/personas/spec-architect.md" ] &&
   [ -f "$SPACE_DIR/.github/CODEOWNERS" ]; then
  pass "sync_handles_spaces_and_tools_slophound_pack_autodetect"
else
  fail "sync_handles_spaces_and_tools_slophound_pack_autodetect" "rc=$space_rc out=$space_out"
fi

# 8. Invariant I3: CI workflow check.yml and ai-pr-review.yml.example safety checks.
CHECK_YML="$ROOT_DIR/.github/workflows/check.yml"
REVIEW_EX="$ROOT_DIR/.github/workflows/ai-pr-review.yml.example"
if [ -f "$CHECK_YML" ] && [ -f "$REVIEW_EX" ]; then
  ci_ok=1
  if grep -qiE '^\s*(schedule|cron)\s*:' -- "$CHECK_YML"; then
    fail "i3_ci_workflow_invariants" "check.yml contains forbidden schedule/cron trigger"
    ci_ok=0
  fi
  if ! grep -qE '^permissions:[[:space:]]*$' -- "$CHECK_YML" || ! grep -qE '^[[:space:]]+contents:[[:space:]]*read[[:space:]]*$' -- "$CHECK_YML"; then
    fail "i3_ci_workflow_invariants" "check.yml missing permissions: contents: read"
    ci_ok=0
  fi
  uses_lines=$(grep -E '^[[:space:]]*uses:[[:space:]]*' -- "$CHECK_YML" || true)
  if [ -z "$uses_lines" ]; then
    fail "i3_ci_workflow_invariants" "check.yml missing uses: steps"
    ci_ok=0
  else
    bad_uses=$(printf '%s\n' "$uses_lines" | grep -vE '@[0-9a-f]{40}([[:space:]]*(#.*)?)?$' || true)
    if [ -n "$bad_uses" ]; then
      fail "i3_ci_workflow_invariants" "check.yml contains unpinned uses: line: $bad_uses"
      ci_ok=0
    fi
  fi
  if grep -qE 'pull_request_target' -- "$CHECK_YML" "$REVIEW_EX"; then
    fail "i3_ci_workflow_invariants" "pull_request_target is forbidden"
    ci_ok=0
  fi
  if grep -qE '^[[:space:]]*run:.*\$\{\{' -- "$CHECK_YML" "$REVIEW_EX"; then
    fail "i3_ci_workflow_invariants" "inline expression interpolation inside run: is forbidden"
    ci_ok=0
  fi
  if [ "$ci_ok" -eq 1 ]; then
    pass "i3_ci_workflow_invariants"
  fi
else
  fail "i3_ci_workflow_invariants" "missing check.yml or ai-pr-review.yml.example"
fi

# 9. Security regression: reject symlinked ancestor directories and symlinked manifest without writing outside.
OUTSIDE_DIR="$TMP_ROOT/outside-escape"
mkdir -p -- "$OUTSIDE_DIR"

SYM_ANCESTOR_REPO="$TMP_ROOT/sym-ancestor-repo"
mkdir -p -- "$SYM_ANCESTOR_REPO/.agents"
MSYS=winsymlinks:nativestrict ln -s -- "$OUTSIDE_DIR" "$SYM_ANCESTOR_REPO/.agents/skills" 2>/dev/null || ln -s -- "$OUTSIDE_DIR" "$SYM_ANCESTOR_REPO/.agents/skills" 2>/dev/null || true

SYM_GH_REPO="$TMP_ROOT/sym-gh-repo"
mkdir -p -- "$SYM_GH_REPO"
MSYS=winsymlinks:nativestrict ln -s -- "$OUTSIDE_DIR" "$SYM_GH_REPO/.github" 2>/dev/null || ln -s -- "$OUTSIDE_DIR" "$SYM_GH_REPO/.github" 2>/dev/null || true

SYM_MAN_REPO="$TMP_ROOT/sym-manifest-repo"
mkdir -p -- "$SYM_MAN_REPO/.agents"
MSYS=winsymlinks:nativestrict ln -s -- "$OUTSIDE_DIR/escaped-manifest.json" "$SYM_MAN_REPO/.agents/.slophound-manifest.json" 2>/dev/null || ln -s -- "$OUTSIDE_DIR/escaped-manifest.json" "$SYM_MAN_REPO/.agents/.slophound-manifest.json" 2>/dev/null || true

if [ -L "$SYM_ANCESTOR_REPO/.agents/skills" ] && [ -L "$SYM_GH_REPO/.github" ] && [ -L "$SYM_MAN_REPO/.agents/.slophound-manifest.json" ]; then
  set +e
  sh -- "$SLOPHOUND_BIN" sync "$SYM_ANCESTOR_REPO" >/dev/null 2>&1
  rc_sym_skills=$?
  sh -- "$SLOPHOUND_BIN" sync "$SYM_GH_REPO" >/dev/null 2>&1
  rc_sym_gh=$?
  sh -- "$SLOPHOUND_BIN" sync "$SYM_MAN_REPO" >/dev/null 2>&1
  rc_sym_man=$?
  set -e

  if [ "$rc_sym_skills" -ne 0 ] && [ "$rc_sym_gh" -ne 0 ] && [ "$rc_sym_man" -ne 0 ] &&
     [ ! -e "$OUTSIDE_DIR/task-board-claim" ] &&
     [ ! -e "$OUTSIDE_DIR/pull_request_template.md" ] &&
     [ ! -e "$OUTSIDE_DIR/escaped-manifest.json" ] &&
     [ ! -e "$SYM_ANCESTOR_REPO/.agents/.slophound-manifest.json" ]; then
    pass "sync_rejects_symlink_ancestors_and_manifest"
  else
    fail "sync_rejects_symlink_ancestors_and_manifest" "symlink escape not blocked cleanly (rc_skills=$rc_sym_skills rc_gh=$rc_sym_gh rc_man=$rc_sym_man)"
  fi
else
  fail "sync_rejects_symlink_ancestors_and_manifest" "symlink creation unavailable in test environment"
fi

if [ "$FAIL_COUNT" -ne 0 ]; then
  exit 1
fi
exit 0
