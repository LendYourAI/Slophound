#!/bin/sh
# Secret pattern and history-narrating comment scanner for git diffs.
# Never prints matched secret values to stdout or stderr.

if ! command -v paths__require_python >/dev/null 2>&1; then
  _SEC_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_SEC_LIB_DIR/paths.sh" ]; then
    . "$_SEC_LIB_DIR/paths.sh"
  fi
fi

secrets_check() {
  repo_dir="."
  staged=0
  base_ref=""
  head_ref=""
  range_spec=""
  scan_comments=1

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      --repo-dir)
        [ "$#" -ge 2 ] || { printf 'slophound secrets: --repo-dir requires a value\n' >&2; return 2; }
        repo_dir=$2
        shift 2
        ;;
      --staged)
        staged=1
        shift
        ;;
      --base)
        [ "$#" -ge 2 ] || { printf 'slophound secrets: --base requires a value\n' >&2; return 2; }
        base_ref=$2
        shift 2
        ;;
      --head)
        [ "$#" -ge 2 ] || { printf 'slophound secrets: --head requires a value\n' >&2; return 2; }
        head_ref=$2
        shift 2
        ;;
      --range)
        [ "$#" -ge 2 ] || { printf 'slophound secrets: --range requires a value\n' >&2; return 2; }
        range_spec=$2
        shift 2
        ;;
      --no-comments)
        scan_comments=0
        shift
        ;;
      *)
        printf 'slophound secrets: unknown option: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  repo_dir=$(paths__normalize_path "$repo_dir")
  py_bin=$(paths__require_python) || return $?
  diff_spec=$(paths__resolve_diff_spec "$repo_dir" "$staged" "$base_ref" "$head_ref" "$range_spec") || return $?

  "$py_bin" -c 'import re, subprocess, sys

repo_dir, diff_spec, scan_comments_str = sys.argv[1:4]
scan_comments = (scan_comments_str == "1")

SECRET_PATTERNS = [
    ("github-pat", re.compile(r"\bgithub_pat_[A-Za-z0-9_]{20,}")),
    ("github-token", re.compile(r"\bgh[pousr]_[A-Za-z0-9_]{20,}")),
    ("aws-access-key", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("pem-private-key", re.compile(r"-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----")),
    ("lya-service-token", re.compile(r"\blya_(?:at|rt|dc)_[A-Za-z0-9_-]{16,}")),
    ("slack-token", re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}")),
    ("provider-api-key", re.compile(r"\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}")),
]

ASSIGN_RE = re.compile(
    r"(?i)\b(?:api[_-]?key|secret(?:_key)?|password|passwd|private_key|access_token|auth_token|token)\b\s*[:=]\s*([\"\x27])([A-Za-z0-9+/=_-]{16,})\1"
)

PLACEHOLDER_WORDS = (
    "example",
    "placeholder",
    "changeme",
    "change_me",
    "redacted",
    "dummy",
    "sample",
    "fake",
    "your_",
    "replace_me",
    "test_only",
)

NON_CODE_PREFIXES = (
    "tests/",
    "docs/",
    ".agents/",
    ".claude/",
    "skills/",
    "personas/",
    "templates/",
)

NON_CODE_EXTS = (
    ".md",
    ".txt",
    ".rst",
    ".json",
    ".yml",
    ".yaml",
    ".toml",
    ".xml",
    ".lock",
    ".csv",
    ".svg",
    ".example",
)

COMMENT_LINE_RE = re.compile(
    r"^\s*(?://|/\*|\*|--|#(?!include\b|define\b|pragma\b|ifdef\b|ifndef\b|endif\b|!))(.*)$"
)

HISTORY_COMMENT_RE = re.compile(
    r"(?i)\b(?:fixed\s+(?:old\s+|the\s+|a\s+)?bug|was\s+broken|previously\s+(?:did|used|returned|had|was)|used\s+to\s+(?:be|do|have|return)|formerly\s+(?:did|was|used)|replaces\s+old|old\s+implementation)\b"
)

BARE_TODO_RE = re.compile(r"\b(?:TODO|FIXME)\b(?!\s*\(#\d+\):)")

HUNK_RE = re.compile(r"^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@")

def is_placeholder_secret(val):
    if "<" in val or ">" in val or "***" in val or "..." in val:
        return True
    low = val.lower()
    for word in PLACEHOLDER_WORDS:
        if word in low:
            return True
    if len(set(val)) < 5:
        return True
    return False

def is_code_file(path):
    norm = path.lstrip("./")
    for pref in NON_CODE_PREFIXES:
        if norm.startswith(pref):
            return False
    low = norm.lower()
    for ext in NON_CODE_EXTS:
        if low.endswith(ext):
            return False
    return True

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

raw_out = run_git_bytes(["diff", "--raw", "-M", "-z"] + diff_args + ["--"])
tokens = raw_out.split(b"\x00")
files = []
i = 0
while i < len(tokens):
    tok = tokens[i]
    i += 1
    if not tok or not tok.startswith(b":"):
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
    else:
        if i >= len(tokens):
            break
        old_p = None
        new_p = tokens[i].decode("utf-8", errors="surrogateescape")
        i += 1

    if status.startswith("D"):
        continue
    if old_mode in ("120000", "160000") or new_mode in ("120000", "160000"):
        continue
    files.append((old_p, new_p))

findings = []
for old_p, new_p in files:
    path_args = [old_p, new_p] if old_p is not None else [new_p]
    patch_bytes = run_git_bytes(
        ["-c", "core.quotePath=false", "diff", "-U0", "-M", "--no-color", "--no-ext-diff"]
        + diff_args
        + ["--"]
        + path_args
    )
    if not patch_bytes:
        continue
    patch_text = patch_bytes.decode("utf-8", errors="replace")
    cur_line = 0
    old_rem = 0
    new_rem = 0
    in_hunk = False
    code_file = is_code_file(new_p)

    for raw_line in patch_text.split("\n"):
        if not in_hunk:
            m_hunk = HUNK_RE.match(raw_line)
            if m_hunk:
                old_rem = int(m_hunk.group(2)) if m_hunk.group(2) is not None else 1
                new_rem = int(m_hunk.group(4)) if m_hunk.group(4) is not None else 1
                cur_line = int(m_hunk.group(3))
                in_hunk = (old_rem > 0 or new_rem > 0)
            continue

        if raw_line.startswith("+"):
            new_rem -= 1
            line_text = raw_line[1:].rstrip("\r")
            matched_secret = False
            for pat_id, rx in SECRET_PATTERNS:
                if rx.search(line_text):
                    findings.append(f"{new_p}:{cur_line} {pat_id}: potential secret detected")
                    matched_secret = True
                    break
            if not matched_secret:
                m_assign = ASSIGN_RE.search(line_text)
                if m_assign and not is_placeholder_secret(m_assign.group(2)):
                    findings.append(f"{new_p}:{cur_line} secret-assignment: potential secret detected")

            if scan_comments and code_file:
                m_comment = COMMENT_LINE_RE.match(line_text)
                if m_comment:
                    comment_body = m_comment.group(1)
                    if HISTORY_COMMENT_RE.search(comment_body):
                        findings.append(
                            f"{new_p}:{cur_line} history-comment: avoid history-narrating comments; explain why instead"
                        )
                    elif BARE_TODO_RE.search(comment_body):
                        findings.append(
                            f"{new_p}:{cur_line} bare-todo: TODO/FIXME must reference an issue like TODO(#12):"
                        )

            cur_line += 1
            if old_rem <= 0 and new_rem <= 0:
                in_hunk = False
        elif raw_line.startswith("-"):
            old_rem -= 1
            if old_rem <= 0 and new_rem <= 0:
                in_hunk = False
        elif raw_line.startswith(" "):
            old_rem -= 1
            new_rem -= 1
            cur_line += 1
            if old_rem <= 0 and new_rem <= 0:
                in_hunk = False
        elif raw_line.startswith("\\"):
            continue

if findings:
    for msg in findings:
        sys.stderr.buffer.write(("slophound secrets: " + msg + "\n").encode("utf-8", errors="surrogateescape"))
    sys.exit(1)

sys.exit(0)
' "$repo_dir" "$diff_spec" "$scan_comments"
}
