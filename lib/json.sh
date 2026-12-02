#!/bin/sh
# Portable JSON helpers using stdlib Python (skipping Windows Store stubs) or jq.
# Never executes eval on JSON data or file paths.

SLOPHOUND_JSON_BACKEND="${SLOPHOUND_JSON_BACKEND:-}"

json_detect_backend() {
  if [ -n "${SLOPHOUND_JSON_BACKEND:-}" ]; then
    printf '%s\n' "$SLOPHOUND_JSON_BACKEND"
    return 0
  fi

  old_ifs=$IFS
  IFS=':'
  for path_dir in $PATH; do
    [ -n "$path_dir" ] || continue
    for py_name in python3 python; do
      candidate="$path_dir/$py_name"
      if [ -x "$candidate" ] && [ ! -d "$candidate" ]; then
        if "$candidate" -c "import json" >/dev/null 2>&1; then
          IFS=$old_ifs
          SLOPHOUND_JSON_BACKEND="python:$candidate"
          printf '%s\n' "$SLOPHOUND_JSON_BACKEND"
          return 0
        fi
      fi
    done
  done
  IFS=$old_ifs

  if jq_bin=$(command -v jq 2>/dev/null) && [ -n "$jq_bin" ]; then
    if printf '{}' | "$jq_bin" -e . >/dev/null 2>&1; then
      SLOPHOUND_JSON_BACKEND="jq:$jq_bin"
      printf '%s\n' "$SLOPHOUND_JSON_BACKEND"
      return 0
    fi
  fi

  return 2
}

json__backend_kind() {
  json_detect_backend >/dev/null || return 2
  printf '%s\n' "${SLOPHOUND_JSON_BACKEND%%:*}"
}

json__backend_bin() {
  json_detect_backend >/dev/null || return 2
  printf '%s\n' "${SLOPHOUND_JSON_BACKEND#*:}"
}

json_validate() {
  file=${1:-}
  [ -f "$file" ] || return 1
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
try:
    json.load(sys.stdin)
except Exception:
    sys.exit(1)
' < "$file" >/dev/null 2>&1
    return $?
  fi

  "$bin" -e . < "$file" >/dev/null 2>&1
}

json_validate_object() {
  file=${1:-}
  [ -f "$file" ] || return 1
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(1)
if not isinstance(data, dict):
    sys.exit(1)
' < "$file" >/dev/null 2>&1
    return $?
  fi

  "$bin" -e 'type == "object"' < "$file" >/dev/null 2>&1
}

json_has_key() {
  file=${1:-}
  key=${2:-}
  [ -f "$file" ] || return 1
  [ -n "$key" ] || return 1
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
key = sys.argv[1]
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(1)
sys.exit(0 if isinstance(data, dict) and key in data else 1)
' "$key" < "$file" >/dev/null 2>&1
    return $?
  fi

  "$bin" -e --arg k "$key" 'type == "object" and has($k)' < "$file" >/dev/null 2>&1
}

json_get() {
  file=${1:-}
  key=${2:-}
  default_val=${3:-}
  [ -f "$file" ] || { printf '%s\n' "$default_val"; return 1; }
  [ -n "$key" ] || { printf '%s\n' "$default_val"; return 2; }
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
key = sys.argv[1]
default_val = sys.argv[2]
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(2)
if not isinstance(data, dict):
    sys.exit(2)
if key not in data or data[key] is None:
    out = default_val
else:
    val = data[key]
    if isinstance(val, bool):
        out = "true" if val else "false"
    elif isinstance(val, (str, int, float)):
        out = str(val)
    else:
        sys.exit(2)
sys.stdout.buffer.write((out + "\n").encode("utf-8"))
' "$key" "$default_val" < "$file"
    return $?
  fi

  "$bin" -r --arg k "$key" --arg d "$default_val" '
    if type != "object" then error("not object")
    elif (has($k) | not) or (.[$k] == null) then $d
    elif ((.[$k] | type) == "string") or ((.[$k] | type) == "number") or ((.[$k] | type) == "boolean") then (.[$k] | tostring)
    else error("non-scalar")
    end
  ' < "$file"
}

json_get_list() {
  file=${1:-}
  key=${2:-}
  [ -f "$file" ] || return 1
  [ -n "$key" ] || return 2
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  if [ "$kind" = "python" ]; then
    "$bin" -c 'import json, sys
key = sys.argv[1]
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(2)
if not isinstance(data, dict):
    sys.exit(2)
val = data.get(key)
if val is None:
    sys.exit(0)
if not isinstance(val, list):
    sys.exit(2)
out_lines = []
for item in val:
    if not isinstance(item, str):
        sys.exit(2)
    out_lines.append(item)
if out_lines:
    sys.stdout.buffer.write(("\n".join(out_lines) + "\n").encode("utf-8"))
' "$key" < "$file"
    return $?
  fi

  "$bin" -r --arg k "$key" '
    if type != "object" then error("not object")
    elif (has($k) | not) or (.[$k] == null) then empty
    elif (.[$k] | type) != "array" then error("not array")
    else .[$k][] | if type == "string" then . else error("non-string") end
    end
  ' < "$file"
}

json_write_default_config() {
  dest_file=${1:-}
  packs_csv=${2:-}
  [ -n "$dest_file" ] || return 2
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2

  dest_dir=$(dirname -- "$dest_file")
  mkdir -p -- "$dest_dir"
  case "$dest_dir" in
    -*) safe_dest_dir="./$dest_dir" ;;
    *) safe_dest_dir="$dest_dir" ;;
  esac
  tmp_file=$(mktemp -- "$safe_dest_dir/.slophound.json.XXXXXX")

  if [ "$kind" = "python" ]; then
    if ! "$bin" -c 'import json, sys
packs_csv = sys.argv[1]
packs = []
for raw in packs_csv.split(","):
    p = raw.strip()
    if p and p not in packs:
        packs.append(p)
cfg = {
    "version": 1,
    "packs": packs,
    "lease_ttl_hours": 3,
    "quota_pause_ttl_hours": 6,
    "max_files": 40,
    "max_changed_lines": 1200,
    "allowed_paths": [
        "src/**",
        "tests/**"
    ],
    "protected_paths": [
        ".github/workflows/**",
        ".slophound.json",
        "guardrails.config.php",
        ".agents/**",
        ".claude/**",
        "bin/**",
        "lib/**",
        "packs/**",
        "tests/**"
    ],
    "held_paths": [
        "**/*.lock",
        "**/package.json",
        "**/composer.json",
        "**/go.mod",
        "**/Cargo.toml",
        "**/pyproject.toml",
        ".github/**"
    ]
}
sys.stdout.buffer.write((json.dumps(cfg, indent=2) + "\n").encode("utf-8"))
' "$packs_csv" > "$tmp_file"; then
      rm -f -- "$tmp_file"
      return 1
    fi
  else
    if ! "$bin" -n --arg csv "$packs_csv" '{
      version: 1,
      packs: ($csv | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(length > 0)) | unique),
      lease_ttl_hours: 3,
      quota_pause_ttl_hours: 6,
      max_files: 40,
      max_changed_lines: 1200,
      allowed_paths: ["src/**", "tests/**"],
      protected_paths: [
        ".github/workflows/**",
        ".slophound.json",
        "guardrails.config.php",
        ".agents/**",
        ".claude/**",
        "bin/**",
        "lib/**",
        "packs/**",
        "tests/**"
      ],
      held_paths: [
        "**/*.lock",
        "**/package.json",
        "**/composer.json",
        "**/go.mod",
        "**/Cargo.toml",
        "**/pyproject.toml",
        ".github/**"
      ]
    }' > "$tmp_file"; then
      rm -f -- "$tmp_file"
      return 1
    fi
  fi

  mv -f -- "$tmp_file" "$dest_file"
}
