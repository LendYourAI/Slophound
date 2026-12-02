#!/bin/sh
# Pull request metadata, verification block, and CODEOWNERS flagging validation.
# Never executes eval on PR titles, branches, or bodies.

if ! command -v paths__require_python >/dev/null 2>&1; then
  _PR_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_PR_LIB_DIR/paths.sh" ]; then
    . "$_PR_LIB_DIR/paths.sh"
  fi
fi

pr_meta_usage() {
  cat <<'EOF'
Usage: slophound pr-meta --title <title> --branch <branch> [--body-file <file> | --body <text>] [options]

Options:
  --title <title>      Pull request title (required)
  --branch <branch>    Source branch name (required)
  --body-file <file>   Path to PR body markdown file, or '-' for stdin
  --body <text>        Inline PR body markdown text
  --base <ref>         Base ref for CODEOWNERS path check
  --head <ref>         Head ref for CODEOWNERS path check
  --range <range>      Explicit git diff range for CODEOWNERS path check
  --repo-dir <dir>     Repository directory (default '.')
  -h, --help           Show pr-meta usage
EOF
}

cmd_pr_meta() {
  title=""
  branch=""
  body_file=""
  body_text=""
  has_body_arg=0
  base_ref=""
  head_ref=""
  range_spec=""
  repo_dir="."
  repo_dir_set=0

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      -h|--help)
        pr_meta_usage
        return 0
        ;;
      --title)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --title requires a value\n' >&2; return 2; }
        title=$2
        shift 2
        ;;
      --branch)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --branch requires a value\n' >&2; return 2; }
        branch=$2
        shift 2
        ;;
      --body-file)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --body-file requires a value\n' >&2; return 2; }
        body_file=$2
        has_body_arg=1
        shift 2
        ;;
      --body)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --body requires a value\n' >&2; return 2; }
        body_text=$2
        has_body_arg=2
        shift 2
        ;;
      --base)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --base requires a value\n' >&2; return 2; }
        base_ref=$2
        shift 2
        ;;
      --head)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --head requires a value\n' >&2; return 2; }
        head_ref=$2
        shift 2
        ;;
      --range)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --range requires a value\n' >&2; return 2; }
        range_spec=$2
        shift 2
        ;;
      --repo-dir)
        [ "$#" -ge 2 ] || { printf 'slophound pr-meta: --repo-dir requires a value\n' >&2; return 2; }
        repo_dir=$2
        repo_dir_set=1
        shift 2
        ;;
      *)
        printf 'slophound pr-meta: unknown option: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  if [ -z "$title" ]; then
    printf 'slophound pr-meta: --title is required\n' >&2
    return 2
  fi
  if [ -z "$branch" ]; then
    printf 'slophound pr-meta: --branch is required\n' >&2
    return 2
  fi

  repo_dir=$(paths__normalize_path "$repo_dir")
  py_bin=$(paths__require_python) || return $?

  if [ "$has_body_arg" -eq 1 ] && [ "$body_file" != "-" ]; then
    if [ ! -f "$body_file" ]; then
      printf 'slophound pr-meta: --body-file not found: %s\n' "$body_file" >&2
      return 2
    fi
  fi

  py_check='import re, sys

title, branch = sys.argv[1:3]
body = sys.stdin.read()

errors = []

BRANCH_RE = re.compile(r"^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$")
if len(branch) > 60 or not BRANCH_RE.match(branch):
    errors.append("branch must match <type>/[N-]<kebab-slug> and be <= 60 characters")

TITLE_RE = re.compile(r"^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)(\([a-z0-9._/-]+\))?: (.+)$")
m_title = TITLE_RE.match(title)
if not m_title:
    errors.append("title must follow conventional format: <type>[(scope)]: <subject>")
else:
    if len(title) > 72:
        errors.append(f"title length {len(title)} exceeds 72 characters")
    if title.endswith("."):
        errors.append("title must not end with a trailing period")
    if not m_title.group(3).strip():
        errors.append("title subject must not be empty")

if m_title and m_title.group(1) in ("feat", "fix"):
    if not re.search(r"(?im)\b(?:Closes|Refs)\s+#[0-9]+\b", body):
        errors.append(f"{m_title.group(1)} PR must link an issue with Closes #<N> or Refs #<N>")

def extract_section(md, heading_name):
    lines = md.splitlines()
    target_re = re.compile(rf"^##\s+{re.escape(heading_name)}\s*$")
    next_h2_re = re.compile(r"^##\s+")
    in_section = False
    collected = []
    for ln in lines:
        if not in_section:
            if target_re.match(ln.strip()):
                in_section = True
            continue
        if next_h2_re.match(ln):
            break
        collected.append(ln)
    return "\n".join(collected) if in_section else None

summary_sec = extract_section(body, "Summary")
if summary_sec is None:
    errors.append("PR body must contain a ## Summary section")
else:
    cleaned = re.sub(r"<!--.*?-->", "", summary_sec, flags=re.DOTALL)
    cleaned_lines = [
        ln for ln in cleaned.splitlines()
        if ln.strip() and not re.match(r"^\s*(?:Closes|Refs)\s+#[0-9]+\s*$", ln, re.IGNORECASE)
    ]
    if not cleaned_lines:
        errors.append("## Summary must contain non-empty description text (not only placeholders)")

verif_sec = extract_section(body, "Verification")
if verif_sec is None:
    errors.append("PR body must contain a ## Verification section")
else:
    required_keys = ("RAN", "RESULT", "TESTS", "SEEDS", "NOT RUN")
    found_values = {}
    for raw_ln in verif_sec.splitlines():
        stripped = raw_ln.strip()
        for key in required_keys:
            m_kv = re.match(rf"^{re.escape(key)}:\s*(.*)$", stripped)
            if m_kv:
                found_values[key] = m_kv.group(1).strip()
    for key in required_keys:
        if key not in found_values:
            errors.append(f"## Verification missing {key}: line")
        else:
            val = found_values[key]
            if not val:
                errors.append(f"## Verification {key}: value must not be empty")
            elif re.search(r"<[^>\n]+>", val):
                errors.append(f"## Verification {key}: contains unfilled <...> placeholder")

if errors:
    for err in errors:
        sys.stderr.buffer.write(("slophound pr-meta: " + err + "\n").encode("utf-8"))
    sys.exit(1)

sys.exit(0)
'

  set +e
  if [ "$has_body_arg" -eq 1 ] && [ "$body_file" != "-" ]; then
    "$py_bin" -c "$py_check" "$title" "$branch" < "$body_file"
    meta_rc=$?
  elif [ "$has_body_arg" -eq 2 ]; then
    printf '%s' "$body_text" | "$py_bin" -c "$py_check" "$title" "$branch"
    meta_rc=$?
  else
    "$py_bin" -c "$py_check" "$title" "$branch"
    meta_rc=$?
  fi
  set -e

  if [ "$meta_rc" -ne 0 ]; then
    return "$meta_rc"
  fi

  # Flag touched CODEOWNERS paths (informational/warning; never blocks valid PRs).
  if [ -n "$base_ref" ] || [ -n "$head_ref" ] || [ -n "$range_spec" ] || [ "$repo_dir_set" -eq 1 ]; then
    if git -C "$repo_dir" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
      co_hits=$(paths_codeowners_hits "$repo_dir" 0 "$base_ref" "$head_ref" "$range_spec" 2>/dev/null || true)
      if [ -n "$co_hits" ]; then
        tab_char=$(printf '\t')
        while IFS="$tab_char" read -r hit_path hit_rule hit_owners; do
          [ -n "$hit_path" ] || continue
          printf 'slophound pr-meta: NOTE: CODEOWNERS review required for %s (rule: %s, owners: %s)\n' "$hit_path" "$hit_rule" "$hit_owners"
        done <<EOF
$co_hits
EOF
      fi
    fi
  fi

  printf 'slophound pr-meta: validation passed\n'
  return 0
}
