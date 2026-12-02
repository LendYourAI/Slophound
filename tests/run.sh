#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

fail_stage=""

log_stage() {
  printf '==> %s\n' "$1"
}

fail_with() {
  printf 'FAIL: %s\n' "$1" >&2
  fail_stage="$2"
  printf '\nRAN: ./tests/run.sh\n'
  printf 'RESULT: FAILED at %s\n' "$fail_stage"
  printf 'TESTS: cli 0/0, php-vanilla 0/0\n'
  printf 'SEEDS: n/a\n'
  printf 'NOT RUN: subsequent stages skipped after failure\n'
  exit 1
}

# 1. LF line-ending hygiene check (PowerShell .ps1 files are excluded per .gitattributes).
log_stage "Checking LF line endings"
cr_char=$(printf '\r')
lf_failures=0
for check_root in "$ROOT_DIR/bin" "$ROOT_DIR/lib" "$ROOT_DIR/tests" "$ROOT_DIR/skills" "$ROOT_DIR/personas" "$ROOT_DIR/templates" "$ROOT_DIR/packs"; do
  [ -d "$check_root" ] || continue
  while IFS= read -r file; do
    [ -f "$file" ] || continue
    case "$file" in
      *.ps1) continue ;;
    esac
    if LC_ALL=C grep -q "$cr_char" -- "$file"; then
      printf 'CRLF detected: %s\n' "$file" >&2
      lf_failures=$((lf_failures + 1))
    fi
  done <<EOF
$(find "$check_root" -type f)
EOF
done

# Also verify any top-level or nested .sh / .php files outside the roots above.
while IFS= read -r file; do
  [ -f "$file" ] || continue
  if LC_ALL=C grep -q "$cr_char" -- "$file"; then
    printf 'CRLF detected: %s\n' "$file" >&2
    lf_failures=$((lf_failures + 1))
  fi
done <<EOF
$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o -type f \( -name '*.sh' -o -name '*.php' \) -print)
EOF

if [ "$lf_failures" -ne 0 ]; then
  fail_with "$lf_failures file(s) contain CRLF line endings" "lf-hygiene"
fi

# 2. POSIX sh -n syntax validation across all shell scripts.
log_stage "Checking POSIX shell syntax (sh -n)"
sh_failures=0
for fixed_script in "$ROOT_DIR/bin/slophound" "$ROOT_DIR/bin/check" "$ROOT_DIR/tests/run.sh"; do
  if [ -f "$fixed_script" ]; then
    if ! sh -n -- "$fixed_script"; then
      printf 'Syntax error: %s\n' "$fixed_script" >&2
      sh_failures=$((sh_failures + 1))
    fi
  fi
done

while IFS= read -r sh_file; do
  [ -f "$sh_file" ] || continue
  if ! sh -n -- "$sh_file"; then
    printf 'Syntax error: %s\n' "$sh_file" >&2
    sh_failures=$((sh_failures + 1))
  fi
done <<EOF
$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o -type f -name '*.sh' -print)
EOF

if [ "$sh_failures" -ne 0 ]; then
  fail_with "$sh_failures shell script(s) failed sh -n" "sh-syntax"
fi

# 3. no-node enforcement.
log_stage "Checking no-node rule"
node_hits=$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o \( -name 'node_modules' -o -name 'package.json' -o -name 'package-lock.json' -o -name 'pnpm-lock.yaml' -o -name 'yarn.lock' \) -print)
if [ -n "$node_hits" ]; then
  printf '%s\n' "$node_hits" >&2
  fail_with "Node/npm artifacts are forbidden" "no-node"
fi

# 4. Zero hardcoded downstream product namespaces in deliverable source/templates.
log_stage "Checking zero hardcoded proprietary namespaces"
ns_pattern='LendYourAi[\\]+Modules'
ns_failures=0
for ns_dir in "$ROOT_DIR/bin" "$ROOT_DIR/lib" "$ROOT_DIR/skills" "$ROOT_DIR/personas" "$ROOT_DIR/templates" "$ROOT_DIR/packs" "$ROOT_DIR/schema"; do
  [ -d "$ns_dir" ] || continue
  if grep -rnEi "$ns_pattern" -- "$ns_dir" >&2; then
    ns_failures=$((ns_failures + 1))
  fi
done

if [ "$ns_failures" -ne 0 ]; then
  fail_with "Hardcoded downstream module namespace found" "no-proprietary-namespace"
fi

# 5. Run CLI test suites.
log_stage "Running CLI tests"
cli_passed=0
cli_total=0
cli_failed_suites=0

tmp_out=$(mktemp)
trap 'rm -f -- "$tmp_out"' EXIT

if [ -d "$ROOT_DIR/tests/cli" ]; then
  for test_script in "$ROOT_DIR/tests/cli"/test_*.sh; do
    [ -f "$test_script" ] || continue
    printf '  -> %s\n' "$(basename -- "$test_script")"
    set +e
    sh -- "$test_script" >"$tmp_out" 2>&1
    rc=$?
    set -e
    cat -- "$tmp_out"

    suite_pass=$(grep -c '^\[PASS\]' -- "$tmp_out" || true)
    suite_fail=$(grep -c '^\[FAIL\]' -- "$tmp_out" || true)
    if [ "$rc" -ne 0 ] && [ "$suite_fail" -eq 0 ]; then
      suite_fail=1
    elif [ "$suite_pass" -eq 0 ] && [ "$suite_fail" -eq 0 ]; then
      suite_pass=1
    fi

    cli_passed=$((cli_passed + suite_pass))
    cli_total=$((cli_total + suite_pass + suite_fail))
    if [ "$rc" -ne 0 ] || [ "$suite_fail" -ne 0 ]; then
      cli_failed_suites=$((cli_failed_suites + 1))
    fi
  done
fi

# 6. Optional PHP pack test runner hook.
php_passed=0
php_total=0
php_failed=0
not_run="none"

resolve_php_bin() {
  if [ -n "${SLOPHOUND_PHP:-}" ] && [ -x "${SLOPHOUND_PHP}" ]; then
    printf '%s\n' "${SLOPHOUND_PHP}"
    return 0
  fi
  if command -v php >/dev/null 2>&1; then
    command -v php
    return 0
  fi
  if [ -x "/c/xampp/php/php.exe" ]; then
    printf '%s\n' "/c/xampp/php/php.exe"
    return 0
  fi
  return 1
}

if [ -f "$ROOT_DIR/tests/php-vanilla/run.php" ]; then
  log_stage "Running php-vanilla tests"
  if php_bin=$(resolve_php_bin); then
    php_lint_failures=0
    while IFS= read -r php_rel_file; do
      [ -n "$php_rel_file" ] || continue
      if ! (cd -- "$ROOT_DIR" && "$php_bin" -l "$php_rel_file" >/dev/null 2>&1); then
        (cd -- "$ROOT_DIR" && "$php_bin" -l "$php_rel_file" >&2) || true
        php_lint_failures=$((php_lint_failures + 1))
      fi
    done <<EOF
$(cd -- "$ROOT_DIR" && find packs tests -type f -name '*.php' 2>/dev/null)
EOF
    if [ -f "$ROOT_DIR/packs/php-vanilla/bin/guardrails" ]; then
      if ! (cd -- "$ROOT_DIR" && "$php_bin" -l "packs/php-vanilla/bin/guardrails" >/dev/null 2>&1); then
        (cd -- "$ROOT_DIR" && "$php_bin" -l "packs/php-vanilla/bin/guardrails" >&2) || true
        php_lint_failures=$((php_lint_failures + 1))
      fi
    fi

    if [ "$php_lint_failures" -ne 0 ]; then
      php_failed=1
      php_total=1
    else
      set +e
      (cd -- "$ROOT_DIR" && "$php_bin" -f "tests/php-vanilla/run.php") >"$tmp_out" 2>&1
      php_rc=$?
      set -e
      cat -- "$tmp_out"
      php_pass_count=$(grep -c '^\[PASS\]' -- "$tmp_out" || true)
      php_fail_count=$(grep -c '^\[FAIL\]' -- "$tmp_out" || true)
      if [ "$php_pass_count" -eq 0 ] && [ "$php_fail_count" -eq 0 ]; then
        if [ "$php_rc" -eq 0 ]; then
          php_pass_count=1
        else
          php_fail_count=1
        fi
      fi
      php_passed=$php_pass_count
      php_total=$((php_pass_count + php_fail_count))
      if [ "$php_rc" -ne 0 ] || [ "$php_fail_count" -ne 0 ]; then
        php_failed=1
      fi
    fi
  else
    not_run="php-vanilla (php binary not found)"
  fi
else
  not_run="php-vanilla (tests/php-vanilla/run.php not yet present)"
fi

printf '\nRAN: ./tests/run.sh\n'
if [ "$cli_failed_suites" -ne 0 ] || [ "$cli_total" -eq 0 ] || [ "$php_failed" -ne 0 ]; then
  if [ "$cli_failed_suites" -ne 0 ] || [ "$cli_total" -eq 0 ]; then
    printf 'RESULT: FAILED at cli\n'
  else
    printf 'RESULT: FAILED at php-vanilla\n'
  fi
  printf 'TESTS: cli %s/%s, php-vanilla %s/%s\n' "$cli_passed" "$cli_total" "$php_passed" "$php_total"
  printf 'SEEDS: n/a\n'
  printf 'NOT RUN: %s\n' "$not_run"
  exit 1
fi

printf 'RESULT: all stages passed\n'
printf 'TESTS: cli %s/%s, php-vanilla %s/%s\n' "$cli_passed" "$cli_total" "$php_passed" "$php_total"
printf 'SEEDS: n/a\n'
printf 'NOT RUN: %s\n' "$not_run"
exit 0
