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

assert_file() {
  test_name=$1
  file_path=$2
  if [ ! -f "$file_path" ]; then
    fail "$test_name" "missing file: $file_path"
    return 1
  fi
  return 0
}

# 1. CLI --help, --version, unknown option, and unimplemented stub exit codes.
help_out=$(sh -- "$SLOPHOUND_BIN" --help 2>&1) || { fail "cli_help" "--help exited non-zero"; help_out=""; }
case "$help_out" in
  *init*) pass "cli_help_lists_init" ;;
  *) fail "cli_help_lists_init" "help output missing init: $help_out" ;;
esac

ver_out=$(sh -- "$SLOPHOUND_BIN" --version 2>&1) || { fail "cli_version" "--version exited non-zero"; ver_out=""; }
case "$ver_out" in
  slophound\ *) pass "cli_version" ;;
  *) fail "cli_version" "unexpected version output: $ver_out" ;;
esac

set +e
sh -- "$SLOPHOUND_BIN" sweep >/dev/null 2>&1
stub_rc=$?
sh -- "$SLOPHOUND_BIN" --unknown-flag >/dev/null 2>&1
bad_flag_rc=$?
set -e
if [ "$stub_rc" -ne 0 ] && [ "$bad_flag_rc" -eq 2 ]; then
  pass "cli_stubs_and_unknown_flags"
else
  fail "cli_stubs_and_unknown_flags" "expected non-zero stub ($stub_rc) and exit 2 unknown flag ($bad_flag_rc)"
fi

# 2. Portable JSON probe skips broken Windows Store python3 stub and finds real python/jq.
. "$ROOT_DIR/lib/json.sh"
FAKE_STUB_BIN="$TMP_ROOT/fake-bin"
mkdir -p -- "$FAKE_STUB_BIN"
cat <<'EOF' >"$FAKE_STUB_BIN/python3"
#!/bin/sh
echo "Python was not found; run without arguments to install from the Microsoft Store" >&2
exit 9009
EOF
chmod +x -- "$FAKE_STUB_BIN/python3"

OLD_PATH=$PATH
PATH="$FAKE_STUB_BIN:$PATH"
SLOPHOUND_JSON_BACKEND=""
if json_detect_backend >/dev/null 2>&1; then
  pass "json_skips_broken_python3_stub"
else
  fail "json_skips_broken_python3_stub" "failed to fall back past broken python3 stub"
fi
PATH=$OLD_PATH

# 3. Fresh init populates canonical assets, .claude/agents/ shims, .github/ templates, and valid .slophound.json.
FRESH_DIR="$TMP_ROOT/fresh-repo"
mkdir -p -- "$FRESH_DIR"
if sh -- "$SLOPHOUND_BIN" init --no-labels "$FRESH_DIR" >/dev/null 2>&1; then
  fresh_ok=1
  for req in \
    "$FRESH_DIR/.slophound.json" \
    "$FRESH_DIR/skills/task-board-claim/SKILL.md" \
    "$FRESH_DIR/skills/slice-spec-and-verify/SKILL.md" \
    "$FRESH_DIR/skills/independent-pr-review/SKILL.md" \
    "$FRESH_DIR/personas/spec-architect.md" \
    "$FRESH_DIR/personas/principal-craftsman.md" \
    "$FRESH_DIR/personas/ui-art-director.md" \
    "$FRESH_DIR/personas/adversarial-breaker.md" \
    "$FRESH_DIR/personas/reality-checker.md" \
    "$FRESH_DIR/.agents/skills/task-board-claim/SKILL.md" \
    "$FRESH_DIR/.agents/personas/spec-architect.md" \
    "$FRESH_DIR/.claude/agents/spec-architect.md" \
    "$FRESH_DIR/.claude/agents/independent-pr-reviewer.md" \
    "$FRESH_DIR/.github/ISSUE_TEMPLATE/task-slice.yml" \
    "$FRESH_DIR/.github/ISSUE_TEMPLATE/config.yml" \
    "$FRESH_DIR/.github/pull_request_template.md" \
    "$FRESH_DIR/.github/CODEOWNERS"
  do
    if ! assert_file "fresh_init_files" "$req"; then
      fresh_ok=0
      break
    fi
  done
  if [ "$fresh_ok" -eq 1 ]; then
    if json_validate "$FRESH_DIR/.slophound.json"; then
      pass "fresh_init_creates_expected_layout_and_valid_json"
    else
      fail "fresh_init_creates_expected_layout_and_valid_json" ".slophound.json is invalid JSON"
    fi
  fi
else
  fail "fresh_init_creates_expected_layout_and_valid_json" "init failed on fresh repo"
fi

# 4. Idempotency: re-running init without --force preserves custom CODEOWNERS, edited .slophound.json, and custom skills.
printf '# custom owners\n* @alice\n' >"$FRESH_DIR/.github/CODEOWNERS"
printf '{"version": 1, "max_files": 99, "packs": ["custom"]}\n' >"$FRESH_DIR/.slophound.json"
mkdir -p -- "$FRESH_DIR/skills/backend-slice" "$FRESH_DIR/.agents/skills/backend-slice"
printf '# custom backend skill\n' >"$FRESH_DIR/skills/backend-slice/SKILL.md"
printf '# custom agents backend skill\n' >"$FRESH_DIR/.agents/skills/backend-slice/SKILL.md"
printf '# custom override\n' >"$FRESH_DIR/skills/task-board-claim/SKILL.md"

if sh -- "$SLOPHOUND_BIN" init --no-labels "$FRESH_DIR" >/dev/null 2>&1; then
  co_content=$(cat -- "$FRESH_DIR/.github/CODEOWNERS")
  max_val=$(json_get "$FRESH_DIR/.slophound.json" "max_files" "")
  custom_skill=$(cat -- "$FRESH_DIR/skills/backend-slice/SKILL.md")
  custom_managed=$(cat -- "$FRESH_DIR/skills/task-board-claim/SKILL.md")
  if [ "$co_content" = "# custom owners
* @alice" ] && [ "$max_val" = "99" ] && [ "$custom_skill" = "# custom backend skill" ] && [ "$custom_managed" = "# custom override" ]; then
    pass "init_preserves_custom_files_without_force"
  else
    fail "init_preserves_custom_files_without_force" "custom files were overwritten without --force"
  fi
else
  fail "init_preserves_custom_files_without_force" "re-run init failed"
fi

# 5. --force overwrites managed files while still keeping unrelated custom skills untouched.
if sh -- "$SLOPHOUND_BIN" init --force --no-labels --pack php-vanilla "$FRESH_DIR" >/dev/null 2>&1; then
  max_val=$(json_get "$FRESH_DIR/.slophound.json" "max_files" "")
  packs_val=$(json_get_list "$FRESH_DIR/.slophound.json" "packs")
  custom_skill=$(cat -- "$FRESH_DIR/skills/backend-slice/SKILL.md")
  if [ "$max_val" = "40" ] && [ "$packs_val" = "php-vanilla" ] && [ "$custom_skill" = "# custom backend skill" ] && grep -q '@your-org/maintainers' -- "$FRESH_DIR/.github/CODEOWNERS"; then
    pass "init_force_updates_managed_and_keeps_custom_skills"
  else
    fail "init_force_updates_managed_and_keeps_custom_skills" "unexpected state after --force (max=$max_val packs=$packs_val)"
  fi
else
  fail "init_force_updates_managed_and_keeps_custom_skills" "init --force failed"
fi

# 6. lib/config.sh loads defaults when absent, loads custom config when present, and rejects malformed JSON.
. "$ROOT_DIR/lib/config.sh"
EMPTY_CFG_DIR="$TMP_ROOT/empty-cfg"
mkdir -p -- "$EMPTY_CFG_DIR"
if config_load "$EMPTY_CFG_DIR" && [ "$(config_max_files)" = "40" ] && [ "$(config_lease_ttl_hours)" = "3" ] && [ "$(config_quota_pause_ttl_hours)" = "6" ]; then
  pass "config_defaults_when_missing"
else
  fail "config_defaults_when_missing" "failed to load default config values"
fi

if config_load "$FRESH_DIR" && [ "$(config_packs)" = "php-vanilla" ] && [ "$(config_max_changed_lines)" = "1200" ]; then
  pass "config_loads_from_slophound_json"
else
  fail "config_loads_from_slophound_json" "failed to read .slophound.json config"
fi

BAD_CFG_DIR="$TMP_ROOT/bad-cfg"
mkdir -p -- "$BAD_CFG_DIR"
printf '{invalid json\n' >"$BAD_CFG_DIR/.slophound.json"
set +e
config_load "$BAD_CFG_DIR" >/dev/null 2>&1
bad_cfg_rc=$?
set -e
if [ "$bad_cfg_rc" -eq 2 ]; then
  pass "config_rejects_malformed_json"
else
  fail "config_rejects_malformed_json" "expected exit 2, got $bad_cfg_rc"
fi

TRAV_CFG_DIR="$TMP_ROOT/trav-cfg"
mkdir -p -- "$TRAV_CFG_DIR"
printf '{"allowed_paths": ["../secrets/**"]}\n' >"$TRAV_CFG_DIR/.slophound.json"
set +e
config_load "$TRAV_CFG_DIR" >/dev/null 2>&1
trav_cfg_rc=$?
set -e
if [ "$trav_cfg_rc" -eq 2 ]; then
  pass "config_rejects_path_traversal"
else
  fail "config_rejects_path_traversal" "expected exit 2, got $trav_cfg_rc"
fi

# 7. Target directory with spaces works safely.
SPACE_DIR="$TMP_ROOT/my repo with spaces"
if sh -- "$SLOPHOUND_BIN" init --no-labels -- "$SPACE_DIR" >/dev/null 2>&1 && [ -f "$SPACE_DIR/.slophound.json" ] && [ -f "$SPACE_DIR/.github/CODEOWNERS" ]; then
  pass "init_handles_target_dir_with_spaces"
else
  fail "init_handles_target_dir_with_spaces" "failed on target dir with spaces"
fi

# 8. GitHub label seeding: skips offline/non-GitHub repos, respects --no-labels, and calls gh label create on GitHub remotes.
MOCK_GH_BIN="$TMP_ROOT/mock-gh-bin"
MOCK_GH_LOG="$TMP_ROOT/gh-calls.log"
mkdir -p -- "$MOCK_GH_BIN"
cat <<EOF >"$MOCK_GH_BIN/gh"
#!/bin/sh
printf '%s\n' "\$*" >>"$MOCK_GH_LOG"
exit 0
EOF
chmod +x -- "$MOCK_GH_BIN/gh"

GH_REPO="$TMP_ROOT/gh-repo"
mkdir -p -- "$GH_REPO"
(
  cd -- "$GH_REPO"
  git init -q
  git remote add origin "https://github.com/example/demo.git"
)

PATH="$MOCK_GH_BIN:$OLD_PATH"
: >"$MOCK_GH_LOG"
if sh -- "$SLOPHOUND_BIN" init --no-labels "$GH_REPO" >/dev/null 2>&1 && [ ! -s "$MOCK_GH_LOG" ]; then
  pass "init_no_labels_skips_gh"
else
  fail "init_no_labels_skips_gh" "gh was invoked despite --no-labels"
fi

: >"$MOCK_GH_LOG"
if sh -- "$SLOPHOUND_BIN" init --force "$GH_REPO" >/dev/null 2>&1; then
  label_calls=$(grep -c '^label create status:' -- "$MOCK_GH_LOG" || true)
  if [ "$label_calls" -ge 6 ]; then
    pass "init_seeds_status_labels_on_github_remote"
  else
    fail "init_seeds_status_labels_on_github_remote" "expected >=6 label create calls, got $label_calls"
  fi
else
  fail "init_seeds_status_labels_on_github_remote" "init with mock gh failed"
fi
PATH=$OLD_PATH

# 9. Non-GitHub repo without --no-labels skips gracefully with exit 0.
NON_GH_REPO="$TMP_ROOT/non-gh-repo"
mkdir -p -- "$NON_GH_REPO"
(
  cd -- "$NON_GH_REPO"
  git init -q
)
if sh -- "$SLOPHOUND_BIN" init "$NON_GH_REPO" >/dev/null 2>&1; then
  pass "init_skips_labels_gracefully_without_github_remote"
else
  fail "init_skips_labels_gracefully_without_github_remote" "init failed on non-GitHub repo"
fi

# 10. Windows PowerShell wrapper smoke test (if powershell.exe or pwsh is available).
PS_BIN=""
if command -v powershell.exe >/dev/null 2>&1; then
  PS_BIN="powershell.exe"
elif command -v pwsh >/dev/null 2>&1; then
  PS_BIN="pwsh"
fi

if [ -n "$PS_BIN" ]; then
  PS_SCRIPT="$ROOT_DIR/bin/slophound.ps1"
  if command -v cygpath >/dev/null 2>&1; then
    PS_SCRIPT=$(cygpath -w -- "$PS_SCRIPT")
  fi
  ps_help=$("$PS_BIN" -NoProfile -ExecutionPolicy Bypass -File "$PS_SCRIPT" --help 2>&1) || {
    fail "ps1_wrapper_help" "PowerShell wrapper --help failed: $ps_help"
    ps_help=""
  }
  case "$ps_help" in
    *init*) pass "ps1_wrapper_help" ;;
    *)
      if [ -n "$ps_help" ]; then
        fail "ps1_wrapper_help" "unexpected --help output: $ps_help"
      fi
      ;;
  esac
  ps_ver=$("$PS_BIN" -NoProfile -ExecutionPolicy Bypass -File "$PS_SCRIPT" --version 2>&1) || {
    fail "ps1_wrapper_version" "PowerShell wrapper failed: $ps_ver"
    ps_ver=""
  }
  case "$ps_ver" in
    slophound\ *) pass "ps1_wrapper_version" ;;
    *)
      if [ -n "$ps_ver" ]; then
        fail "ps1_wrapper_version" "unexpected output: $ps_ver"
      fi
      ;;
  esac
fi

if [ "$FAIL_COUNT" -ne 0 ]; then
  exit 1
fi
exit 0
