#!/bin/sh
# Task board lifecycle commands: sweep, claim, ping, pause.
# Uses stdlib Python (or jq fallback) via lib/json.sh; never uses eval on untrusted GitHub data.

if ! command -v json__backend_kind >/dev/null 2>&1; then
  _BOARD_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_BOARD_LIB_DIR/json.sh" ]; then
    . "$_BOARD_LIB_DIR/json.sh"
  fi
fi

if ! command -v config_load >/dev/null 2>&1; then
  _BOARD_LIB_DIR=${_BOARD_LIB_DIR:-$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)}
  if [ -f "$_BOARD_LIB_DIR/config.sh" ]; then
    . "$_BOARD_LIB_DIR/config.sh"
  fi
fi

sweep_usage() {
  cat <<'EOF'
Usage: slophound sweep [--now <ISO8601>] [--dry-run] [--repo <owner/repo>]

Options:
  --now <ISO8601>      Override current UTC timestamp (for deterministic sweeps)
  --dry-run            Report expired claims without modifying GitHub issues
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show sweep usage
EOF
}

claim_usage() {
  cat <<'EOF'
Usage: slophound claim <N> [options]

Options:
  --type <type>        Branch prefix (feat|fix|refactor|perf|test|docs|build|ci|chore|revert; default feat)
  --slug <slug>        Explicit kebab-case branch slug (derived from issue title if omitted)
  --agent <name>       Agent label recorded in Claimed-By comment (default slophound)
  --base <branch>      Base branch to branch from (default main)
  --no-sweep           Skip initial stale-lease sweep
  --resume             Check out existing local/remote branch instead of creating a new one
  --now <ISO8601>      Override current UTC timestamp
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show claim usage
EOF
}

ping_usage() {
  cat <<'EOF'
Usage: slophound ping <N> [--repo <owner/repo>] [--] [note...]

Options:
  --repo <owner/repo>  Target GitHub repository (defaults to origin remote)
  -h, --help           Show ping usage
EOF
}

pause_usage() {
  cat <<'EOF'
Usage: slophound pause <N> --completed <text> --next <text> --verification <text> [options]

Options:
  --completed <text>     Summary of completed work/invariants (required)
  --next <text>          Exact next step to resume (required)
  --verification <text>  Latest verification command/output summary (required)
  --pr <number>          Linked Draft PR number (optional)
  --branch <name>        Branch name (defaults to current git branch)
  --now <ISO8601>        Override current UTC timestamp
  --repo <owner/repo>    Target GitHub repository (defaults to origin remote)
  -h, --help             Show pause usage
EOF
}

board__require_gh() {
  if ! command -v gh >/dev/null 2>&1; then
    printf 'slophound: gh CLI is required for task-board commands\n' >&2
    return 2
  fi
  return 0
}

board__is_pos_int() {
  case "${1:-}" in
    ""|*[!0-9]*) return 1 ;;
    *)
      if [ "$1" -le 0 ] 2>/dev/null; then
        return 1
      fi
      return 0
      ;;
  esac
}

board__valid_branch_type() {
  case "${1:-}" in
    feat|fix|refactor|perf|test|docs|build|ci|chore|revert) return 0 ;;
    *) return 1 ;;
  esac
}

board__valid_branch_name() {
  branch=${1:-}
  [ -n "$branch" ] || return 1
  if [ "${#branch}" -gt 60 ]; then
    return 1
  fi
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    printf '%s' "$branch" | "$bin" -c 'import re, sys
b = sys.stdin.read()
pat = r"^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$"
sys.exit(0 if len(b) <= 60 and re.match(pat, b) else 1)
'
    return $?
  fi

  printf '%s\n' "$branch" | "$bin" -R -e 'test("^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$") and (length <= 60)' >/dev/null 2>&1
}

board__validate_now() {
  raw_now=${1:-}
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ -z "$raw_now" ]; then
    if [ "$kind" = "python" ]; then
      "$bin" -c 'import sys
from datetime import datetime, timezone
sys.stdout.buffer.write((datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ") + "\n").encode("utf-8"))
'
      return $?
    fi
    date -u +"%Y-%m-%dT%H:%M:%SZ"
    return $?
  fi

  if [ "$kind" = "python" ]; then
    printf '%s' "$raw_now" | "$bin" -c 'import sys
from datetime import datetime, timezone
raw = sys.stdin.read().strip()
if not raw:
    sys.exit(2)
norm = raw[:-1] + "+00:00" if raw.endswith("Z") else raw
try:
    dt = datetime.fromisoformat(norm)
except Exception:
    sys.exit(2)
if dt.tzinfo is None:
    dt = dt.replace(tzinfo=timezone.utc)
sys.stdout.buffer.write((dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ") + "\n").encode("utf-8"))
'
    return $?
  fi

  "$bin" -nr --arg ts "$raw_now" '($ts | fromdateiso8601 | todateiso8601)' 2>/dev/null || return 2
}

board__add_hours_iso() {
  base_iso=$1
  hours=$2
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    printf '%s' "$base_iso" | "$bin" -c 'import sys
from datetime import datetime, timedelta, timezone
raw = sys.stdin.read().strip()
hours = int(sys.argv[1])
norm = raw[:-1] + "+00:00" if raw.endswith("Z") else raw
dt = datetime.fromisoformat(norm).astimezone(timezone.utc) + timedelta(hours=hours)
sys.stdout.buffer.write((dt.strftime("%Y-%m-%dT%H:%M:%SZ") + "\n").encode("utf-8"))
' "$hours"
    return $?
  fi

  "$bin" -nr --arg ts "$base_iso" --argjson hrs "$hours" '($ts | fromdateiso8601 + ($hrs * 3600) | todateiso8601)'
}

board__resolve_repo() {
  explicit=${1:-}
  if [ -n "$explicit" ]; then
    case "$explicit" in
      -*|*/*/*|*[[:space:]]*)
        printf 'slophound: invalid --repo value (expected owner/repo): %s\n' "$explicit" >&2
        return 2
        ;;
      */*)
        owner=${explicit%%/*}
        name=${explicit#*/}
        if [ -n "$owner" ] && [ -n "$name" ]; then
          printf '%s\n' "$explicit"
          return 0
        fi
        ;;
    esac
    printf 'slophound: invalid --repo value (expected owner/repo): %s\n' "$explicit" >&2
    return 2
  fi

  remote_url=$(git remote get-url origin 2>/dev/null || true)
  if [ -n "$remote_url" ]; then
    kind=$(json__backend_kind) || return 2
    bin=$(json__backend_bin) || return 2
    parsed_repo=""
    if [ "$kind" = "python" ]; then
      parsed_repo=$(printf '%s' "$remote_url" | "$bin" -c 'import re, sys
u = sys.stdin.read().strip()
m = re.search(r"github\.com[:/]([^/]+)/([^/]+?)(?:\.git)?/?$", u)
if m:
    sys.stdout.buffer.write(f"{m.group(1)}/{m.group(2)}\n".encode("utf-8"))
' 2>/dev/null || true)
    else
      parsed_repo=$(printf '%s\n' "$remote_url" | sed -nE 's#^.*github\.com[:/]([^/]+)/([^/.]+)(\.git)?/?$#\1/\2#p')
    fi
    if [ -n "$parsed_repo" ]; then
      printf '%s\n' "$parsed_repo"
      return 0
    fi
  fi

  gh_repo=$(gh repo view --json nameWithOwner --jq .nameWithOwner 2>/dev/null | tr -d '\r' || true)
  if [ -n "$gh_repo" ]; then
    printf '%s\n' "$gh_repo"
    return 0
  fi

  printf 'slophound: unable to determine GitHub repository; pass --repo <owner/repo>\n' >&2
  return 2
}

board__post_comment() {
  repo=$1
  issue_num=$2
  body_text=$3

  if ! printf '%s\n' "$body_text" | gh issue comment "$issue_num" --repo "$repo" --body-file - >/dev/null; then
    printf 'slophound: failed to post comment on issue #%s\n' "$issue_num" >&2
    return 1
  fi
  return 0
}

board__parse_paginated_branches() {
  # Reads concatenated JSON arrays from gh api --paginate on stdin and prints one branch name per line
  # along with optional inline committer date (tab-separated: name<TAB>date).
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
raw = sys.stdin.read()
dec = json.JSONDecoder()
idx = 0
n = len(raw)
branches = []
while idx < n:
    while idx < n and raw[idx].isspace():
        idx += 1
    if idx >= n:
        break
    obj, next_idx = dec.raw_decode(raw, idx)
    idx = next_idx
    if isinstance(obj, list):
        branches.extend(obj)
    elif isinstance(obj, dict):
        branches.append(obj)
for b in branches:
    if not isinstance(b, dict):
        continue
    name = b.get("name") or ""
    if not name:
        continue
    commit = b.get("commit") if isinstance(b.get("commit"), dict) else {}
    inner_commit = commit.get("commit") if isinstance(commit.get("commit"), dict) else commit
    committer = inner_commit.get("committer") if isinstance(inner_commit.get("committer"), dict) else {}
    cdate = committer.get("date") or ""
    sys.stdout.buffer.write(f"{name}|{cdate}\n".encode("utf-8"))
'
    return $?
  fi

  "$bin" -rs '
    [ .[] | if type == "array" then .[] else . end ]
    | .[]
    | select(type == "object" and (.name // "") != "")
    | "\(.name)|\(.commit.commit.committer.date // .commit.committer.date // "")"
  '
}

board__urlencode_ref() {
  ref_val=${1:-}
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    printf '%s' "$ref_val" | "$bin" -c 'import sys, urllib.parse
sys.stdout.buffer.write((urllib.parse.quote(sys.stdin.read(), safe="/") + "\n").encode("utf-8"))
'
    return $?
  fi

  printf '%s' "$ref_val" | "$bin" -R -r 'split("/") | map(@uri) | join("/")'
}

board__extract_commit_date() {
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
data = json.load(sys.stdin)
commit = data.get("commit") if isinstance(data, dict) else {}
committer = commit.get("committer") if isinstance(commit, dict) else {}
date_val = committer.get("date") if isinstance(committer, dict) else ""
if date_val:
    sys.stdout.buffer.write((date_val + "\n").encode("utf-8"))
'
    return $?
  fi

  "$bin" -r '.commit.committer.date // empty'
}

board__eval_sweep_records() {
  # Stdin: in_progress JSON, split marker, paused JSON, split marker, branch_dates TSV.
  # Output: tab-separated expired/active records:
  #   expired(1|0) <TAB> number <TAB> status_label <TAB> ttl_hours <TAB> assignees_csv <TAB> branches_csv
  now_iso=$1
  in_prog_ttl=$2
  paused_ttl=$3
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, re, sys
from datetime import datetime, timezone

def parse_iso(s):
    if not s or not isinstance(s, str):
        return None
    s = s.strip()
    norm = s[:-1] + "+00:00" if s.endswith("Z") else s
    try:
        dt = datetime.fromisoformat(norm)
    except Exception:
        return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc)

now_dt = parse_iso(sys.argv[1])
in_prog_ttl = int(sys.argv[2])
paused_ttl = int(sys.argv[3])

payload = sys.stdin.read()
parts = payload.split("\n---SLOPHOUND_SPLIT---\n")
in_prog_list = json.loads(parts[0]) if len(parts) > 0 and parts[0].strip() else []
paused_list = json.loads(parts[1]) if len(parts) > 1 and parts[1].strip() else []
branch_tsv = parts[2] if len(parts) > 2 else ""

# Map issue_num_str -> list of (branch_name, branch_dt)
branch_map = {}
for line in branch_tsv.splitlines():
    if not line.strip():
        continue
    cols = line.split("|", 1)
    bname = cols[0]
    bdate = cols[1] if len(cols) > 1 else ""
    m = re.match(r"^[^/]+/([0-9]+)-", bname)
    if m:
        inum = m.group(1)
        branch_map.setdefault(inum, []).append((bname, parse_iso(bdate)))

# Deduplicate issues by number, prioritizing status:in-progress if both labels exist.
issues_by_num = {}
for status_lbl, ttl_hrs, items in [
    ("status:in-progress", in_prog_ttl, in_prog_list),
    ("status:paused-quota", paused_ttl, paused_list),
]:
    for iss in items:
        if not isinstance(iss, dict):
            continue
        num = iss.get("number")
        if num is None or num in issues_by_num:
            continue
        issues_by_num[num] = (status_lbl, ttl_hrs, iss)

markers = ("Claimed-By:", "/ping", "Status: status:paused-quota")

for num in sorted(issues_by_num.keys()):
    status_lbl, ttl_hrs, iss = issues_by_num[num]
    heartbeats = []
    for c in iss.get("comments") or []:
        if not isinstance(c, dict):
            continue
        body = c.get("body") or ""
        if any(m in body for m in markers):
            dt = parse_iso(c.get("createdAt") or "")
            if dt is not None:
                heartbeats.append(dt)

    matched_branches = []
    for bname, bdt in branch_map.get(str(num), []):
        matched_branches.append(bname)
        if bdt is not None:
            heartbeats.append(bdt)

    if not heartbeats:
        expired = 1
    else:
        latest = max(heartbeats)
        age_seconds = (now_dt - latest).total_seconds()
        expired = 1 if age_seconds > (ttl_hrs * 3600) else 0

    assignees = []
    for a in iss.get("assignees") or []:
        if isinstance(a, dict) and a.get("login"):
            assignees.append(a["login"])

    sys.stdout.buffer.write(
        (
            f"{expired}|{num}|{status_lbl}|{ttl_hrs}|"
            + ",".join(assignees)
            + "|"
            + ",".join(matched_branches)
            + "\n"
        ).encode("utf-8")
    )
' "$now_iso" "$in_prog_ttl" "$paused_ttl"
    return $?
  fi

  # jq fallback if Python is unavailable.
  "$bin" -Rs --arg now "$now_iso" --argjson in_ttl "$in_prog_ttl" --argjson p_ttl "$paused_ttl" '
    split("\n---SLOPHOUND_SPLIT---\n") as $parts |
    (($parts[0] // "[]") | if length == 0 then [] else fromjson end) as $in_prog |
    (($parts[1] // "[]") | if length == 0 then [] else fromjson end) as $paused |
    (($parts[2] // "") | split("\n") | map(select(length > 0) | split("|"))) as $branches |
    ($now | fromdateiso8601) as $now_epoch |
    (
      [($in_prog[] | {lbl: "status:in-progress", ttl: $in_ttl, iss: .}),
       ($paused[] | {lbl: "status:paused-quota", ttl: $p_ttl, iss: .})]
      | unique_by(.iss.number)
      | sort_by(.iss.number)
    )[] |
    .iss.number as $num |
    .lbl as $lbl |
    .ttl as $ttl |
    [
      .iss.comments[]? |
      select((.body // "") | (contains("Claimed-By:") or contains("/ping") or contains("Status: status:paused-quota"))) |
      (.createdAt // "" | try fromdateiso8601 catch empty)
    ] as $c_times |
    [
      $branches[] |
      select(.[0] | test("^[^/]+/" + ($num | tostring) + "-"))
    ] as $m_branches |
    [
      $m_branches[] | .[1] | select(length > 0) | try fromdateiso8601 catch empty
    ] as $b_times |
    ($c_times + $b_times) as $all_times |
    (if ($all_times | length) == 0 then 1
     elif ($now_epoch - ($all_times | max)) > ($ttl * 3600) then 1
     else 0 end) as $exp |
    ([.iss.assignees[]?.login // empty] | join(",")) as $asg |
    ([$m_branches[][0]] | join(",")) as $brs |
    "\($exp)|\($num)|\($lbl)|\($ttl)|\($asg)|\($brs)"
  '
}

cmd_sweep() {
  now_arg=""
  dry_run=0
  explicit_repo=""

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      --now)
        [ "$#" -ge 2 ] || { printf 'slophound sweep: --now requires a value\n' >&2; return 2; }
        now_arg=$2
        shift 2
        ;;
      --now=*)
        now_arg=${arg#--now=}
        shift
        ;;
      --dry-run)
        dry_run=1
        shift
        ;;
      --repo|-R)
        [ "$#" -ge 2 ] || { printf 'slophound sweep: %s requires a value\n' "$arg" >&2; return 2; }
        explicit_repo=$2
        shift 2
        ;;
      --repo=*)
        explicit_repo=${arg#--repo=}
        shift
        ;;
      -h|--help)
        sweep_usage
        return 0
        ;;
      *)
        printf 'slophound sweep: unknown argument: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  board__require_gh || return $?
  repo=$(board__resolve_repo "$explicit_repo") || return $?
  config_load "." || return 2
  in_prog_ttl=$(config_lease_ttl_hours)
  paused_ttl=$(config_quota_pause_ttl_hours)

  now_iso=$(board__validate_now "$now_arg") || {
    printf 'slophound sweep: invalid --now timestamp: %s\n' "$now_arg" >&2
    return 2
  }

  tmp_dir=$(mktemp -d)
  in_prog_file="$tmp_dir/in_progress.json"
  paused_file="$tmp_dir/paused.json"
  branches_raw="$tmp_dir/branches_raw.json"
  branches_tsv="$tmp_dir/branches.tsv"
  branch_dates_tsv="$tmp_dir/branch_dates.tsv"
  combined_file="$tmp_dir/combined.txt"
  records_file="$tmp_dir/records.tsv"

  cleanup_sweep() {
    rm -rf -- "$tmp_dir"
  }

  if ! gh issue list --repo "$repo" --state open --label "status:in-progress" --limit 100 --json number,title,assignees,labels,comments >"$in_prog_file"; then
    cleanup_sweep
    return 1
  fi
  if ! gh issue list --repo "$repo" --state open --label "status:paused-quota" --limit 100 --json number,title,assignees,labels,comments >"$paused_file"; then
    cleanup_sweep
    return 1
  fi

  # Collect active issue numbers first so we skip remote branch pagination when none exist.
  active_nums=$(
    {
      cat -- "$in_prog_file"
      printf '\n---SLOPHOUND_SPLIT---\n'
      cat -- "$paused_file"
    } | {
      kind=$(json__backend_kind)
      bin=$(json__backend_bin)
      if [ "$kind" = "python" ]; then
        "$bin" -c 'import json, sys
parts = sys.stdin.read().split("\n---SLOPHOUND_SPLIT---\n")
nums = set()
for p in parts:
    if p.strip():
        for item in json.loads(p):
            if isinstance(item, dict) and item.get("number") is not None:
                nums.add(str(item["number"]))
for n in sorted(nums):
    sys.stdout.buffer.write((n + "\n").encode("utf-8"))
'
      else
        "$bin" -rs '[.[][]? | .number // empty] | unique[]'
      fi
    }
  )

  if [ -z "$active_nums" ]; then
    printf 'slophound sweep: no expired claims found\n'
    cleanup_sweep
    return 0
  fi

  if ! gh api --paginate "repos/$repo/branches" >"$branches_raw"; then
    cleanup_sweep
    return 1
  fi

  board__parse_paginated_branches <"$branches_raw" >"$branches_tsv" || {
    cleanup_sweep
    return 2
  }

  : >"$branch_dates_tsv"
  cr_strip=$(printf '\r')
  while IFS='|' read -r bname inline_date; do
    inline_date=${inline_date%"$cr_strip"}
    [ -n "$bname" ] || continue
    case "$bname" in
      */*-*)
        b_rest=${bname#*/}
        b_num=${b_rest%%-*}
        ;;
      *)
        continue
        ;;
    esac
    case "$b_num" in
      ""|*[!0-9]*) continue ;;
    esac

    is_active=0
    for anum in $active_nums; do
      if [ "$b_num" = "$anum" ]; then
        is_active=1
        break
      fi
    done
    [ "$is_active" -eq 1 ] || continue

    cdate=$inline_date
    if [ -z "$cdate" ]; then
      encoded_bname=$(board__urlencode_ref "$bname") || {
        cleanup_sweep
        return 2
      }
      if commit_json=$(gh api "repos/$repo/commits/$encoded_bname" 2>/dev/null); then
        cdate=$(printf '%s' "$commit_json" | board__extract_commit_date || true)
      fi
    fi
    printf '%s|%s\n' "$bname" "$cdate" >>"$branch_dates_tsv"
  done <"$branches_tsv"

  {
    cat -- "$in_prog_file"
    printf '\n---SLOPHOUND_SPLIT---\n'
    cat -- "$paused_file"
    printf '\n---SLOPHOUND_SPLIT---\n'
    cat -- "$branch_dates_tsv"
  } >"$combined_file"

  if ! board__eval_sweep_records "$now_iso" "$in_prog_ttl" "$paused_ttl" <"$combined_file" >"$records_file"; then
    cleanup_sweep
    return 2
  fi

  expired_count=0
  while IFS='|' read -r expired num status_lbl ttl_hrs assignees_csv branches_csv; do
    branches_csv=${branches_csv%"$cr_strip"}
    [ -n "$num" ] || continue
    [ "$expired" = "1" ] || continue
    expired_count=$((expired_count + 1))

    if [ -n "$branches_csv" ]; then
      audit_msg="Lease expired after inactivity (> ${ttl_hrs}h with no branch push or /ping). Returning to status:ready. Prior WIP branch(es): ${branches_csv}."
    else
      audit_msg="Lease expired after inactivity (> ${ttl_hrs}h with no branch push or /ping). Returning to status:ready. Prior WIP branch/PR (if any) remains available for reference."
    fi

    if [ "$dry_run" -eq 1 ]; then
      printf '[dry-run] would expire #%s (%s, branches=%s)\n' "$num" "$status_lbl" "${branches_csv:-none}"
      continue
    fi

    if ! board__post_comment "$repo" "$num" "$audit_msg"; then
      cleanup_sweep
      return 1
    fi

    set -- issue edit "$num" --repo "$repo" --remove-label "$status_lbl" --add-label "status:ready"
    if [ -n "$assignees_csv" ]; then
      old_ifs=$IFS
      IFS=','
      for assignee_login in $assignees_csv; do
        [ -n "$assignee_login" ] || continue
        set -- "$@" --remove-assignee "$assignee_login"
      done
      IFS=$old_ifs
    fi

    if ! gh "$@" >/dev/null; then
      cleanup_sweep
      return 1
    fi
    printf 'slophound sweep: expired #%s -> status:ready\n' "$num"
  done <"$records_file"

  if [ "$expired_count" -eq 0 ]; then
    printf 'slophound sweep: no expired claims found\n'
  fi

  cleanup_sweep
  return 0
}

board__derive_slug() {
  issue_title=$1
  branch_type=$2
  issue_num=$3
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  prefix="${branch_type}/${issue_num}-"
  max_slug_len=$((60 - ${#prefix}))
  if [ "$max_slug_len" -lt 1 ]; then
    printf 'slophound claim: branch prefix %s exceeds 60 chars\n' "$prefix" >&2
    return 2
  fi

  if [ "$kind" = "python" ]; then
    printf '%s' "$issue_title" | "$bin" -c 'import re, sys
title = sys.stdin.read()
max_len = int(sys.argv[1])
stripped = re.sub(r"^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)(\([^)]*\))?:\s*", "", title.strip(), flags=re.IGNORECASE)
slug = re.sub(r"[^a-z0-9]+", "-", stripped.lower()).strip("-")
if len(slug) > max_len:
    slug = slug[:max_len].rstrip("-")
if not slug:
    slug = "task"[:max_len].rstrip("-") or "t"
sys.stdout.buffer.write((slug + "\n").encode("utf-8"))
' "$max_slug_len"
    return $?
  fi

  slug=$(printf '%s' "$issue_title" | tr '[:upper:]' '[:lower:]' | sed -E 's/^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)(\([^)]*\))?:[[:space:]]*//; s/[^a-z0-9]+/-/g; s/^-+//; s/-+$//')
  slug=$(printf '%s' "$slug" | cut -c1-"$max_slug_len" | sed -E 's/-+$//')
  if [ -z "$slug" ]; then
    slug="task"
  fi
  printf '%s\n' "$slug"
}

board__inspect_claim_issue() {
  # Reads gh issue view JSON from stdin.
  # Prints: ok(1|0)<TAB>reason<TAB>title
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
iss = json.load(sys.stdin)
assignees = [a.get("login", "") for a in (iss.get("assignees") or []) if isinstance(a, dict) and a.get("login")]
labels = [l.get("name", "") for l in (iss.get("labels") or []) if isinstance(l, dict) and l.get("name")]
title = (iss.get("title") or "").replace("\t", " ").replace("\n", " ").strip()
if assignees:
    line = "0\talready assigned to " + ", ".join(assignees) + "\t" + title
elif "status:ready" not in labels:
    line = "0\tmissing status:ready label (labels: " + (", ".join(labels) or "none") + ")\t" + title
else:
    line = "1\tok\t" + title
sys.stdout.buffer.write((line + "\n").encode("utf-8"))
'
    return $?
  fi

  "$bin" -r '
    ([.assignees[]?.login // empty]) as $a |
    ([.labels[]?.name // empty]) as $l |
    (.title // "" | gsub("[\t\n]"; " ")) as $t |
    if ($a | length) > 0 then "0\talready assigned to \($a | join(", "))\t\($t)"
    elif ($l | index("status:ready")) == null then "0\tmissing status:ready label (labels: \($l | join(", ")))\t\($t)"
    else "1\tok\t\($t)"
    end
  '
}

cmd_claim() {
  issue_num=""
  branch_type="feat"
  explicit_slug=""
  agent_name=${SLOPHOUND_AGENT:-slophound}
  base_branch="main"
  no_sweep=0
  resume=0
  now_arg=""
  explicit_repo=""
  end_of_opts=0

  while [ "$#" -gt 0 ]; do
    arg=$1
    if [ "$end_of_opts" -eq 0 ]; then
      case "$arg" in
        --)
          end_of_opts=1
          shift
          continue
          ;;
        --type)
          [ "$#" -ge 2 ] || { printf 'slophound claim: --type requires a value\n' >&2; return 2; }
          branch_type=$2
          shift 2
          continue
          ;;
        --type=*)
          branch_type=${arg#--type=}
          shift
          continue
          ;;
        --slug)
          [ "$#" -ge 2 ] || { printf 'slophound claim: --slug requires a value\n' >&2; return 2; }
          explicit_slug=$2
          shift 2
          continue
          ;;
        --slug=*)
          explicit_slug=${arg#--slug=}
          shift
          continue
          ;;
        --agent)
          [ "$#" -ge 2 ] || { printf 'slophound claim: --agent requires a value\n' >&2; return 2; }
          agent_name=$2
          shift 2
          continue
          ;;
        --agent=*)
          agent_name=${arg#--agent=}
          shift
          continue
          ;;
        --base)
          [ "$#" -ge 2 ] || { printf 'slophound claim: --base requires a value\n' >&2; return 2; }
          base_branch=$2
          shift 2
          continue
          ;;
        --base=*)
          base_branch=${arg#--base=}
          shift
          continue
          ;;
        --no-sweep)
          no_sweep=1
          shift
          continue
          ;;
        --resume)
          resume=1
          shift
          continue
          ;;
        --now)
          [ "$#" -ge 2 ] || { printf 'slophound claim: --now requires a value\n' >&2; return 2; }
          now_arg=$2
          shift 2
          continue
          ;;
        --now=*)
          now_arg=${arg#--now=}
          shift
          continue
          ;;
        --repo|-R)
          [ "$#" -ge 2 ] || { printf 'slophound claim: %s requires a value\n' "$arg" >&2; return 2; }
          explicit_repo=$2
          shift 2
          continue
          ;;
        --repo=*)
          explicit_repo=${arg#--repo=}
          shift
          continue
          ;;
        -h|--help)
          claim_usage
          return 0
          ;;
        -*)
          printf 'slophound claim: unknown option: %s\n' "$arg" >&2
          return 2
          ;;
      esac
    fi

    if [ -z "$issue_num" ]; then
      issue_num=$arg
    else
      printf 'slophound claim: unexpected argument: %s\n' "$arg" >&2
      return 2
    fi
    shift
  done

  if ! board__is_pos_int "$issue_num"; then
    printf 'slophound claim: issue number must be a positive integer\n' >&2
    return 2
  fi

  if ! board__valid_branch_type "$branch_type"; then
    printf 'slophound claim: invalid --type: %s\n' "$branch_type" >&2
    return 2
  fi

  if [ -z "$base_branch" ] || ! git check-ref-format --branch "$base_branch" >/dev/null 2>&1; then
    printf 'slophound claim: invalid --base branch: %s\n' "$base_branch" >&2
    return 2
  fi

  if [ -n "$explicit_slug" ]; then
    candidate_branch="${branch_type}/${issue_num}-${explicit_slug}"
    if ! board__valid_branch_name "$candidate_branch"; then
      printf 'slophound claim: invalid branch name %s (must be kebab-case and <=60 chars)\n' "$candidate_branch" >&2
      return 2
    fi
  fi

  if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    printf 'slophound claim: must be run inside a git working tree\n' >&2
    return 2
  fi

  board__require_gh || return $?
  repo=$(board__resolve_repo "$explicit_repo") || return $?
  config_load "." || return 2
  ttl_hours=$(config_lease_ttl_hours)

  now_iso=$(board__validate_now "$now_arg") || {
    printf 'slophound claim: invalid --now timestamp: %s\n' "$now_arg" >&2
    return 2
  }

  if [ "$no_sweep" -eq 0 ]; then
    cmd_sweep --repo "$repo" --now "$now_iso" || return $?
  fi

  tmp_issue=$(mktemp)
  if ! gh issue view "$issue_num" --repo "$repo" --json number,title,assignees,labels,body >"$tmp_issue"; then
    rm -f -- "$tmp_issue"
    return 1
  fi

  inspect_line=$(board__inspect_claim_issue <"$tmp_issue") || {
    rm -f -- "$tmp_issue"
    return 2
  }
  rm -f -- "$tmp_issue"

  claim_ok=${inspect_line%%	*}
  rest_line=${inspect_line#*	}
  claim_reason=${rest_line%%	*}
  issue_title=${rest_line#*	}

  if [ "$claim_ok" != "1" ]; then
    printf 'slophound claim: cannot claim #%s (%s)\n' "$issue_num" "$claim_reason" >&2
    return 1
  fi

  if [ -n "$explicit_slug" ]; then
    branch_name="${branch_type}/${issue_num}-${explicit_slug}"
  else
    derived_slug=$(board__derive_slug "$issue_title" "$branch_type" "$issue_num") || return 2
    branch_name="${branch_type}/${issue_num}-${derived_slug}"
  fi

  if ! board__valid_branch_name "$branch_name"; then
    printf 'slophound claim: derived invalid branch name: %s\n' "$branch_name" >&2
    return 2
  fi

  if [ "$resume" -eq 0 ] && git show-ref --verify --quiet "refs/heads/$branch_name"; then
    printf 'slophound claim: local branch %s already exists (pass --resume to check it out)\n' "$branch_name" >&2
    return 1
  fi

  if ! git fetch origin -- "+refs/heads/${base_branch}:refs/remotes/origin/${base_branch}" >/dev/null 2>&1; then
    printf 'slophound claim: git fetch origin %s failed\n' "$base_branch" >&2
    return 1
  fi

  if [ "$resume" -eq 1 ]; then
    if git show-ref --verify --quiet "refs/heads/$branch_name"; then
      git checkout -- "$branch_name" >/dev/null || return 1
    else
      git fetch origin -- "+refs/heads/${branch_name}:refs/remotes/origin/${branch_name}" >/dev/null 2>&1 || true
      if git show-ref --verify --quiet "refs/remotes/origin/$branch_name"; then
        git checkout -b "$branch_name" --track "origin/$branch_name" >/dev/null || return 1
      else
        git checkout -b "$branch_name" "origin/$base_branch" >/dev/null || return 1
      fi
    fi
  else
    git checkout -b "$branch_name" "origin/$base_branch" >/dev/null || return 1
  fi

  if ! gh issue edit "$issue_num" --repo "$repo" --add-assignee "@me" --remove-label "status:ready" --add-label "status:in-progress" >/dev/null; then
    return 1
  fi

  gh_login=$(gh api user --jq .login 2>/dev/null | tr -d '\r' || true)
  if [ -z "$gh_login" ]; then
    gh_login="me"
  fi
  lease_expires=$(board__add_hours_iso "$now_iso" "$ttl_hours") || return 2

  claim_comment="Claimed-By: @${gh_login} (${agent_name})
Branch: ${branch_name}
Lease-Expires: ${lease_expires}"

  board__post_comment "$repo" "$issue_num" "$claim_comment" || return 1

  printf 'slophound claim: claimed #%s on branch %s (expires %s)\n' "$issue_num" "$branch_name" "$lease_expires"
  return 0
}

cmd_ping() {
  issue_num=""
  explicit_repo=""
  note=""
  end_of_opts=0

  while [ "$#" -gt 0 ]; do
    arg=$1
    if [ "$end_of_opts" -eq 0 ]; then
      case "$arg" in
        --)
          end_of_opts=1
          shift
          continue
          ;;
        --repo|-R)
          [ "$#" -ge 2 ] || { printf 'slophound ping: %s requires a value\n' "$arg" >&2; return 2; }
          explicit_repo=$2
          shift 2
          continue
          ;;
        --repo=*)
          explicit_repo=${arg#--repo=}
          shift
          continue
          ;;
        -h|--help)
          ping_usage
          return 0
          ;;
        -*)
          if [ -z "$issue_num" ]; then
            printf 'slophound ping: unknown option: %s\n' "$arg" >&2
            return 2
          fi
          ;;
      esac
    fi

    if [ -z "$issue_num" ]; then
      issue_num=$arg
    elif [ -z "$note" ]; then
      note=$arg
    else
      note="$note $arg"
    fi
    shift
  done

  if ! board__is_pos_int "$issue_num"; then
    printf 'slophound ping: issue number must be a positive integer\n' >&2
    return 2
  fi

  board__require_gh || return $?
  repo=$(board__resolve_repo "$explicit_repo") || return $?

  if [ -z "$note" ]; then
    note="working on issue #$issue_num"
  fi

  ping_body="/ping — active: $note"
  board__post_comment "$repo" "$issue_num" "$ping_body" || return 1

  printf 'slophound ping: renewed lease on #%s\n' "$issue_num"
  return 0
}

cmd_pause() {
  issue_num=""
  completed=""
  next_step=""
  verification=""
  pr_num=""
  branch_name=""
  now_arg=""
  explicit_repo=""
  end_of_opts=0

  while [ "$#" -gt 0 ]; do
    arg=$1
    if [ "$end_of_opts" -eq 0 ]; then
      case "$arg" in
        --)
          end_of_opts=1
          shift
          continue
          ;;
        --completed)
          [ "$#" -ge 2 ] || { printf 'slophound pause: --completed requires a value\n' >&2; return 2; }
          completed=$2
          shift 2
          continue
          ;;
        --completed=*)
          completed=${arg#--completed=}
          shift
          continue
          ;;
        --next)
          [ "$#" -ge 2 ] || { printf 'slophound pause: --next requires a value\n' >&2; return 2; }
          next_step=$2
          shift 2
          continue
          ;;
        --next=*)
          next_step=${arg#--next=}
          shift
          continue
          ;;
        --verification)
          [ "$#" -ge 2 ] || { printf 'slophound pause: --verification requires a value\n' >&2; return 2; }
          verification=$2
          shift 2
          continue
          ;;
        --verification=*)
          verification=${arg#--verification=}
          shift
          continue
          ;;
        --pr)
          [ "$#" -ge 2 ] || { printf 'slophound pause: --pr requires a value\n' >&2; return 2; }
          pr_num=$2
          shift 2
          continue
          ;;
        --pr=*)
          pr_num=${arg#--pr=}
          shift
          continue
          ;;
        --branch)
          [ "$#" -ge 2 ] || { printf 'slophound pause: --branch requires a value\n' >&2; return 2; }
          branch_name=$2
          shift 2
          continue
          ;;
        --branch=*)
          branch_name=${arg#--branch=}
          shift
          continue
          ;;
        --now)
          [ "$#" -ge 2 ] || { printf 'slophound pause: --now requires a value\n' >&2; return 2; }
          now_arg=$2
          shift 2
          continue
          ;;
        --now=*)
          now_arg=${arg#--now=}
          shift
          continue
          ;;
        --repo|-R)
          [ "$#" -ge 2 ] || { printf 'slophound pause: %s requires a value\n' "$arg" >&2; return 2; }
          explicit_repo=$2
          shift 2
          continue
          ;;
        --repo=*)
          explicit_repo=${arg#--repo=}
          shift
          continue
          ;;
        -h|--help)
          pause_usage
          return 0
          ;;
        -*)
          printf 'slophound pause: unknown option: %s\n' "$arg" >&2
          return 2
          ;;
      esac
    fi

    if [ -z "$issue_num" ]; then
      issue_num=$arg
    else
      printf 'slophound pause: unexpected argument: %s\n' "$arg" >&2
      return 2
    fi
    shift
  done

  if ! board__is_pos_int "$issue_num"; then
    printf 'slophound pause: issue number must be a positive integer\n' >&2
    return 2
  fi

  if [ -z "$completed" ] || [ -z "$next_step" ] || [ -z "$verification" ]; then
    printf 'slophound pause: --completed, --next, and --verification are required\n' >&2
    return 2
  fi

  if [ -n "$pr_num" ]; then
    pr_num=${pr_num#\#}
    if ! board__is_pos_int "$pr_num"; then
      printf 'slophound pause: --pr must be a positive integer\n' >&2
      return 2
    fi
  fi

  board__require_gh || return $?
  repo=$(board__resolve_repo "$explicit_repo") || return $?
  config_load "." || return 2
  paused_ttl=$(config_quota_pause_ttl_hours)

  now_iso=$(board__validate_now "$now_arg") || {
    printf 'slophound pause: invalid --now timestamp: %s\n' "$now_arg" >&2
    return 2
  }
  hold_until=$(board__add_hours_iso "$now_iso" "$paused_ttl") || return 2

  if [ -z "$branch_name" ]; then
    branch_name=$(git rev-parse --abbrev-ref HEAD 2>/dev/null || true)
    if [ "$branch_name" = "HEAD" ]; then
      branch_name=""
    fi
  fi

  if [ -n "$branch_name" ] && [ -n "$pr_num" ]; then
    branch_pr_ref="${branch_name} (#${pr_num})"
  elif [ -n "$branch_name" ]; then
    branch_pr_ref="$branch_name"
  elif [ -n "$pr_num" ]; then
    branch_pr_ref="#${pr_num}"
  else
    branch_pr_ref="(none)"
  fi

  if ! gh issue edit "$issue_num" --repo "$repo" --remove-label "status:in-progress" --add-label "status:paused-quota" >/dev/null; then
    return 1
  fi

  pause_body="Status: status:paused-quota (hold extended +${paused_ttl}h to ${hold_until})
Branch / Draft PR: ${branch_pr_ref}
Completed: ${completed}
Next Step: ${next_step}
Verification State: ${verification}"

  board__post_comment "$repo" "$issue_num" "$pause_body" || return 1

  printf 'slophound pause: paused #%s under status:paused-quota until %s\n' "$issue_num" "$hold_until"
  return 0
}
