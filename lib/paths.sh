#!/bin/sh
# Diff, path-tier, symlink/submodule, size-limit, no-node, and CODEOWNERS guardrails.
# Uses stdlib Python via lib/json.sh for NUL-safe git diff parsing; never uses eval.

if ! command -v json__backend_bin >/dev/null 2>&1; then
  _PATHS_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_PATHS_LIB_DIR/json.sh" ]; then
    . "$_PATHS_LIB_DIR/json.sh"
  fi
fi

if ! command -v config_load >/dev/null 2>&1; then
  _PATHS_LIB_DIR=${_PATHS_LIB_DIR:-$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)}
  if [ -f "$_PATHS_LIB_DIR/config.sh" ]; then
    . "$_PATHS_LIB_DIR/config.sh"
  fi
fi

paths__require_python() {
  kind=$(json__backend_kind) || {
    printf 'slophound: Python 3 with json module is required for diff guardrails\n' >&2
    return 2
  }
  if [ "$kind" != "python" ]; then
    printf 'slophound: Python 3 is required for NUL-safe diff parsing\n' >&2
    return 2
  fi
  json__backend_bin
}

paths__validate_ref_arg() {
  ref_val=${1:-}
  flag_name=${2:-}
  [ -n "$ref_val" ] || {
    printf 'slophound: %s requires a non-empty value\n' "$flag_name" >&2
    return 2
  }
  case "$ref_val" in
    -*)
      printf 'slophound: %s must not start with -: %s\n' "$flag_name" "$ref_val" >&2
      return 2
      ;;
  esac
  return 0
}

paths__normalize_path() {
  p=${1:-}
  if [ -n "$p" ] && command -v cygpath >/dev/null 2>&1; then
    case "$p" in
      /*)
        cygpath -m -- "$p"
        return 0
        ;;
    esac
  fi
  printf '%s\n' "$p"
}

paths__resolve_diff_spec() {
  # Resolves diff mode into one line:
  #   staged
  #   range:<expr>
  #   worktree:<ref>
  #   empty
  repo_dir=${1:-.}
  staged=${2:-0}
  base_ref=${3:-}
  head_ref=${4:-}
  range_spec=${5:-}

  if ! git -C "$repo_dir" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    printf 'slophound: not a git repository: %s\n' "$repo_dir" >&2
    return 2
  fi

  if [ "$staged" -eq 1 ]; then
    printf 'staged\n'
    return 0
  fi

  if [ -n "$range_spec" ]; then
    paths__validate_ref_arg "$range_spec" "--range" || return 2
    printf 'range:%s\n' "$range_spec"
    return 0
  fi

  if [ -n "$base_ref" ] || [ -n "$head_ref" ]; then
    if [ -z "$head_ref" ]; then
      head_ref="HEAD"
    fi
    if [ -z "$base_ref" ]; then
      if git -C "$repo_dir" rev-parse --verify --quiet "origin/main^{commit}" >/dev/null 2>&1; then
        base_ref="origin/main"
      elif git -C "$repo_dir" rev-parse --verify --quiet "main^{commit}" >/dev/null 2>&1; then
        base_ref="main"
      else
        printf 'slophound: unable to infer --base ref (no origin/main or main)\n' >&2
        return 2
      fi
    fi

    paths__validate_ref_arg "$base_ref" "--base" || return 2
    paths__validate_ref_arg "$head_ref" "--head" || return 2

    if ! git -C "$repo_dir" rev-parse --verify --quiet "$base_ref^{commit}" >/dev/null 2>&1; then
      printf 'slophound: invalid --base ref: %s\n' "$base_ref" >&2
      return 2
    fi
    if ! git -C "$repo_dir" rev-parse --verify --quiet "$head_ref^{commit}" >/dev/null 2>&1; then
      printf 'slophound: invalid --head ref: %s\n' "$head_ref" >&2
      return 2
    fi

    if git -C "$repo_dir" merge-base -- "$base_ref" "$head_ref" >/dev/null 2>&1; then
      printf 'range:%s...%s\n' "$base_ref" "$head_ref"
    else
      printf 'range:%s..%s\n' "$base_ref" "$head_ref"
    fi
    return 0
  fi

  # Auto-detect default diff when no --staged/--base/--head/--range was provided.
  if git -C "$repo_dir" rev-parse --verify --quiet "HEAD^{commit}" >/dev/null 2>&1; then
    head_sha=$(git -C "$repo_dir" rev-parse --verify "HEAD^{commit}")
    if git -C "$repo_dir" rev-parse --verify --quiet "origin/main^{commit}" >/dev/null 2>&1; then
      base_sha=$(git -C "$repo_dir" rev-parse --verify "origin/main^{commit}")
      if [ "$head_sha" != "$base_sha" ]; then
        if git -C "$repo_dir" merge-base -- "origin/main" "HEAD" >/dev/null 2>&1; then
          printf 'range:origin/main...HEAD\n'
          return 0
        fi
      fi
    elif git -C "$repo_dir" rev-parse --verify --quiet "main^{commit}" >/dev/null 2>&1; then
      base_sha=$(git -C "$repo_dir" rev-parse --verify "main^{commit}")
      if [ "$head_sha" != "$base_sha" ]; then
        if git -C "$repo_dir" merge-base -- "main" "HEAD" >/dev/null 2>&1; then
          printf 'range:main...HEAD\n'
          return 0
        fi
      fi
    fi
    printf 'worktree:HEAD\n'
    return 0
  fi

  printf 'staged\n'
  return 0
}

paths_codeowners_hits() {
  repo_dir=$(paths__normalize_path "${1:-.}")
  staged=${2:-0}
  base_ref=${3:-}
  head_ref=${4:-}
  range_spec=${5:-}

  py_bin=$(paths__require_python) || return $?
  diff_spec=$(paths__resolve_diff_spec "$repo_dir" "$staged" "$base_ref" "$head_ref" "$range_spec") || return $?

  co_file=""
  for candidate in "$repo_dir/.github/CODEOWNERS" "$repo_dir/CODEOWNERS" "$repo_dir/docs/CODEOWNERS"; do
    if [ -f "$candidate" ]; then
      co_file=$candidate
      break
    fi
  done
  [ -n "$co_file" ] || return 0

  "$py_bin" -c 'import re, subprocess, sys

repo_dir, diff_spec, co_file = sys.argv[1:4]

def compile_codeowners_pattern(pat):
    if not pat:
        return None
    anchored = pat.startswith("/")
    if anchored:
        pat = pat[1:]
    dir_only = pat.endswith("/")
    if not anchored and "/" not in pat.rstrip("/"):
        pat = "**/" + pat
    if dir_only:
        pat = pat + "**"

    out = []
    i = 0
    n = len(pat)
    while i < n:
        if pat.startswith("**/", i):
            out.append("(?:.+/)?")
            i += 3
        elif pat.startswith("**", i):
            out.append(".*")
            i += 2
        elif pat[i] == "*":
            out.append("[^/]*")
            i += 1
        elif pat[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(pat[i]))
            i += 1
    return re.compile(r"\A" + "".join(out) + r"\Z", re.DOTALL)

rules = []
with open(co_file, "r", encoding="utf-8", errors="replace") as fh:
    for raw_line in fh:
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split()
        if len(parts) < 2:
            continue
        pat, owners = parts[0], " ".join(parts[1:])
        rx = compile_codeowners_pattern(pat)
        if rx is not None:
            rules.append((pat, rx, owners))

if not rules:
    sys.exit(0)

cmd = ["git", "-C", repo_dir, "diff", "--raw", "-M", "-C", "--find-copies-harder", "-z"]
if diff_spec == "staged":
    cmd.append("--cached")
elif diff_spec.startswith("range:"):
    cmd.append(diff_spec[len("range:"):])
elif diff_spec.startswith("worktree:"):
    cmd.append(diff_spec[len("worktree:"):])
cmd.append("--")

res = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
if res.returncode != 0:
    sys.stderr.buffer.write(res.stderr)
    sys.exit(2)

tokens = res.stdout.split(b"\x00")
paths = []
seen = set()
i = 0
while i < len(tokens):
    tok = tokens[i]
    i += 1
    if not tok:
        continue
    if not tok.startswith(b":"):
        continue
    header = tok[1:].decode("utf-8", errors="surrogateescape").split()
    if len(header) < 5:
        continue
    status = header[4]
    if status.startswith(("R", "C")):
        if i + 1 >= len(tokens):
            break
        old_p = tokens[i].decode("utf-8", errors="surrogateescape")
        new_p = tokens[i + 1].decode("utf-8", errors="surrogateescape")
        i += 2
        for p in (old_p, new_p):
            if p and p not in seen:
                seen.add(p)
                paths.append(p)
    else:
        if i >= len(tokens):
            break
        p = tokens[i].decode("utf-8", errors="surrogateescape")
        i += 1
        if p and p not in seen:
            seen.add(p)
            paths.append(p)

for p in paths:
    matched_rule = None
    for pat, rx, owners in rules:
        if rx.match(p):
            matched_rule = (pat, owners)
    if matched_rule is not None:
        pat, owners = matched_rule
        sys.stdout.buffer.write(f"{p}\t{pat}\t{owners}\n".encode("utf-8", errors="surrogateescape"))
' "$repo_dir" "$diff_spec" "$co_file"
}

paths_check() {
  repo_dir="."
  staged=0
  base_ref=""
  head_ref=""
  range_spec=""
  cli_allowed_set=0
  cli_allowed=""
  cli_protected_set=0
  cli_protected=""
  cli_held_set=0
  cli_held=""
  cli_max_files=""
  cli_max_lines=""

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      --repo-dir)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --repo-dir requires a value\n' >&2; return 2; }
        repo_dir=$2
        shift 2
        ;;
      --staged)
        staged=1
        shift
        ;;
      --base)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --base requires a value\n' >&2; return 2; }
        base_ref=$2
        shift 2
        ;;
      --head)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --head requires a value\n' >&2; return 2; }
        head_ref=$2
        shift 2
        ;;
      --range)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --range requires a value\n' >&2; return 2; }
        range_spec=$2
        shift 2
        ;;
      --allowed)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --allowed requires a value\n' >&2; return 2; }
        if [ "$cli_allowed_set" -eq 0 ]; then
          cli_allowed=$2
          cli_allowed_set=1
        elif [ -n "$2" ]; then
          cli_allowed="${cli_allowed}
$2"
        fi
        shift 2
        ;;
      --protected)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --protected requires a value\n' >&2; return 2; }
        if [ "$cli_protected_set" -eq 0 ]; then
          cli_protected=$2
          cli_protected_set=1
        elif [ -n "$2" ]; then
          cli_protected="${cli_protected}
$2"
        fi
        shift 2
        ;;
      --held)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --held requires a value\n' >&2; return 2; }
        if [ "$cli_held_set" -eq 0 ]; then
          cli_held=$2
          cli_held_set=1
        elif [ -n "$2" ]; then
          cli_held="${cli_held}
$2"
        fi
        shift 2
        ;;
      --max-files)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --max-files requires a value\n' >&2; return 2; }
        cli_max_files=$2
        shift 2
        ;;
      --max-changed-lines)
        [ "$#" -ge 2 ] || { printf 'slophound paths: --max-changed-lines requires a value\n' >&2; return 2; }
        cli_max_lines=$2
        shift 2
        ;;
      *)
        printf 'slophound paths: unknown option: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  repo_dir=$(paths__normalize_path "$repo_dir")
  config_load "$repo_dir" || return 2

  if [ "${SLOPHOUND_PATHS_OVERRIDE_ALLOWED_SET:-0}" -eq 1 ] && [ "$cli_allowed_set" -eq 0 ]; then
    cli_allowed=${SLOPHOUND_PATHS_OVERRIDE_ALLOWED:-}
    cli_allowed_set=1
  fi
  if [ "${SLOPHOUND_PATHS_OVERRIDE_PROTECTED_SET:-0}" -eq 1 ] && [ "$cli_protected_set" -eq 0 ]; then
    cli_protected=${SLOPHOUND_PATHS_OVERRIDE_PROTECTED:-}
    cli_protected_set=1
  fi
  if [ "${SLOPHOUND_PATHS_OVERRIDE_HELD_SET:-0}" -eq 1 ] && [ "$cli_held_set" -eq 0 ]; then
    cli_held=${SLOPHOUND_PATHS_OVERRIDE_HELD:-}
    cli_held_set=1
  fi

  if [ "$cli_allowed_set" -eq 1 ]; then
    config__validate_glob_list "$cli_allowed" "allowed_paths" || return 2
    SLOPHOUND_CFG_ALLOWED_PATHS=$cli_allowed
  fi
  if [ "$cli_protected_set" -eq 1 ]; then
    config__validate_glob_list "$cli_protected" "protected_paths" || return 2
    SLOPHOUND_CFG_PROTECTED_PATHS=$cli_protected
  fi
  if [ "$cli_held_set" -eq 1 ]; then
    config__validate_glob_list "$cli_held" "held_paths" || return 2
    SLOPHOUND_CFG_HELD_PATHS=$cli_held
  fi
  if [ -n "$cli_max_files" ]; then
    config__is_pos_int "$cli_max_files" || {
      printf 'slophound: --max-files must be a positive integer\n' >&2
      return 2
    }
    SLOPHOUND_CFG_MAX_FILES=$cli_max_files
  fi
  if [ -n "$cli_max_lines" ]; then
    config__is_pos_int "$cli_max_lines" || {
      printf 'slophound: --max-changed-lines must be a positive integer\n' >&2
      return 2
    }
    SLOPHOUND_CFG_MAX_CHANGED_LINES=$cli_max_lines
  fi

  py_bin=$(paths__require_python) || return $?
  diff_spec=$(paths__resolve_diff_spec "$repo_dir" "$staged" "$base_ref" "$head_ref" "$range_spec") || return $?

  SLOPHOUND_PATHS_ALLOWED="$SLOPHOUND_CFG_ALLOWED_PATHS" \
  SLOPHOUND_PATHS_PROTECTED="$SLOPHOUND_CFG_PROTECTED_PATHS" \
  SLOPHOUND_PATHS_HELD="$SLOPHOUND_CFG_HELD_PATHS" \
  "$py_bin" -c 'import os, re, subprocess, sys

repo_dir, diff_spec, max_files_str, max_lines_str, head_ref = sys.argv[1:6]
max_files = int(max_files_str)
max_lines = int(max_lines_str)

def parse_globs(env_key):
    raw = os.environ.get(env_key, "")
    return [line.strip() for line in raw.splitlines() if line.strip()]

def compile_glob(pat):
    if pat.startswith("./"):
        pat = pat[2:]
    if pat.endswith("/"):
        pat = pat + "**"
    out = []
    i = 0
    n = len(pat)
    while i < n:
        if pat.startswith("**/", i):
            out.append("(?:.+/)?")
            i += 3
        elif pat.startswith("**", i):
            out.append(".*")
            i += 2
        elif pat[i] == "*":
            out.append("[^/]*")
            i += 1
        elif pat[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(pat[i]))
            i += 1
    return re.compile(r"\A" + "".join(out) + r"\Z", re.DOTALL)

allowed_globs = [(p, compile_glob(p)) for p in parse_globs("SLOPHOUND_PATHS_ALLOWED")]
protected_globs = [(p, compile_glob(p)) for p in parse_globs("SLOPHOUND_PATHS_PROTECTED")]
held_globs = [(p, compile_glob(p)) for p in parse_globs("SLOPHOUND_PATHS_HELD")]

def matches_any(path, globs):
    for pat, rx in globs:
        if rx.match(path):
            return pat
    return None

def is_node_path(path):
    parts = path.split("/")
    base = parts[-1] if parts else path
    if base in ("package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock"):
        return True
    if "node_modules" in parts:
        return True
    return False

def has_traversal_or_abs(path):
    if path.startswith("/"):
        return True
    return ".." in path.split("/")

def run_git_bytes(args):
    res = subprocess.run(["git", "-C", repo_dir] + args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
    if res.returncode != 0:
        sys.stderr.buffer.write(res.stderr)
        sys.exit(2)
    return res.stdout

diff_args = []
if diff_spec == "staged":
    diff_args.append("--cached")
elif diff_spec.startswith("range:"):
    diff_args.append(diff_spec[len("range:"):])
elif diff_spec.startswith("worktree:"):
    diff_args.append(diff_spec[len("worktree:"):])

raw_out = run_git_bytes(["diff", "--raw", "-M", "-C", "--find-copies-harder", "-z"] + diff_args + ["--"])
tokens = raw_out.split(b"\x00")
entries = []
i = 0
while i < len(tokens):
    tok = tokens[i]
    i += 1
    if not tok:
        continue
    if not tok.startswith(b":"):
        continue
    header = tok[1:].decode("utf-8", errors="surrogateescape").split()
    if len(header) < 5:
        continue
    old_mode, new_mode, status = header[0], header[1], header[4]
    if status.startswith(("R", "C")):
        if i + 1 >= len(tokens):
            break
        old_p = tokens[i].decode("utf-8", errors="surrogateescape")
        new_p = tokens[i + 1].decode("utf-8", errors="surrogateescape")
        i += 2
        entries.append((old_mode, new_mode, status, old_p, new_p))
    else:
        if i >= len(tokens):
            break
        new_p = tokens[i].decode("utf-8", errors="surrogateescape")
        i += 1
        entries.append((old_mode, new_mode, status, None, new_p))

violations = []

# Enforce no-node across tracked files at target tree/index.
if diff_spec.startswith("range:"):
    range_expr = diff_spec[len("range:"):]
    if head_ref:
        tree_ref = head_ref
    elif "..." in range_expr:
        tree_ref = range_expr.split("...", 1)[1]
    elif ".." in range_expr:
        tree_ref = range_expr.split("..", 1)[1]
    else:
        tree_ref = range_expr
    if tree_ref:
        ls_out = run_git_bytes(["ls-tree", "-r", "--name-only", "-z", "--", tree_ref])
    else:
        ls_out = run_git_bytes(["ls-files", "-z"])
else:
    ls_out = run_git_bytes(["ls-files", "-z"])

seen_node = set()
for raw_name in ls_out.split(b"\x00"):
    if not raw_name:
        continue
    p = raw_name.decode("utf-8", errors="surrogateescape")
    if is_node_path(p) and p not in seen_node:
        seen_node.add(p)
        violations.append(f"no-node: tracked Node/npm path forbidden: {p}")

for old_mode, new_mode, status, old_p, new_p in entries:
    if old_mode in ("120000", "160000") or new_mode in ("120000", "160000"):
        bad_mode = new_mode if new_mode in ("120000", "160000") else old_mode
        kind = "git symlink" if bad_mode == "120000" else "git submodule"
        violations.append(f"mode {bad_mode}: {kind} forbidden: {new_p}")

    if not status.startswith("D") and is_node_path(new_p) and new_p not in seen_node:
        seen_node.add(new_p)
        violations.append(f"no-node: Node/npm path forbidden: {new_p}")

    check_paths = [new_p]
    if old_p is not None and old_p not in check_paths:
        check_paths.append(old_p)

    for p in check_paths:
        role = "previous_filename" if p == old_p else "path"
        if has_traversal_or_abs(p):
            violations.append(f"path-safety: invalid {role} traversal/anchor: {p}")
            continue
        prot = matches_any(p, protected_globs)
        if prot is not None:
            violations.append(f"protected_paths ({prot}): {role} {p} requires protected-path approval")
            continue
        held = matches_any(p, held_globs)
        if held is not None:
            violations.append(f"held_paths ({held}): {role} {p} is held")
            continue
        if allowed_globs:
            if matches_any(p, allowed_globs) is None:
                violations.append(f"allowed_paths: {role} {p} is outside allowed_paths")

# Enforce max_files and max_changed_lines.
if len(entries) > max_files:
    violations.append(f"max_files: {len(entries)} changed files exceeds limit {max_files}")

num_out = run_git_bytes(["diff", "--numstat", "-M", "-z"] + diff_args + ["--"])
num_tokens = num_out.split(b"\x00")
total_changed_lines = 0
idx = 0
while idx < len(num_tokens):
    ntok = num_tokens[idx]
    idx += 1
    if not ntok:
        continue
    line = ntok.decode("utf-8", errors="surrogateescape")
    parts = line.split("\t", 2)
    if len(parts) < 3:
        continue
    add_s, del_s, path_part = parts[0], parts[1], parts[2]
    if path_part == "":
        # Rename/copy in numstat -z emits two extra NUL-separated paths.
        idx += 2
    if add_s.isdigit():
        total_changed_lines += int(add_s)
    if del_s.isdigit():
        total_changed_lines += int(del_s)

if total_changed_lines > max_lines:
    violations.append(f"max_changed_lines: {total_changed_lines} changed lines exceeds limit {max_lines}")

if violations:
    for v in violations:
        sys.stderr.buffer.write(("slophound paths: " + v + "\n").encode("utf-8", errors="surrogateescape"))
    sys.exit(1)

sys.exit(0)
' "$repo_dir" "$diff_spec" "$SLOPHOUND_CFG_MAX_FILES" "$SLOPHOUND_CFG_MAX_CHANGED_LINES" "$head_ref"
}
