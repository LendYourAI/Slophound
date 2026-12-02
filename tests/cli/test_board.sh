#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
SLOPHOUND_BIN="$ROOT_DIR/bin/slophound"

. "$ROOT_DIR/lib/json.sh"
PY_BIN=$(json__backend_bin)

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

# Set up isolated bare origin + cloned work repo.
ORIGIN_GIT="$TMP_ROOT_HOST/origin.git"
WORK_REPO="$TMP_ROOT_HOST/work"
git init --bare -q -- "$ORIGIN_GIT"
git clone -q -- "$ORIGIN_GIT" "$WORK_REPO"
(
  cd -- "$WORK_REPO"
  git config user.name "Slophound Test"
  git config user.email "test@slophound.local"
  git checkout -b main -q 2>/dev/null || git checkout -q main
  printf 'hello\n' >README.md
  git add README.md
  git commit -q -m "chore: initial commit"
  git push -q -u origin main
)

# Set up mock gh CLI backed by JSON fixtures in MOCK_STATE.
# Keep MOCK_BIN as POSIX path (no drive colon) so PATH="$MOCK_BIN:$PATH" works in MSYS sh.
MOCK_BIN="$TMP_ROOT/mock-bin"
MOCK_BIN_HOST="$TMP_ROOT_HOST/mock-bin"
MOCK_STATE="$TMP_ROOT_HOST/mock-state"
MOCK_LOG="$MOCK_STATE/gh-calls.log"
MOCK_COMMENTS="$MOCK_STATE/gh-comments.log"
mkdir -p -- "$MOCK_BIN" "$MOCK_STATE"

cat >"$MOCK_BIN/mock_gh.py" <<'PYEOF'
import json
import os
import sys
import urllib.parse

state_dir = os.environ["MOCK_GH_STATE"]
log_path = os.path.join(state_dir, "gh-calls.log")
comments_path = os.path.join(state_dir, "gh-comments.log")

args = sys.argv[1:]
with open(log_path, "a", encoding="utf-8") as fh:
    fh.write(" ".join(args) + "\n")

def load_json(name, default):
    p = os.path.join(state_dir, name)
    if not os.path.exists(p):
        return default
    with open(p, "r", encoding="utf-8") as fh:
        return json.load(fh)

if len(args) >= 2 and args[0] == "api":
    # Parse flags after 'api'
    paginate = False
    jq_expr = None
    endpoint = None
    i = 1
    while i < len(args):
        a = args[i]
        if a == "--paginate":
            paginate = True
            i += 1
        elif a == "--jq" and i + 1 < len(args):
            jq_expr = args[i + 1]
            i += 2
        elif a.startswith("-"):
            i += 1
        else:
            endpoint = a
            i += 1

    if endpoint == "user":
        if jq_expr == ".login":
            sys.stdout.write("mock-agent\n")
        else:
            sys.stdout.write(json.dumps({"login": "mock-agent"}) + "\n")
        sys.exit(0)

    if endpoint and endpoint.endswith("/branches"):
        pages = load_json("branches_pages.json", [[]])
        if paginate:
            for page in pages:
                sys.stdout.write(json.dumps(page) + "\n")
        else:
            sys.stdout.write(json.dumps(pages[0] if pages else []) + "\n")
        sys.exit(0)

    if endpoint and "/commits/" in endpoint:
        branch_name = urllib.parse.unquote(endpoint.split("/commits/", 1)[1])
        commits = load_json("commits.json", {})
        date_val = commits.get(branch_name)
        if not date_val:
            sys.stderr.write(f"mock gh: commit not found for {branch_name}\n")
            sys.exit(1)
        payload = {"sha": "deadbeef", "commit": {"committer": {"date": date_val}}}
        if jq_expr == ".commit.committer.date":
            sys.stdout.write(date_val + "\n")
        else:
            sys.stdout.write(json.dumps(payload) + "\n")
        sys.exit(0)

    sys.stderr.write(f"mock gh: unexpected api call: {args}\n")
    sys.exit(1)

if len(args) >= 2 and args[0] == "issue":
    sub = args[1]
    issues = load_json("issues.json", [])

    if sub == "list":
        label_filter = None
        i = 2
        while i < len(args):
            if args[i] == "--label" and i + 1 < len(args):
                label_filter = args[i + 1]
                i += 2
            elif args[i] in ("--repo", "-R", "--state", "--limit", "--json") and i + 1 < len(args):
                i += 2
            else:
                i += 1
        matched = []
        for iss in issues:
            labels = [lbl["name"] for lbl in iss.get("labels", [])]
            if label_filter is None or label_filter in labels:
                matched.append(iss)
        sys.stdout.write(json.dumps(matched) + "\n")
        sys.exit(0)

    if sub == "view":
        num = int(args[2])
        for iss in issues:
            if iss["number"] == num:
                sys.stdout.write(json.dumps(iss) + "\n")
                sys.exit(0)
        sys.stderr.write(f"mock gh: issue {num} not found\n")
        sys.exit(1)

    if sub == "edit":
        sys.exit(0)

    if sub == "comment":
        num = args[2]
        body_text = ""
        i = 3
        while i < len(args):
            if args[i] in ("--body-file", "-F") and i + 1 < len(args):
                if args[i + 1] == "-":
                    body_text = sys.stdin.read()
                else:
                    with open(args[i + 1], "r", encoding="utf-8") as bfh:
                        body_text = bfh.read()
                i += 2
            elif args[i] in ("--body", "-b") and i + 1 < len(args):
                body_text = args[i + 1]
                i += 2
            elif args[i] in ("--repo", "-R") and i + 1 < len(args):
                i += 2
            else:
                i += 1
        with open(comments_path, "a", encoding="utf-8") as cfh:
            cfh.write(f"=== ISSUE #{num} ===\n{body_text}\n")
        sys.exit(0)

if len(args) >= 2 and args[0] == "repo" and args[1] == "view":
    sys.stdout.write("acme/demo\n")
    sys.exit(0)

sys.stderr.write(f"mock gh: unsupported command: {args}\n")
sys.exit(1)
PYEOF

cat >"$MOCK_BIN/gh" <<EOF
#!/bin/sh
exec "$PY_BIN" "$MOCK_BIN_HOST/mock_gh.py" "\$@"
EOF
chmod +x -- "$MOCK_BIN/gh"

OLD_PATH=$PATH
export MOCK_GH_STATE="$MOCK_STATE"
PATH="$MOCK_BIN:$PATH"

reset_mock_logs() {
  : >"$MOCK_LOG"
  : >"$MOCK_COMMENTS"
}

write_fixture_script="$TMP_ROOT_HOST/write_fixtures.py"
cat >"$write_fixture_script" <<'PYEOF'
import json
import os
import sys
import urllib.parse

state_dir = os.environ["MOCK_GH_STATE"]
mode = sys.argv[1]

if mode == "i1_pagination":
    # 35 branches across 2 pages; feat/10-late-branch on page 2 has recent commit.
    page1 = [{"name": f"chore/99{i}-dummy-{i}", "commit": {"sha": f"aa{i}"}} for i in range(1, 31)]
    page2 = [
        {"name": "main", "commit": {"sha": "bb0"}},
        {"name": "feat/10-late-branch", "commit": {"sha": "bb1"}},
        {"name": "feat/11-stale-branch", "commit": {"sha": "bb2"}},
        {"name": "chore/998-tail-a", "commit": {"sha": "bb3"}},
        {"name": "chore/999-tail-b", "commit": {"sha": "bb4"}},
    ]
    commits = {
        "feat/10-late-branch": "2026-01-10T11:30:00Z",  # 30m before now=12:00
        "feat/11-stale-branch": "2026-01-10T07:00:00Z", # 5h before now=12:00
    }
    issues = [
        {
            "number": 10,
            "title": "feat: kept alive by page 2 branch",
            "assignees": [{"login": "alice"}],
            "labels": [{"name": "status:in-progress"}],
            "comments": [
                {"createdAt": "2026-01-10T07:00:00Z", "body": "Claimed-By: @alice\nBranch: feat/10-late-branch"}
            ],
        },
        {
            "number": 11,
            "title": "feat: truly expired issue",
            "assignees": [{"login": "bob"}],
            "labels": [{"name": "status:in-progress"}],
            "comments": [
                {"createdAt": "2026-01-10T07:00:00Z", "body": "Claimed-By: @bob\nBranch: feat/11-stale-branch"}
            ],
        },
    ]
elif mode == "i2_chatter":
    page1 = [{"name": "feat/12-stale-wip", "commit": {"sha": "cc1"}}]
    pages = [page1]
    commits = {"feat/12-stale-wip": "2026-01-10T08:00:00Z"}
    issues = [
        {
            "number": 12,
            "title": "fix: unrelated chatter must not extend lease",
            "assignees": [{"login": "carol"}],
            "labels": [{"name": "status:in-progress"}],
            "comments": [
                {"createdAt": "2026-01-10T08:50:00Z", "body": "Claimed-By: @carol\nBranch: feat/12-stale-wip"},
                {"createdAt": "2026-01-10T11:50:00Z", "body": "Just checking in — any blockers here?"},
            ],
        }
    ]
    with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
        json.dump(pages, f)
    with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
        json.dump(commits, f)
    with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
        json.dump(issues, f)
    sys.exit(0)
elif mode == "i4_boundaries":
    # now will be tested at 12:00:00Z
    # 14: in-progress claimed at 09:01:00Z -> age 2h59m -> active
    # 15: in-progress claimed at 08:59:00Z -> age 3h01m -> expired
    # 16: paused-quota paused at 06:01:00Z -> age 5h59m -> active
    # 17: paused-quota paused at 05:59:00Z -> age 6h01m -> expired
    pages = [[]]
    commits = {}
    issues = [
        {
            "number": 14,
            "title": "feat: in-progress 2h59m",
            "assignees": [{"login": "dev1"}],
            "labels": [{"name": "status:in-progress"}],
            "comments": [{"createdAt": "2026-01-10T09:01:00Z", "body": "Claimed-By: @dev1"}],
        },
        {
            "number": 15,
            "title": "feat: in-progress 3h01m",
            "assignees": [{"login": "dev2"}],
            "labels": [{"name": "status:in-progress"}],
            "comments": [{"createdAt": "2026-01-10T08:59:00Z", "body": "Claimed-By: @dev2"}],
        },
        {
            "number": 16,
            "title": "feat: paused 5h59m",
            "assignees": [{"login": "dev3"}],
            "labels": [{"name": "status:paused-quota"}],
            "comments": [{"createdAt": "2026-01-10T06:01:00Z", "body": "Status: status:paused-quota (hold extended +6h)"}],
        },
        {
            "number": 17,
            "title": "feat: paused 6h01m",
            "assignees": [{"login": "dev4"}],
            "labels": [{"name": "status:paused-quota"}],
            "comments": [{"createdAt": "2026-01-10T05:59:00Z", "body": "Status: status:paused-quota (hold extended +6h)"}],
        },
    ]
    with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
        json.dump(pages, f)
    with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
        json.dump(commits, f)
    with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
        json.dump(issues, f)
    sys.exit(0)
elif mode == "claim_scenarios":
    pages = [[]]
    commits = {}
    issues = [
        {
            "number": 20,
            "title": "feat: Add OAuth2 & PKCE Support $(whoami) `id`!",
            "body": "Implement OAuth2 cleanly",
            "assignees": [],
            "labels": [{"name": "status:ready"}],
            "comments": [],
        },
        {
            "number": 21,
            "title": "feat: Already Assigned Issue",
            "body": "Assigned",
            "assignees": [{"login": "other-user"}],
            "labels": [{"name": "status:ready"}],
            "comments": [],
        },
        {
            "number": 22,
            "title": "feat: Wrong Label Issue",
            "body": "In progress",
            "assignees": [],
            "labels": [{"name": "status:in-progress"}],
            "comments": [{"createdAt": "2026-01-10T11:50:00Z", "body": "Claimed-By: @someone"}],
        },
        {
            "number": 23,
            "title": "feat: Extremely Long Issue Title That Definitely Exceeds Sixty Characters In Total Length When Converted To Branch Name",
            "body": "Long title",
            "assignees": [],
            "labels": [{"name": "status:ready"}],
            "comments": [],
        },
    ]
    with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
        json.dump(pages, f)
    with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
        json.dump(commits, f)
    with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
        json.dump(issues, f)
    sys.exit(0)
elif mode == "unassigned_with_branch":
    pages = [[{"name": "feat/99-orphan", "commit": {"sha": "dd1"}}]]
    commits = {"feat/99-orphan": "2026-01-10T07:00:00Z"}
    issues = [
        {
            "number": 99,
            "title": "feat: unassigned stale issue with branch",
            "assignees": [],
            "labels": [{"name": "status:in-progress"}],
            "comments": [{"createdAt": "2026-01-10T07:00:00Z", "body": "Claimed-By: @ghost"}],
        }
    ]
    with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
        json.dump(pages, f)
    with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
        json.dump(commits, f)
    with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
        json.dump(issues, f)
    sys.exit(0)
elif mode == "encoded_branch":
    bname = "feat/88-bug#1?x%20y"
    pages = [[{"name": bname, "commit": {"sha": "ee1"}}]]
    commits = {bname: "2026-01-10T11:30:00Z"}
    issues = [
        {
            "number": 88,
            "title": "fix: encoded branch lookup",
            "assignees": [{"login": "dana"}],
            "labels": [{"name": "status:in-progress"}],
            "comments": [{"createdAt": "2026-01-10T07:00:00Z", "body": "Claimed-By: @dana"}],
        }
    ]
    with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
        json.dump(pages, f)
    with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
        json.dump(commits, f)
    with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
        json.dump(issues, f)
    sys.exit(0)
elif mode == "empty_active":
    pages = [[{"name": "main", "commit": {"sha": "ff1"}}]]
    commits = {}
    issues = []
    with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
        json.dump(pages, f)
    with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
        json.dump(commits, f)
    with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
        json.dump(issues, f)
    sys.exit(0)

with open(os.path.join(state_dir, "branches_pages.json"), "w", encoding="utf-8") as f:
    json.dump([page1, page2], f)
with open(os.path.join(state_dir, "commits.json"), "w", encoding="utf-8") as f:
    json.dump(commits, f)
with open(os.path.join(state_dir, "issues.json"), "w", encoding="utf-8") as f:
    json.dump(issues, f)
PYEOF

# Test 1 (I1): Paginated branches >30 prevents false expiry on page 2 branch while expiring stale issue #11.
"$PY_BIN" "$write_fixture_script" i1_pagination
reset_mock_logs
set +e
sweep_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
sweep_rc=$?
set -e
if [ "$sweep_rc" -eq 0 ] \
  && grep -q -- '--paginate' "$MOCK_LOG" \
  && grep -q '^issue edit 11 ' "$MOCK_LOG" \
  && grep -q -- '--remove-assignee bob' "$MOCK_LOG" \
  && ! grep -q '^issue edit 10 ' "$MOCK_LOG" \
  && grep -q 'feat/11-stale-branch' "$MOCK_COMMENTS"; then
  pass "i1_sweep_paginates_over_30_branches_and_preserves_branch_ref"
else
  fail "i1_sweep_paginates_over_30_branches_and_preserves_branch_ref" "rc=$sweep_rc out=$sweep_out log=$(cat -- "$MOCK_LOG")"
fi

# Test 2 (I2): Unrelated issue chatter does NOT extend a stale lease.
"$PY_BIN" "$write_fixture_script" i2_chatter
reset_mock_logs
set +e
sweep_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
sweep_rc=$?
set -e
if [ "$sweep_rc" -eq 0 ] \
  && grep -q '^issue edit 12 ' "$MOCK_LOG" \
  && grep -q -- '--remove-assignee carol' "$MOCK_LOG" \
  && grep -q 'feat/12-stale-wip' "$MOCK_COMMENTS"; then
  pass "i2_unrelated_chatter_does_not_extend_lease"
else
  fail "i2_unrelated_chatter_does_not_extend_lease" "rc=$sweep_rc out=$sweep_out"
fi

# Test 3 (I4): Deterministic --now TTL boundaries for 3h in-progress and 6h paused-quota.
"$PY_BIN" "$write_fixture_script" i4_boundaries
reset_mock_logs
set +e
sweep_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
sweep_rc=$?
set -e
if [ "$sweep_rc" -eq 0 ] \
  && ! grep -q '^issue edit 14 ' "$MOCK_LOG" \
  && grep -q '^issue edit 15 ' "$MOCK_LOG" \
  && ! grep -q '^issue edit 16 ' "$MOCK_LOG" \
  && grep -q '^issue edit 17 ' "$MOCK_LOG"; then
  pass "i4_ttl_boundaries_3h_and_6h"
else
  fail "i4_ttl_boundaries_3h_and_6h" "rc=$sweep_rc log=$(cat -- "$MOCK_LOG")"
fi

# Test 4: sweep --dry-run does not mutate GitHub issues.
reset_mock_logs
set +e
dry_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --dry-run --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
dry_rc=$?
set -e
if [ "$dry_rc" -eq 0 ] && ! grep -q '^issue edit ' "$MOCK_LOG" && ! grep -q '^issue comment ' "$MOCK_LOG"; then
  pass "sweep_dry_run_makes_zero_mutations"
else
  fail "sweep_dry_run_makes_zero_mutations" "rc=$dry_rc log=$(cat -- "$MOCK_LOG")"
fi

# Test 5 (I3): claim refuses already-assigned or non-status:ready issues with zero mutations.
"$PY_BIN" "$write_fixture_script" claim_scenarios
reset_mock_logs
set +e
assigned_err=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 21 --repo acme/demo --no-sweep 2>&1)
assigned_rc=$?
set -e
cur_branch_21=$(cd -- "$WORK_REPO" && git rev-parse --abbrev-ref HEAD)
if [ "$assigned_rc" -eq 1 ] && [ "$cur_branch_21" = "main" ] \
  && printf '%s' "$assigned_err" | grep -q 'already assigned' \
  && ! grep -q '^issue edit ' "$MOCK_LOG" && ! grep -q '^issue comment ' "$MOCK_LOG"; then
  pass "i3_claim_refuses_assigned_issue_without_mutations"
else
  fail "i3_claim_refuses_assigned_issue_without_mutations" "rc=$assigned_rc branch=$cur_branch_21 err=$assigned_err"
fi

reset_mock_logs
set +e
non_ready_err=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 22 --repo acme/demo --no-sweep 2>&1)
non_ready_rc=$?
set -e
cur_branch_22=$(cd -- "$WORK_REPO" && git rev-parse --abbrev-ref HEAD)
if [ "$non_ready_rc" -eq 1 ] && [ "$cur_branch_22" = "main" ] \
  && printf '%s' "$non_ready_err" | grep -q 'status:ready' \
  && ! grep -q '^issue edit ' "$MOCK_LOG" && ! grep -q '^issue comment ' "$MOCK_LOG"; then
  pass "i3_claim_refuses_non_ready_issue_without_mutations"
else
  fail "i3_claim_refuses_non_ready_issue_without_mutations" "rc=$non_ready_rc branch=$cur_branch_22 err=$non_ready_err"
fi

# Test 6: claim happy path — runs sweep, sanitizes slug safely (no eval), creates branch from origin/main, assigns @me, swaps labels, posts Claimed-By comment.
reset_mock_logs
set +e
claim_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 20 --repo acme/demo --agent test-bot --now 2026-01-10T12:00:00Z 2>&1)
claim_rc=$?
set -e
cur_branch_20=$(cd -- "$WORK_REPO" && git rev-parse --abbrev-ref HEAD)
if [ "$claim_rc" -eq 0 ] \
  && [ "$cur_branch_20" = "feat/20-add-oauth2-pkce-support-whoami-id" ] \
  && grep -q '^issue list ' "$MOCK_LOG" \
  && grep -q '^issue edit 20 .*--add-assignee @me.*--remove-label status:ready.*--add-label status:in-progress' "$MOCK_LOG" \
  && grep -q 'Claimed-By: @mock-agent (test-bot)' "$MOCK_COMMENTS" \
  && grep -q 'Branch: feat/20-add-oauth2-pkce-support-whoami-id' "$MOCK_COMMENTS" \
  && grep -q 'Lease-Expires: 2026-01-10T15:00:00Z' "$MOCK_COMMENTS"; then
  pass "claim_happy_path_creates_branch_edits_issue_and_posts_lease"
else
  fail "claim_happy_path_creates_branch_edits_issue_and_posts_lease" "rc=$claim_rc branch=$cur_branch_20 out=$claim_out log=$(cat -- "$MOCK_LOG") comments=$(cat -- "$MOCK_COMMENTS")"
fi

# Test 7: Long title slug truncation <= 60 chars and no trailing dash.
(cd -- "$WORK_REPO" && git checkout -q main)
reset_mock_logs
set +e
claim_long_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 23 --repo acme/demo --no-sweep --now 2026-01-10T12:00:00Z 2>&1)
claim_long_rc=$?
set -e
cur_branch_23=$(cd -- "$WORK_REPO" && git rev-parse --abbrev-ref HEAD)
branch_len=${#cur_branch_23}
if [ "$claim_long_rc" -eq 0 ] && [ "$branch_len" -le 60 ] && ! grep -q '^issue list ' "$MOCK_LOG"; then
  case "$cur_branch_23" in
    feat/23-*[^-]) pass "claim_truncates_branch_to_60_chars_and_respects_no_sweep" ;;
    *) fail "claim_truncates_branch_to_60_chars_and_respects_no_sweep" "trailing dash or bad format: $cur_branch_23" ;;
  esac
else
  fail "claim_truncates_branch_to_60_chars_and_respects_no_sweep" "rc=$claim_long_rc len=$branch_len branch=$cur_branch_23"
fi

# Test 8: ping posts /ping heartbeat comment safely (even with leading dash or spaces in note).
reset_mock_logs
set +e
ping_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" ping 20 --repo acme/demo -- "--flag-like investigating race" 2>&1)
ping_rc=$?
set -e
if [ "$ping_rc" -eq 0 ] && grep -q '^/ping — active: --flag-like investigating race$' "$MOCK_COMMENTS"; then
  pass "ping_posts_heartbeat_comment_safely"
else
  fail "ping_posts_heartbeat_comment_safely" "rc=$ping_rc out=$ping_out comments=$(cat -- "$MOCK_COMMENTS")"
fi

# Test 9: pause swaps status:in-progress -> status:paused-quota and posts +6h handoff comment.
reset_mock_logs
set +e
pause_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" pause 20 --repo acme/demo --pr 42 --completed "block 1 done" --next "finish block 2" --verification "tests 5/5" --now 2026-01-10T12:00:00Z 2>&1)
pause_rc=$?
set -e
if [ "$pause_rc" -eq 0 ] \
  && grep -q '^issue edit 20 .*--remove-label status:in-progress.*--add-label status:paused-quota' "$MOCK_LOG" \
  && grep -q 'Status: status:paused-quota (hold extended +6h to 2026-01-10T18:00:00Z)' "$MOCK_COMMENTS" \
  && grep -q 'Branch / Draft PR: feat/23-.* (#42)' "$MOCK_COMMENTS" \
  && grep -q 'Completed: block 1 done' "$MOCK_COMMENTS" \
  && grep -q 'Next Step: finish block 2' "$MOCK_COMMENTS" \
  && grep -q 'Verification State: tests 5/5' "$MOCK_COMMENTS"; then
  pass "pause_swaps_label_and_posts_handoff_checkpoint"
else
  fail "pause_swaps_label_and_posts_handoff_checkpoint" "rc=$pause_rc out=$pause_out comments=$(cat -- "$MOCK_COMMENTS")"
fi

# Test 10: pause rejects missing required flags with exit 2 and zero mutations.
reset_mock_logs
set +e
pause_bad_err=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" pause 20 --repo acme/demo --completed "only one" 2>&1)
pause_bad_rc=$?
set -e
if [ "$pause_bad_rc" -eq 2 ] && printf '%s' "$pause_bad_err" | grep -q -- '--next' && ! grep -q '^issue edit ' "$MOCK_LOG"; then
  pass "pause_rejects_missing_required_fields"
else
  fail "pause_rejects_missing_required_fields" "rc=$pause_bad_rc err=$pause_bad_err"
fi

# Test 11: claim rejects invalid --type and invalid --slug with exit 2 and zero mutations.
reset_mock_logs
set +e
(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 20 --repo acme/demo --type invalid --no-sweep >/dev/null 2>&1)
bad_type_rc=$?
(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 20 --repo acme/demo --slug "Bad_Slug!" --no-sweep >/dev/null 2>&1)
bad_slug_rc=$?
set -e
if [ "$bad_type_rc" -eq 2 ] && [ "$bad_slug_rc" -eq 2 ] && [ ! -s "$MOCK_LOG" ]; then
  pass "claim_rejects_invalid_type_and_slug"
else
  fail "claim_rejects_invalid_type_and_slug" "type_rc=$bad_type_rc slug_rc=$bad_slug_rc log=$(cat -- "$MOCK_LOG")"
fi

# Test 12: auto-detect owner/repo from git origin URL (HTTPS and SSH) when --repo is omitted.
AUTO_HTTPS_REPO="$TMP_ROOT_HOST/auto-https"
AUTO_SSH_REPO="$TMP_ROOT_HOST/auto-ssh"
mkdir -p -- "$AUTO_HTTPS_REPO" "$AUTO_SSH_REPO"
(cd -- "$AUTO_HTTPS_REPO" && git init -q && git remote add origin "https://github.com/acme/widget-https.git")
(cd -- "$AUTO_SSH_REPO" && git init -q && git remote add origin "git@github.com:acme/widget-ssh.git")
reset_mock_logs
(cd -- "$AUTO_HTTPS_REPO" && sh -- "$SLOPHOUND_BIN" ping 77 -- "auto https" >/dev/null 2>&1)
(cd -- "$AUTO_SSH_REPO" && sh -- "$SLOPHOUND_BIN" ping 78 -- "auto ssh" >/dev/null 2>&1)
if grep -q '^issue comment 77 --repo acme/widget-https ' "$MOCK_LOG" \
  && grep -q '^issue comment 78 --repo acme/widget-ssh ' "$MOCK_LOG"; then
  pass "resolves_github_owner_repo_from_origin_remote"
else
  fail "resolves_github_owner_repo_from_origin_remote" "log=$(cat -- "$MOCK_LOG")"
fi

# Test 13: sweep respects custom lease_ttl_hours in .slophound.json.
"$PY_BIN" "$write_fixture_script" i4_boundaries
printf '{"version": 1, "lease_ttl_hours": 1, "quota_pause_ttl_hours": 2}\n' >"$WORK_REPO/.slophound.json"
reset_mock_logs
set +e
custom_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
custom_rc=$?
set -e
rm -f -- "$WORK_REPO/.slophound.json"
if [ "$custom_rc" -eq 0 ] \
  && grep -q '^issue edit 14 ' "$MOCK_LOG" \
  && grep -q '^issue edit 16 ' "$MOCK_LOG"; then
  pass "sweep_respects_custom_ttl_from_slophound_json"
else
  fail "sweep_respects_custom_ttl_from_slophound_json" "rc=$custom_rc out=$custom_out log=$(cat -- "$MOCK_LOG")"
fi

# Test 14: claim --resume checks out an existing remote WIP branch cleanly.
(
  cd -- "$WORK_REPO"
  git checkout -q -b feat/23-resume-test main
  printf 'wip\n' >wip.txt
  git add wip.txt
  git commit -q -m "wip: checkpoint"
  git push -q -u origin feat/23-resume-test
  git checkout -q main
  git branch -D -q feat/23-resume-test
)
"$PY_BIN" "$write_fixture_script" claim_scenarios
reset_mock_logs
set +e
resume_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 23 --repo acme/demo --slug resume-test --resume --no-sweep --now 2026-01-10T12:00:00Z 2>&1)
resume_rc=$?
set -e
cur_branch_res=$(cd -- "$WORK_REPO" && git rev-parse --abbrev-ref HEAD)
if [ "$resume_rc" -eq 0 ] && [ "$cur_branch_res" = "feat/23-resume-test" ] && [ -f "$WORK_REPO/wip.txt" ]; then
  pass "claim_resume_checks_out_existing_remote_branch"
else
  fail "claim_resume_checks_out_existing_remote_branch" "rc=$resume_rc branch=$cur_branch_res out=$resume_out"
fi

# Test 15 (Regression for MAJOR finding): unassigned status:in-progress issue with expired branch
# must NOT pass --remove-assignee "<branch>" and must still preserve branch reference in comment.
"$PY_BIN" "$write_fixture_script" unassigned_with_branch
reset_mock_logs
set +e
unassigned_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
unassigned_rc=$?
set -e
if [ "$unassigned_rc" -eq 0 ] \
  && grep -q '^issue edit 99 --repo acme/demo --remove-label status:in-progress --add-label status:ready$' "$MOCK_LOG" \
  && ! grep -q -- '--remove-assignee' "$MOCK_LOG" \
  && grep -q 'feat/99-orphan' "$MOCK_COMMENTS"; then
  pass "sweep_unassigned_issue_with_branch_does_not_shift_columns"
else
  fail "sweep_unassigned_issue_with_branch_does_not_shift_columns" "rc=$unassigned_rc out=$unassigned_out log=$(cat -- "$MOCK_LOG") comments=$(cat -- "$MOCK_COMMENTS")"
fi

# Test 16 (Regression for MINOR finding): special chars in branch name are percent-encoded for commits API.
"$PY_BIN" "$write_fixture_script" encoded_branch
reset_mock_logs
set +e
enc_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
enc_rc=$?
set -e
if [ "$enc_rc" -eq 0 ] \
  && grep -q '^api repos/acme/demo/commits/feat/88-bug%231%3Fx%2520y$' "$MOCK_LOG" \
  && ! grep -q '^issue edit 88 ' "$MOCK_LOG"; then
  pass "sweep_percent_encodes_branch_name_for_commit_lookup"
else
  fail "sweep_percent_encodes_branch_name_for_commit_lookup" "rc=$enc_rc out=$enc_out log=$(cat -- "$MOCK_LOG")"
fi

# Test 17 (Regression for MINOR finding): claim runs git fetch/checkout BEFORE gh issue edit,
# so a nonexistent --base leaves zero GitHub mutations.
(cd -- "$WORK_REPO" && git checkout -q main)
"$PY_BIN" "$write_fixture_script" claim_scenarios
reset_mock_logs
set +e
bad_base_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" claim 20 --repo acme/demo --base nonexistent-base --no-sweep 2>&1)
bad_base_rc=$?
set -e
if [ "$bad_base_rc" -ne 0 ] && ! grep -q '^issue edit ' "$MOCK_LOG" && ! grep -q '^issue comment ' "$MOCK_LOG"; then
  pass "claim_aborts_before_github_edit_if_git_fetch_fails"
else
  fail "claim_aborts_before_github_edit_if_git_fetch_fails" "rc=$bad_base_rc out=$bad_base_out log=$(cat -- "$MOCK_LOG")"
fi

# Test 18 (Regression for MINOR finding): sweep skips gh api --paginate when no active issues exist.
"$PY_BIN" "$write_fixture_script" empty_active
reset_mock_logs
set +e
empty_out=$(cd -- "$WORK_REPO" && sh -- "$SLOPHOUND_BIN" sweep --repo acme/demo --now 2026-01-10T12:00:00Z 2>&1)
empty_rc=$?
set -e
if [ "$empty_rc" -eq 0 ] && ! grep -q -- '--paginate' "$MOCK_LOG"; then
  pass "sweep_skips_branch_pagination_when_no_active_issues"
else
  fail "sweep_skips_branch_pagination_when_no_active_issues" "rc=$empty_rc out=$empty_out log=$(cat -- "$MOCK_LOG")"
fi

PATH=$OLD_PATH

if [ "$FAIL_COUNT" -ne 0 ]; then
  exit 1
fi
exit 0
