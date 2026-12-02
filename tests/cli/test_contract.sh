#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
SLOPHOUND_BIN="$ROOT_DIR/bin/slophound"
SCHEMA_FILE="$ROOT_DIR/schema/task-contract.v1.json"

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

. "$ROOT_DIR/lib/json.sh"

# 1. Schema file exists, is valid JSON, and uses JSON Schema 2020-12 with strict parity fields.
if [ -f "$SCHEMA_FILE" ] && json_validate_object "$SCHEMA_FILE"; then
  schema_uri=$(json_get "$SCHEMA_FILE" '$schema' "")
  if [ "$schema_uri" = "https://json-schema.org/draft/2020-12/schema" ]; then
    pass "schema_exists_and_uses_2020_12"
  else
    fail "schema_exists_and_uses_2020_12" "unexpected schema uri: $schema_uri"
  fi
else
  fail "schema_exists_and_uses_2020_12" "missing or invalid JSON schema at $SCHEMA_FILE"
fi

# 2. Parse GitHub Issue Form Markdown into valid contract JSON and validate against schema.
ISSUE_MD="$TMP_ROOT_HOST/issue-4.md"
PARSED_JSON="$TMP_ROOT_HOST/issue-4.json"
cat >"$ISSUE_MD" <<'EOF'
# feat: add task-contract v1 schema and block verification ledger

### Work Category
cli

### Priority (0-9)
2

### Objective
Ship schema/task-contract.v1.json and lib/contract.sh for contract validation and verification ledgers.

### Expected Outcome
Repositories validate task contracts, reject overlaps and DAG cycles, and track verified block invariants.

### Acceptance Criteria
- [x] Schema defines all required phase 1 fields.
- [ ] Contract validator rejects path overlaps and DAG cycles.

### Invariants
- [ ] I1: Overlapping allowed_paths and protected_paths are rejected.
- [x] I2: Cyclic task_dependencies fail while diamond DAGs pass.
- [ ] I3: verify check fails when an invariant lacks a passing test.

### Allowed Paths
src/**
docs/**

### Required Checks
check
lint

### Task Dependencies
#1, #2
EOF

set +e
parse_out=$(sh -- "$SLOPHOUND_BIN" contract parse "$ISSUE_MD" --id 4 --out "$PARSED_JSON" 2>&1)
parse_rc=$?
set -e
if [ "$parse_rc" -eq 0 ] && [ -f "$PARSED_JSON" ] && json_validate_object "$PARSED_JSON"; then
  parsed_cat=$(json_get "$PARSED_JSON" "work_category" "")
  parsed_prio=$(json_get "$PARSED_JSON" "priority" "")
  parsed_rev=$(json_get "$PARSED_JSON" "revision" "")
  parsed_deps=$(json_get_list "$PARSED_JSON" "task_dependencies" | tr '\n' ',')
  if [ "$parsed_cat" = "cli" ] && [ "$parsed_prio" = "2" ] && [ "$parsed_rev" = "1" ] && [ "$parsed_deps" = "#1,#2," ]; then
    pass "parse_issue_markdown_to_contract_json"
  else
    fail "parse_issue_markdown_to_contract_json" "cat=$parsed_cat prio=$parsed_prio rev=$parsed_rev deps=$parsed_deps"
  fi
else
  fail "parse_issue_markdown_to_contract_json" "rc=$parse_rc out=$parse_out"
fi

# 3. Validate parsed contract JSON and stdin ('-') Markdown with 'none' dependencies.
set +e
val_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$PARSED_JSON" 2>&1)
val_rc=$?
set -e
if [ "$val_rc" -eq 0 ]; then
  pass "validate_parsed_contract_json_passes"
else
  fail "validate_parsed_contract_json_passes" "rc=$val_rc out=$val_out"
fi

STDIN_MD="$TMP_ROOT_HOST/stdin-none.md"
cat >"$STDIN_MD" <<'EOF'
### Work Category
general

### Priority (0-9)
0

### Objective
Keep untrusted text inert: $(touch /tmp/slophound-pwned) `id` "quotes"

### Expected Outcome
Validation succeeds without executing shell metacharacters.

### Acceptance Criteria
- [ ] Criterion one

### Invariants
- [ ] I1: Untrusted prose never executes

### Allowed Paths
src/**

### Required Checks

### Task Dependencies
none
EOF

set +e
stdin_out=$(sh -- "$SLOPHOUND_BIN" contract validate - --title "feat: safe stdin contract" < "$STDIN_MD" 2>&1)
stdin_rc=$?
set -e
if [ "$stdin_rc" -eq 0 ]; then
  pass "validate_markdown_from_stdin_with_none_deps_passes"
else
  fail "validate_markdown_from_stdin_with_none_deps_passes" "rc=$stdin_rc out=$stdin_out"
fi

# 4. Reject missing required fields, additionalProperties, bad priority, .. traversal, and leading /.
BAD_MISSING="$TMP_ROOT_HOST/bad-missing.json"
cat >"$BAD_MISSING" <<'EOF'
{
  "title": "Missing expected_outcome",
  "objective": "Test missing field rejection",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: reject missing"],
  "allowed_paths": ["src/**"],
  "required_checks": ["check"],
  "work_category": "cli"
}
EOF
set +e
miss_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$BAD_MISSING" 2>&1)
miss_rc=$?
set -e
if [ "$miss_rc" -eq 1 ]; then
  pass "reject_missing_required_field"
else
  fail "reject_missing_required_field" "rc=$miss_rc out=$miss_out"
fi

BAD_PRIO="$TMP_ROOT_HOST/bad-prio.json"
cat >"$BAD_PRIO" <<'EOF'
{
  "title": "Bad priority",
  "objective": "Test out-of-range priority",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: priority in 0..9"],
  "allowed_paths": ["src/**"],
  "required_checks": ["check"],
  "work_category": "cli",
  "priority": 12
}
EOF
set +e
prio_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$BAD_PRIO" 2>&1)
prio_rc=$?
set -e
if [ "$prio_rc" -eq 1 ]; then
  pass "reject_out_of_range_priority"
else
  fail "reject_out_of_range_priority" "rc=$prio_rc out=$prio_out"
fi

BAD_EXTRA="$TMP_ROOT_HOST/bad-extra.json"
cat >"$BAD_EXTRA" <<'EOF'
{
  "title": "Extra property",
  "objective": "Reject unknown property",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: strict schema"],
  "allowed_paths": ["src/**"],
  "required_checks": [],
  "work_category": "general",
  "reward_quote_id": "out-of-scope"
}
EOF
set +e
extra_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$BAD_EXTRA" 2>&1)
extra_rc=$?
set -e
if [ "$extra_rc" -eq 1 ]; then
  pass "reject_additional_properties"
else
  fail "reject_additional_properties" "rc=$extra_rc out=$extra_out"
fi

BAD_TRAV="$TMP_ROOT_HOST/bad-traversal.json"
cat >"$BAD_TRAV" <<'EOF'
{
  "title": "Traversal path",
  "objective": "Reject .. traversal",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no traversal"],
  "allowed_paths": ["src/../secret/**"],
  "required_checks": [],
  "work_category": "security"
}
EOF
set +e
trav_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$BAD_TRAV" 2>&1)
trav_rc=$?
set -e
if [ "$trav_rc" -eq 1 ]; then
  pass "reject_dotdot_path_traversal"
else
  fail "reject_dotdot_path_traversal" "rc=$trav_rc out=$trav_out"
fi

BAD_ABS="$TMP_ROOT_HOST/bad-abs.json"
cat >"$BAD_ABS" <<'EOF'
{
  "title": "Absolute path",
  "objective": "Reject leading slash",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no leading slash"],
  "allowed_paths": ["/etc/passwd"],
  "required_checks": [],
  "work_category": "security"
}
EOF
set +e
abs_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$BAD_ABS" 2>&1)
abs_rc=$?
set -e
if [ "$abs_rc" -eq 1 ]; then
  pass "reject_leading_slash_path"
else
  fail "reject_leading_slash_path" "rc=$abs_rc out=$abs_out"
fi

# 5. I1: Overlapping allowed_paths and protected_paths are rejected (exact, prefix-vs-glob, broad **, .slophound.json, contract field).
OV_EXACT="$TMP_ROOT_HOST/ov-exact.json"
cat >"$OV_EXACT" <<'EOF'
{
  "title": "Exact overlap",
  "objective": "Reject exact overlap with protected_paths",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no overlap"],
  "allowed_paths": ["bin/slophound"],
  "protected_paths": ["bin/slophound"],
  "required_checks": ["check"],
  "work_category": "cli"
}
EOF
set +e
ov1_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$OV_EXACT" 2>&1)
ov1_rc=$?
set -e
if [ "$ov1_rc" -eq 1 ]; then
  pass "i1_reject_exact_allowed_protected_overlap"
else
  fail "i1_reject_exact_allowed_protected_overlap" "rc=$ov1_rc out=$ov1_out"
fi

OV_PREFIX="$TMP_ROOT_HOST/ov-prefix.json"
cat >"$OV_PREFIX" <<'EOF'
{
  "title": "Prefix vs glob overlap",
  "objective": "Reject bin/** vs bin/slophound",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no overlap"],
  "allowed_paths": ["bin/**"],
  "required_checks": ["check"],
  "work_category": "cli"
}
EOF
set +e
ov2_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$OV_PREFIX" --protected "bin/slophound" 2>&1)
ov2_rc=$?
set -e
if [ "$ov2_rc" -eq 1 ]; then
  pass "i1_reject_prefix_vs_glob_overlap_cli_protected"
else
  fail "i1_reject_prefix_vs_glob_overlap_cli_protected" "rc=$ov2_rc out=$ov2_out"
fi

OV_BROAD="$TMP_ROOT_HOST/ov-broad.json"
cat >"$OV_BROAD" <<'EOF'
{
  "title": "Broad wildcard overlap",
  "objective": "Reject ** vs .github/workflows/**",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no overlap"],
  "allowed_paths": ["**"],
  "required_checks": ["check"],
  "work_category": "ci"
}
EOF
OV_REPO="$TMP_ROOT_HOST/ov-repo"
mkdir -p -- "$OV_REPO"
cat >"$OV_REPO/.slophound.json" <<'EOF'
{
  "version": 1,
  "allowed_paths": ["src/**"],
  "protected_paths": [".github/workflows/**", "src/locked/**"]
}
EOF
set +e
ov3_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$OV_BROAD" --repo-dir "$OV_REPO" 2>&1)
ov3_rc=$?
set -e
if [ "$ov3_rc" -eq 1 ]; then
  pass "i1_reject_broad_wildcard_overlap_via_slophound_json"
else
  fail "i1_reject_broad_wildcard_overlap_via_slophound_json" "rc=$ov3_rc out=$ov3_out"
fi

OV_NESTED="$TMP_ROOT_HOST/ov-nested.json"
cat >"$OV_NESTED" <<'EOF'
{
  "title": "Nested glob overlap",
  "objective": "Reject .github/** vs .github/workflows/**",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no overlap"],
  "allowed_paths": [".github/**"],
  "required_checks": [],
  "work_category": "ci"
}
EOF
set +e
ov4_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$OV_NESTED" --repo-dir "$OV_REPO" 2>&1)
ov4_rc=$?
set -e
if [ "$ov4_rc" -eq 1 ]; then
  pass "i1_reject_nested_github_overlap"
else
  fail "i1_reject_nested_github_overlap" "rc=$ov4_rc out=$ov4_out"
fi

NON_OV="$TMP_ROOT_HOST/non-ov.json"
cat >"$NON_OV" <<'EOF'
{
  "title": "Disjoint globs",
  "objective": "Allow disjoint src/*.sh when protected is src/*.php and .github/workflows/**",
  "expected_outcome": "Validation passes",
  "acceptance_criteria": ["pass cleanly"],
  "invariants": ["I1: disjoint globs allowed"],
  "allowed_paths": ["src/*.sh"],
  "protected_paths": ["src/*.php", ".github/workflows/**"],
  "required_checks": ["check"],
  "work_category": "cli"
}
EOF
set +e
nov_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$NON_OV" 2>&1)
nov_rc=$?
set -e
if [ "$nov_rc" -eq 0 ]; then
  pass "i1_allow_disjoint_globs"
else
  fail "i1_allow_disjoint_globs" "rc=$nov_rc out=$nov_out"
fi

# 6. I2: DAG cycle detection (self-cycle, 2-node cycle, 3-node cycle) vs valid diamond DAG.
SELF_CYCLE="$TMP_ROOT_HOST/self-cycle.json"
cat >"$SELF_CYCLE" <<'EOF'
{
  "id": "4",
  "title": "Self cycle",
  "objective": "Detect self dependency",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I2: reject cycles"],
  "allowed_paths": ["src/**"],
  "required_checks": [],
  "work_category": "cli",
  "task_dependencies": ["#4"]
}
EOF
set +e
sc_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$SELF_CYCLE" 2>&1)
sc_rc=$?
set -e
if [ "$sc_rc" -eq 1 ]; then
  pass "i2_reject_self_cycle"
else
  fail "i2_reject_self_cycle" "rc=$sc_rc out=$sc_out"
fi

TWO_CYCLE="$TMP_ROOT_HOST/two-cycle.json"
cat >"$TWO_CYCLE" <<'EOF'
[
  {
    "id": "A",
    "title": "Node A",
    "objective": "Two-node cycle A",
    "expected_outcome": "Fails",
    "acceptance_criteria": ["fail"],
    "invariants": ["I2: no cycle"],
    "allowed_paths": ["src/a/**"],
    "required_checks": [],
    "work_category": "cli",
    "task_dependencies": ["B"]
  },
  {
    "id": "B",
    "title": "Node B",
    "objective": "Two-node cycle B",
    "expected_outcome": "Fails",
    "acceptance_criteria": ["fail"],
    "invariants": ["I2: no cycle"],
    "allowed_paths": ["src/b/**"],
    "required_checks": [],
    "work_category": "cli",
    "task_dependencies": ["A"]
  }
]
EOF
set +e
tc_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$SELF_CYCLE" --dag "$TWO_CYCLE" 2>&1)
tc_rc=$?
tc2_out=$(sh -- "$SLOPHOUND_BIN" contract validate --dag "$TWO_CYCLE" 2>&1)
tc2_rc=$?
set -e
if [ "$tc_rc" -eq 1 ] && [ "$tc2_rc" -eq 1 ]; then
  pass "i2_reject_two_node_cycle"
else
  fail "i2_reject_two_node_cycle" "rc1=$tc_rc rc2=$tc2_rc out=$tc2_out"
fi

THREE_CYCLE_DIR="$TMP_ROOT_HOST/three-cycle-dir"
mkdir -p -- "$THREE_CYCLE_DIR"
cat >"$THREE_CYCLE_DIR/A.json" <<'EOF'
{
  "id": "A",
  "title": "Node A",
  "objective": "3-node cycle A",
  "expected_outcome": "Fails",
  "acceptance_criteria": ["fail"],
  "invariants": ["I2: no cycle"],
  "allowed_paths": ["src/a/**"],
  "required_checks": [],
  "work_category": "cli",
  "task_dependencies": ["B"]
}
EOF
cat >"$THREE_CYCLE_DIR/B.json" <<'EOF'
{
  "id": "B",
  "title": "Node B",
  "objective": "3-node cycle B",
  "expected_outcome": "Fails",
  "acceptance_criteria": ["fail"],
  "invariants": ["I2: no cycle"],
  "allowed_paths": ["src/b/**"],
  "required_checks": [],
  "work_category": "cli",
  "task_dependencies": ["C"]
}
EOF
cat >"$THREE_CYCLE_DIR/C.json" <<'EOF'
{
  "id": "C",
  "title": "Node C",
  "objective": "3-node cycle C",
  "expected_outcome": "Fails",
  "acceptance_criteria": ["fail"],
  "invariants": ["I2: no cycle"],
  "allowed_paths": ["src/c/**"],
  "required_checks": [],
  "work_category": "cli",
  "task_dependencies": ["A"]
}
EOF
set +e
thc_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$THREE_CYCLE_DIR/A.json" --dag "$THREE_CYCLE_DIR" 2>&1)
thc_rc=$?
set -e
if [ "$thc_rc" -eq 1 ] && printf '%s' "$thc_out" | grep -q 'A -> B -> C -> A'; then
  pass "i2_reject_three_node_cycle_with_exact_path"
else
  fail "i2_reject_three_node_cycle_with_exact_path" "rc=$thc_rc out=$thc_out"
fi

DIAMOND_DIR="$TMP_ROOT_HOST/diamond-dag"
mkdir -p -- "$DIAMOND_DIR"
cat >"$DIAMOND_DIR/A.json" <<'EOF'
{
  "id": "A",
  "title": "Root A",
  "objective": "Diamond root",
  "expected_outcome": "Passes",
  "acceptance_criteria": ["pass"],
  "invariants": ["I2: diamond DAG valid"],
  "allowed_paths": ["src/a/**"],
  "required_checks": ["check"],
  "work_category": "cli",
  "task_dependencies": ["B", "C"]
}
EOF
cat >"$DIAMOND_DIR/B.json" <<'EOF'
{
  "id": "B",
  "title": "Mid B",
  "objective": "Diamond left",
  "expected_outcome": "Passes",
  "acceptance_criteria": ["pass"],
  "invariants": ["I2: diamond DAG valid"],
  "allowed_paths": ["src/b/**"],
  "required_checks": ["check"],
  "work_category": "cli",
  "task_dependencies": ["D"]
}
EOF
cat >"$DIAMOND_DIR/C.json" <<'EOF'
{
  "id": "C",
  "title": "Mid C",
  "objective": "Diamond right",
  "expected_outcome": "Passes",
  "acceptance_criteria": ["pass"],
  "invariants": ["I2: diamond DAG valid"],
  "allowed_paths": ["src/c/**"],
  "required_checks": ["check"],
  "work_category": "cli",
  "task_dependencies": ["D"]
}
EOF
cat >"$DIAMOND_DIR/D.json" <<'EOF'
{
  "id": "D",
  "title": "Leaf D",
  "objective": "Diamond sink",
  "expected_outcome": "Passes",
  "acceptance_criteria": ["pass"],
  "invariants": ["I2: diamond DAG valid"],
  "allowed_paths": ["src/d/**"],
  "required_checks": ["check"],
  "work_category": "cli",
  "task_dependencies": []
}
EOF
set +e
dia_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$DIAMOND_DIR/A.json" --dag "$DIAMOND_DIR" 2>&1)
dia_rc=$?
set -e
if [ "$dia_rc" -eq 0 ]; then
  pass "i2_allow_valid_diamond_dag"
else
  fail "i2_allow_valid_diamond_dag" "rc=$dia_rc out=$dia_out"
fi

# 7. I3: Verification ledger (verify init -> verify record -> verify check).
LEDGER_WORK="$TMP_ROOT_HOST/ledger-work"
mkdir -p -- "$LEDGER_WORK"
LEDGER_FILE="$LEDGER_WORK/custom-ledger.json"
VERIFY_CONTRACT="$TMP_ROOT_HOST/verify-contract.json"
cat >"$VERIFY_CONTRACT" <<'EOF'
{
  "title": "Ledger contract",
  "objective": "Test ledger invariant coverage",
  "expected_outcome": "All invariants map to passing tests",
  "acceptance_criteria": ["check passes when complete"],
  "invariants": [
    "I1: Overlap rejected",
    {"id": "I2", "description": "DAG cycles rejected"},
    "I3: Unmapped invariant fails verify check"
  ],
  "allowed_paths": ["src/**"],
  "required_checks": ["check"],
  "work_category": "cli"
}
EOF

set +e
v_init_out=$(sh -- "$SLOPHOUND_BIN" verify init --ledger "$LEDGER_FILE" --contract "$VERIFY_CONTRACT" 2>&1)
v_init_rc=$?
set -e
if [ "$v_init_rc" -eq 0 ] && [ -f "$LEDGER_FILE" ] && json_validate_object "$LEDGER_FILE"; then
  pass "i3_verify_init_creates_ledger"
else
  fail "i3_verify_init_creates_ledger" "rc=$v_init_rc out=$v_init_out"
fi

set +e
v_empty_out=$(sh -- "$SLOPHOUND_BIN" verify check --ledger "$LEDGER_FILE" --contract "$VERIFY_CONTRACT" 2>&1)
v_empty_rc=$?
set -e
if [ "$v_empty_rc" -eq 1 ]; then
  pass "i3_verify_check_fails_on_empty_ledger"
else
  fail "i3_verify_check_fails_on_empty_ledger" "rc=$v_empty_rc out=$v_empty_out"
fi

set +e
v_rec1_out=$(sh -- "$SLOPHOUND_BIN" verify record \
  --ledger "$LEDGER_FILE" \
  --block "ContractValidator" \
  --state "schema/task-contract.v1.json, lib/contract.sh" \
  --preconditions "Valid JSON or Issue Form markdown input" \
  --postconditions "Exit 0 on valid contract, exit 1 on overlap or cycle" \
  --invariants "I1,I2" \
  --failure-modes "Prints violating glob or cycle path and exits 1" \
  --test "i1_reject_exact_allowed_protected_overlap" 2>&1)
v_rec1_rc=$?
v_miss_out=$(sh -- "$SLOPHOUND_BIN" verify check --ledger "$LEDGER_FILE" --contract "$VERIFY_CONTRACT" 2>&1)
v_miss_rc=$?
set -e
if [ "$v_rec1_rc" -eq 0 ] && [ "$v_miss_rc" -eq 1 ] && printf '%s' "$v_miss_out" | grep -q 'I3'; then
  pass "i3_verify_check_fails_when_invariant_unmapped"
else
  fail "i3_verify_check_fails_when_invariant_unmapped" "rec_rc=$v_rec1_rc check_rc=$v_miss_rc out=$v_miss_out"
fi

set +e
v_rec2_out=$(sh -- "$SLOPHOUND_BIN" verify record \
  --ledger "$LEDGER_FILE" \
  --block "VerificationLedger" \
  --state ".slophound-ledger.json" \
  --preconditions "Initialized ledger JSON" \
  --postconditions "All block and contract invariants mapped to tests" \
  --invariants "I3" \
  --failure-modes "Exits 1 listing missing invariants" \
  --test "i3_verify_check_fails_when_invariant_unmapped" 2>&1)
v_rec2_rc=$?
v_ok_out=$(sh -- "$SLOPHOUND_BIN" verify check --ledger "$LEDGER_FILE" --contract "$VERIFY_CONTRACT" 2>&1)
v_ok_rc=$?
set -e
if [ "$v_rec2_rc" -eq 0 ] && [ "$v_ok_rc" -eq 0 ]; then
  pass "i3_verify_check_passes_when_all_invariants_mapped"
else
  fail "i3_verify_check_passes_when_all_invariants_mapped" "rec_rc=$v_rec2_rc check_rc=$v_ok_rc out=$v_ok_out"
fi

DEFAULT_LEDGER_DIR="$TMP_ROOT_HOST/default-ledger"
mkdir -p -- "$DEFAULT_LEDGER_DIR"
set +e
def_out=$(
  cd -- "$DEFAULT_LEDGER_DIR"
  sh -- "$SLOPHOUND_BIN" verify init >/dev/null 2>&1 &&
  sh -- "$SLOPHOUND_BIN" verify record \
    --block "Core" \
    --state "ledger" \
    --preconditions "init done" \
    --postconditions "recorded" \
    --invariants "I1: default ledger works" \
    --failure-modes "exit 1" \
    --test "test_default_ledger" >/dev/null 2>&1 &&
  sh -- "$SLOPHOUND_BIN" verify check 2>&1
)
def_rc=$?
set -e
if [ "$def_rc" -eq 0 ] && [ -f "$DEFAULT_LEDGER_DIR/.slophound-ledger.json" ]; then
  pass "verify_defaults_to_dot_slophound_ledger_json"
else
  fail "verify_defaults_to_dot_slophound_ledger_json" "rc=$def_rc out=$def_out"
fi

# 8. Additional adversarial coverage: file-in-glob overlap (src/foo.sh vs src/**), bad required_checks, mixed .md/.json DAG, repeated verify flags.
OV_FILE_GLOB="$TMP_ROOT_HOST/ov-file-glob.json"
cat >"$OV_FILE_GLOB" <<'EOF'
{
  "title": "File inside protected glob",
  "objective": "Reject src/foo.sh when src/** is protected",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: no overlap"],
  "allowed_paths": ["src/foo.sh"],
  "protected_paths": ["src/**"],
  "required_checks": ["check"],
  "work_category": "cli"
}
EOF
set +e
ov5_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$OV_FILE_GLOB" 2>&1)
ov5_rc=$?
set -e
if [ "$ov5_rc" -eq 1 ]; then
  pass "i1_reject_file_inside_protected_glob"
else
  fail "i1_reject_file_inside_protected_glob" "rc=$ov5_rc out=$ov5_out"
fi

BAD_CHK="$TMP_ROOT_HOST/bad-checks.json"
cat >"$BAD_CHK" <<'EOF'
{
  "title": "Bad required check",
  "objective": "Reject shell metacharacters in required_checks",
  "expected_outcome": "Validation fails",
  "acceptance_criteria": ["fail cleanly"],
  "invariants": ["I1: valid check names"],
  "allowed_paths": ["src/**"],
  "required_checks": ["check;rm -rf /"],
  "work_category": "security"
}
EOF
set +e
chk_out=$(sh -- "$SLOPHOUND_BIN" contract validate "$BAD_CHK" 2>&1)
chk_rc=$?
set -e
if [ "$chk_rc" -eq 1 ]; then
  pass "reject_invalid_required_checks_characters"
else
  fail "reject_invalid_required_checks_characters" "rc=$chk_rc out=$chk_out"
fi

MIXED_DAG="$TMP_ROOT_HOST/mixed-dag"
mkdir -p -- "$MIXED_DAG"
cat >"$MIXED_DAG/3.md" <<'EOF'
# feat: base task 3

### Work Category
cli

### Priority (0-9)
1

### Objective
Base task in Markdown

### Expected Outcome
Valid leaf node

### Acceptance Criteria
- [ ] Done

### Invariants
- [ ] I1: Leaf

### Allowed Paths
src/base/**

### Required Checks
check

### Task Dependencies
none
EOF
cat >"$MIXED_DAG/4.json" <<'EOF'
{
  "id": 4,
  "title": "Dependent task 4",
  "objective": "Depends on #3 Markdown issue",
  "expected_outcome": "Passes mixed DAG validation",
  "acceptance_criteria": ["pass"],
  "invariants": ["I2: mixed DAG passes"],
  "allowed_paths": ["src/next/**"],
  "required_checks": ["check"],
  "work_category": "cli",
  "task_dependencies": ["#3"]
}
EOF
set +e
mix_out=$(sh -- "$SLOPHOUND_BIN" contract validate --dag "$MIXED_DAG" 2>&1)
mix_rc=$?
set -e
if [ "$mix_rc" -eq 0 ]; then
  pass "i2_mixed_markdown_and_json_dag_with_hash_ref_passes"
else
  fail "i2_mixed_markdown_and_json_dag_with_hash_ref_passes" "rc=$mix_rc out=$mix_out"
fi

REP_LEDGER="$TMP_ROOT_HOST/rep-ledger.json"
set +e
sh -- "$SLOPHOUND_BIN" verify init --ledger "$REP_LEDGER" --contract "$VERIFY_CONTRACT" >/dev/null 2>&1
rep_rec_rc=0
sh -- "$SLOPHOUND_BIN" verify record \
  --ledger "$REP_LEDGER" \
  --block "AllInOne" \
  --state "all" \
  --preconditions "pre" \
  --postconditions "post" \
  --invariants "I1" \
  --invariants "I2" \
  --invariants "I3" \
  --failure-modes "fail" \
  --test "t1" \
  --test "t2" >/dev/null 2>&1 || rep_rec_rc=$?
rep_chk_out=$(sh -- "$SLOPHOUND_BIN" verify check --ledger "$REP_LEDGER" 2>&1)
rep_chk_rc=$?
set -e
if [ "$rep_rec_rc" -eq 0 ] && [ "$rep_chk_rc" -eq 0 ]; then
  pass "i3_repeated_invariants_and_test_flags_and_stored_contract_check"
else
  fail "i3_repeated_invariants_and_test_flags_and_stored_contract_check" "rec=$rep_rec_rc chk=$rep_chk_rc out=$rep_chk_out"
fi

printf 'contract tests: %s passed, %s failed\n' "$PASS_COUNT" "$FAIL_COUNT"
[ "$FAIL_COUNT" -eq 0 ]
