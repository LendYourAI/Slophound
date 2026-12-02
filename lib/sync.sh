#!/bin/sh
# Two-way governance sync bridge for downstream repositories.
# Syncs canonical core skills, personas, .claude/agents/ shims, .github/ templates,
# and optional stack packs while preserving repo-custom configs and skills.

if ! command -v json__backend_kind >/dev/null 2>&1; then
  _SYNC_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_SYNC_LIB_DIR/json.sh" ]; then
    . "$_SYNC_LIB_DIR/json.sh"
  fi
fi

sync_usage() {
  cat <<'EOF'
Usage: slophound sync [--dry-run] [--pack <name>] [--force] [--] <target-repo>

Options:
  --dry-run       Report planned ADD/UPDATE/UNCHANGED/PRESERVE actions without writing files
  --pack <name>   Sync optional stack pack (repeatable; auto-detected if installed or configured)
  --force         Overwrite preserved custom files such as CODEOWNERS and pack skills
  -h, --help      Show sync usage
EOF
}

sync__root_dir() {
  if [ -n "${SLOPHOUND_ROOT:-}" ] && [ -d "${SLOPHOUND_ROOT}" ]; then
    printf '%s\n' "$SLOPHOUND_ROOT"
    return 0
  fi
  _s_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  CDPATH= cd -- "$_s_dir/.." && pwd
}

sync__realpath_dir() {
  dir_path=$1
  resolved=$(CDPATH= cd -P -- "$dir_path" 2>/dev/null && pwd -P) || return 1
  if command -v cygpath >/dev/null 2>&1; then
    resolved=$(cygpath -m -- "$resolved")
  fi
  printf '%s\n' "$resolved"
}

sync__has_traversal() {
  norm_t=$(printf '%s' "${1:-}" | tr '\\' '/')
  case "$norm_t" in
    ..|../*|*/..|*/../*)
      return 0
      ;;
  esac
  return 1
}

sync__path_cmp_norm() {
  if command -v cygpath >/dev/null 2>&1; then
    printf '%s' "${1:-}" | tr '[:upper:]' '[:lower:]'
  else
    printf '%s' "${1:-}"
  fi
}

sync__assert_no_symlink_ancestors() {
  target_root=$1
  rel_path=$2

  case "$rel_path" in
    ""|/*)
      printf 'slophound sync: invalid relative target path: %s\n' "$rel_path" >&2
      return 2
      ;;
  esac
  if sync__has_traversal "$rel_path"; then
    printf 'slophound sync: relative target path must not contain ..: %s\n' "$rel_path" >&2
    return 2
  fi

  if [ -L "$target_root" ]; then
    printf 'slophound sync: refusing symlink target root: %s\n' "$target_root" >&2
    return 2
  fi

  root_real=$(sync__realpath_dir "$target_root") || {
    printf 'slophound sync: unable to resolve target root: %s\n' "$target_root" >&2
    return 2
  }
  root_cmp=$(sync__path_cmp_norm "$root_real")

  cur=$target_root
  rest=$rel_path
  while [ -n "$rest" ]; do
    case "$rest" in
      */*)
        seg=${rest%%/*}
        rest=${rest#*/}
        ;;
      *)
        seg=$rest
        rest=""
        ;;
    esac
    [ -n "$seg" ] || continue
    cur="$cur/$seg"
    if [ -L "$cur" ]; then
      printf 'slophound sync: refusing symlink path component: %s\n' "$cur" >&2
      return 2
    fi
    if [ -d "$cur" ]; then
      cur_real=$(sync__realpath_dir "$cur") || {
        printf 'slophound sync: unable to resolve directory: %s\n' "$cur" >&2
        return 2
      }
      cur_cmp=$(sync__path_cmp_norm "$cur_real")
      case "$cur_cmp" in
        "$root_cmp"|"$root_cmp"/*) ;;
        *)
          printf 'slophound sync: path resolves outside target root: %s\n' "$cur" >&2
          return 2
          ;;
      esac
    fi
  done

  return 0
}

sync__preflight_paths() {
  target_root=$1
  for check_rel in \
    ".slophound.json" \
    ".agents" \
    ".agents/skills" \
    ".agents/personas" \
    ".agents/.slophound-manifest.json" \
    ".claude" \
    ".claude/agents" \
    ".github" \
    ".github/ISSUE_TEMPLATE" \
    ".github/CODEOWNERS" \
    ".github/pull_request_template.md" \
    "skills" \
    "personas" \
    "packs" \
    "tools" \
    "tools/slophound" \
    "tools/slophound/packs" \
    "guardrails.config.php"
  do
    sync__assert_no_symlink_ancestors "$target_root" "$check_rel" || return $?
  done
  return 0
}

sync__validate_pack_name() {
  case "${1:-}" in
    ""|*[!a-zA-Z0-9_-]*)
      return 1
      ;;
  esac
  return 0
}

sync__append_unique_line() {
  current_list=${1:-}
  candidate=${2:-}
  [ -n "$candidate" ] || {
    printf '%s' "$current_list"
    return 0
  }
  while IFS= read -r existing; do
    [ -n "$existing" ] || continue
    if [ "$existing" = "$candidate" ]; then
      printf '%s' "$current_list"
      return 0
    fi
  done <<EOF
$current_list
EOF
  if [ -z "$current_list" ]; then
    printf '%s' "$candidate"
  else
    printf '%s\n%s' "$current_list" "$candidate"
  fi
}

sync__sha256_file() {
  target_file=$1
  if command -v sha256sum >/dev/null 2>&1; then
    sum_out=$(sha256sum -- "$target_file") || return 2
    printf '%s\n' "${sum_out%% *}"
    return 0
  fi
  kind=$(json__backend_kind) || return 2
  bin=$(json__backend_bin) || return 2
  if [ "$kind" = "python" ]; then
    "$bin" -c 'import hashlib, sys
sys.stdout.write(hashlib.sha256(sys.stdin.buffer.read()).hexdigest() + "\n")
' < "$target_file"
    return $?
  fi
  return 2
}

sync__write_manifest() {
  target_root=$1
  manifest_rel=".agents/.slophound-manifest.json"
  manifest_path="$target_root/$manifest_rel"
  slophound_ver=$2
  packs_lines=$3
  synced_tsv=$4
  preserved_lines=$5

  sync__assert_no_symlink_ancestors "$target_root" "$manifest_rel" || return $?

  kind=$(json__backend_kind) || {
    printf 'slophound sync: JSON backend (python3 or jq) is required to write manifest\n' >&2
    return 2
  }
  bin=$(json__backend_bin) || return 2

  manifest_dir=$(dirname -- "$manifest_path")
  if [ -L "$manifest_dir" ]; then
    printf 'slophound sync: refusing symlink manifest directory: %s\n' "$manifest_dir" >&2
    return 2
  fi
  mkdir -p -- "$manifest_dir"
  sync__assert_no_symlink_ancestors "$target_root" "$manifest_rel" || return $?
  case "$manifest_dir" in
    -*) safe_dir="./$manifest_dir" ;;
    *) safe_dir="$manifest_dir" ;;
  esac
  tmp_manifest=$(mktemp -- "$safe_dir/.slophound-manifest.json.XXXXXX")

  if [ "$kind" = "python" ]; then
    if ! printf '%s\0%s\0%s' "$packs_lines" "$synced_tsv" "$preserved_lines" | "$bin" -c 'import json, sys
ver = sys.argv[1]
raw = sys.stdin.buffer.read().decode("utf-8")
parts = raw.split("\0")
packs_raw, synced_raw, preserved_raw = parts[0], parts[1], parts[2]
packs = [ln for ln in packs_raw.splitlines() if ln]
synced = []
for ln in synced_raw.splitlines():
    if not ln:
        continue
    path, digest = ln.split("\t", 1)
    synced.append({"path": path, "sha256": digest})
preserved = [ln for ln in preserved_raw.splitlines() if ln]
doc = {
    "version": 1,
    "slophound_version": ver,
    "packs": packs,
    "synced_files": synced,
    "preserved_files": preserved,
}
sys.stdout.buffer.write((json.dumps(doc, indent=2) + "\n").encode("utf-8"))
' "$slophound_ver" > "$tmp_manifest"; then
      rm -f -- "$tmp_manifest"
      return 1
    fi
  else
    if ! printf '%s\0%s\0%s' "$packs_lines" "$synced_tsv" "$preserved_lines" | "$bin" -R -s --arg ver "$slophound_ver" '
      split("\u0000") as $parts |
      ($parts[0] | split("\n") | map(select(length > 0))) as $packs |
      ($parts[1] | split("\n") | map(select(length > 0) | split("\t") | {path: .[0], sha256: .[1]})) as $synced |
      ($parts[2] | split("\n") | map(select(length > 0))) as $preserved |
      {
        version: 1,
        slophound_version: $ver,
        packs: $packs,
        synced_files: $synced,
        preserved_files: $preserved
      }
    ' > "$tmp_manifest"; then
      rm -f -- "$tmp_manifest"
      return 1
    fi
  fi

  mv -f -- "$tmp_manifest" "$manifest_path"
}

sync__record_synced() {
  rel_path=$1
  digest=$2
  tab_char=$(printf '\t')
  entry="${rel_path}${tab_char}${digest}"
  if [ -z "$SYNC_SYNCED_TSV" ]; then
    SYNC_SYNCED_TSV=$entry
  else
    SYNC_SYNCED_TSV="${SYNC_SYNCED_TSV}
${entry}"
  fi
}

sync__mark_preserved() {
  rel_path=$1
  sync__assert_no_symlink_ancestors "$SYNC_TARGET_DIR" "$rel_path" || return $?
  dst_path="$SYNC_TARGET_DIR/$rel_path"
  [ -e "$dst_path" ] || return 0
  case "
$SYNC_PRESERVED_LINES
" in
    *"
$rel_path
"*) return 0 ;;
  esac
  printf 'PRESERVE %s\n' "$rel_path"
  SYNC_PRESERVED_LINES=$(sync__append_unique_line "$SYNC_PRESERVED_LINES" "$rel_path")
}

sync__apply_file() {
  src_file=$1
  rel_dst=$2
  mode=$3
  exec_bit=${4:-0}

  if [ ! -f "$src_file" ]; then
    printf 'slophound sync: missing canonical source file: %s\n' "$src_file" >&2
    return 2
  fi

  sync__assert_no_symlink_ancestors "$SYNC_TARGET_DIR" "$rel_dst" || return $?
  dst_file="$SYNC_TARGET_DIR/$rel_dst"

  digest=$(sync__sha256_file "$src_file") || {
    printf 'slophound sync: failed to hash %s\n' "$src_file" >&2
    return 2
  }

  if [ ! -e "$dst_file" ]; then
    printf 'ADD %s\n' "$rel_dst"
    if [ "$SYNC_DRY_RUN" -eq 0 ]; then
      mkdir -p -- "$(dirname -- "$dst_file")"
      cp -- "$src_file" "$dst_file"
      if [ "$exec_bit" -eq 1 ]; then
        chmod +x -- "$dst_file"
      fi
    fi
    sync__record_synced "$rel_dst" "$digest"
    return 0
  fi

  if [ ! -f "$dst_file" ]; then
    printf 'slophound sync: non-regular file blocks destination: %s\n' "$rel_dst" >&2
    return 2
  fi

  if [ "$mode" = "preserve_unless_force" ] && [ "$SYNC_FORCE" -eq 0 ]; then
    sync__mark_preserved "$rel_dst"
    return 0
  fi

  if cmp -s -- "$src_file" "$dst_file"; then
    if [ "$exec_bit" -eq 1 ] && [ ! -x "$dst_file" ]; then
      printf 'UPDATE %s\n' "$rel_dst"
      if [ "$SYNC_DRY_RUN" -eq 0 ]; then
        chmod +x -- "$dst_file"
      fi
    else
      printf 'UNCHANGED %s\n' "$rel_dst"
    fi
  else
    printf 'UPDATE %s\n' "$rel_dst"
    if [ "$SYNC_DRY_RUN" -eq 0 ]; then
      mkdir -p -- "$(dirname -- "$dst_file")"
      cp -- "$src_file" "$dst_file"
      if [ "$exec_bit" -eq 1 ]; then
        chmod +x -- "$dst_file"
      fi
    fi
  fi

  sync__record_synced "$rel_dst" "$digest"
  return 0
}

sync__sync_pack() {
  root_dir=$1
  pack_name=$2
  pack_src="$root_dir/packs/$pack_name"

  if [ -d "$SYNC_TARGET_DIR/tools/slophound/packs/$pack_name" ] && [ ! -L "$SYNC_TARGET_DIR/tools/slophound/packs/$pack_name" ]; then
    pack_rel_dest="tools/slophound/packs/$pack_name"
  else
    pack_rel_dest="packs/$pack_name"
  fi
  sync__assert_no_symlink_ancestors "$SYNC_TARGET_DIR" "$pack_rel_dest" || return $?

  for subdir in bin src skills; do
    [ -d "$pack_src/$subdir" ] || continue
    while IFS= read -r src_item; do
      [ -n "$src_item" ] || continue
      rel_inside=${src_item#"$pack_src/"}
      exec_flag=0
      if [ "$subdir" = "bin" ]; then
        exec_flag=1
      fi
      sync__apply_file "$src_item" "$pack_rel_dest/$rel_inside" "managed" "$exec_flag" || return $?
    done <<EOF
$(find "$pack_src/$subdir" -type f | LC_ALL=C sort)
EOF
  done

  if [ -f "$pack_src/guardrails.config.example.php" ]; then
    sync__apply_file "$pack_src/guardrails.config.example.php" "$pack_rel_dest/guardrails.config.example.php" "managed" 0 || return $?
  fi

  sync__mark_preserved "$pack_rel_dest/guardrails.config.php" || return $?

  if [ -d "$pack_src/skills" ]; then
    while IFS= read -r skill_file; do
      [ -n "$skill_file" ] || continue
      rel_skill=${skill_file#"$pack_src/skills/"}
      sync__apply_file "$skill_file" ".agents/skills/$rel_skill" "preserve_unless_force" 0 || return $?
      if [ -d "$SYNC_TARGET_DIR/skills" ] && [ ! -L "$SYNC_TARGET_DIR/skills" ]; then
        sync__apply_file "$skill_file" "skills/$rel_skill" "preserve_unless_force" 0 || return $?
      fi
    done <<EOF
$(find "$pack_src/skills" -type f -name 'SKILL.md' | LC_ALL=C sort)
EOF
  fi

  return 0
}

cmd_sync() {
  SYNC_DRY_RUN=0
  SYNC_FORCE=0
  cli_packs=""
  target_dir=""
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
        --dry-run)
          SYNC_DRY_RUN=1
          shift
          continue
          ;;
        --force)
          SYNC_FORCE=1
          shift
          continue
          ;;
        --pack)
          if [ "$#" -lt 2 ] || [ -z "${2:-}" ]; then
            printf 'slophound sync: --pack requires a value\n' >&2
            return 2
          fi
          if ! sync__validate_pack_name "$2"; then
            printf 'slophound sync: invalid --pack name: %s\n' "$2" >&2
            return 2
          fi
          cli_packs=$(sync__append_unique_line "$cli_packs" "$2")
          shift 2
          continue
          ;;
        --pack=*)
          pack_val=${arg#--pack=}
          if ! sync__validate_pack_name "$pack_val"; then
            printf 'slophound sync: invalid --pack name: %s\n' "$pack_val" >&2
            return 2
          fi
          cli_packs=$(sync__append_unique_line "$cli_packs" "$pack_val")
          shift
          continue
          ;;
        -h|--help)
          sync_usage
          return 0
          ;;
        -*)
          printf 'slophound sync: unknown option: %s\n' "$arg" >&2
          return 2
          ;;
      esac
    fi

    if [ -n "$target_dir" ]; then
      printf 'slophound sync: unexpected argument: %s\n' "$arg" >&2
      return 2
    fi
    target_dir=$arg
    shift
  done

  if [ -z "$target_dir" ]; then
    printf 'slophound sync: <target-repo> is required\n' >&2
    sync_usage >&2
    return 2
  fi

  if sync__has_traversal "$target_dir"; then
    printf 'slophound sync: target path must not contain .. traversal: %s\n' "$target_dir" >&2
    return 2
  fi

  if [ -L "$target_dir" ]; then
    printf 'slophound sync: refusing symlink target directory: %s\n' "$target_dir" >&2
    return 2
  fi

  if [ ! -d "$target_dir" ]; then
    printf 'slophound sync: target directory does not exist: %s\n' "$target_dir" >&2
    return 2
  fi

  root_dir=$(sync__root_dir)
  root_real=$(sync__realpath_dir "$root_dir") || {
    printf 'slophound sync: unable to resolve slophound root directory\n' >&2
    return 2
  }
  target_real=$(sync__realpath_dir "$target_dir") || {
    printf 'slophound sync: unable to resolve target directory: %s\n' "$target_dir" >&2
    return 2
  }

  root_cmp=$root_real
  target_cmp=$target_real
  if command -v cygpath >/dev/null 2>&1; then
    root_cmp=$(printf '%s' "$root_real" | tr '[:upper:]' '[:lower:]')
    target_cmp=$(printf '%s' "$target_real" | tr '[:upper:]' '[:lower:]')
  fi
  if [ "$root_cmp" = "$target_cmp" ]; then
    printf 'slophound sync: refusing to sync slophound onto itself (%s)\n' "$target_dir" >&2
    return 2
  fi

  SYNC_TARGET_DIR=$target_dir
  SYNC_SYNCED_TSV=""
  SYNC_PRESERVED_LINES=""

  sync__preflight_paths "$target_dir" || return $?

  # Validate explicitly requested CLI packs.
  while IFS= read -r cli_pack; do
    [ -n "$cli_pack" ] || continue
    if [ ! -d "$root_dir/packs/$cli_pack" ]; then
      printf 'slophound sync: unknown pack: %s\n' "$cli_pack" >&2
      return 2
    fi
  done <<EOF
$cli_packs
EOF

  # Combine CLI packs with auto-detected packs from .slophound.json and target directories.
  active_packs=$cli_packs
  if [ -f "$target_dir/.slophound.json" ] && [ ! -L "$target_dir/.slophound.json" ]; then
    if ! json_validate_object "$target_dir/.slophound.json"; then
      printf 'slophound sync: invalid JSON object in %s/.slophound.json\n' "$target_dir" >&2
      return 2
    fi
    cfg_packs=$(json_get_list "$target_dir/.slophound.json" "packs") || {
      printf 'slophound sync: invalid packs field in %s/.slophound.json\n' "$target_dir" >&2
      return 2
    }
    while IFS= read -r cfg_pack; do
      [ -n "$cfg_pack" ] || continue
      if sync__validate_pack_name "$cfg_pack" && [ -d "$root_dir/packs/$cfg_pack" ]; then
        active_packs=$(sync__append_unique_line "$active_packs" "$cfg_pack")
      fi
    done <<EOF
$cfg_packs
EOF
  fi

  if [ -d "$root_dir/packs" ]; then
    for avail_pack_dir in "$root_dir/packs"/*; do
      [ -d "$avail_pack_dir" ] || continue
      avail_pack=$(basename -- "$avail_pack_dir")
      if { [ -d "$target_dir/packs/$avail_pack" ] && [ ! -L "$target_dir/packs/$avail_pack" ]; } ||
         { [ -d "$target_dir/tools/slophound/packs/$avail_pack" ] && [ ! -L "$target_dir/tools/slophound/packs/$avail_pack" ]; }; then
        active_packs=$(sync__append_unique_line "$active_packs" "$avail_pack")
      fi
    done
  fi

  # 1. Core canonical skills (.agents/skills/ always; skills/ if present).
  for skill_name in task-board-claim slice-spec-and-verify independent-pr-review; do
    src_skill="$root_dir/skills/$skill_name/SKILL.md"
    sync__apply_file "$src_skill" ".agents/skills/$skill_name/SKILL.md" "managed" 0 || return $?
    if [ -d "$target_dir/skills" ] && [ ! -L "$target_dir/skills" ]; then
      sync__apply_file "$src_skill" "skills/$skill_name/SKILL.md" "managed" 0 || return $?
    fi
  done

  # 2. Core canonical personas (.agents/personas/ always; personas/ if present).
  for persona_name in spec-architect principal-craftsman ui-art-director adversarial-breaker reality-checker; do
    src_persona="$root_dir/personas/$persona_name.md"
    sync__apply_file "$src_persona" ".agents/personas/$persona_name.md" "managed" 0 || return $?
    if [ -d "$target_dir/personas" ] && [ ! -L "$target_dir/personas" ]; then
      sync__apply_file "$src_persona" "personas/$persona_name.md" "managed" 0 || return $?
    fi
  done

  # 3. Core .claude/agents/ shims (never delete repo-custom agents).
  for agent_name in spec-architect principal-craftsman ui-art-director adversarial-breaker reality-checker independent-pr-reviewer; do
    src_agent="$root_dir/.claude/agents/$agent_name.md"
    sync__apply_file "$src_agent" ".claude/agents/$agent_name.md" "managed" 0 || return $?
  done

  # 4. GitHub issue and PR templates.
  sync__apply_file "$root_dir/templates/github/ISSUE_TEMPLATE/task-slice.yml" ".github/ISSUE_TEMPLATE/task-slice.yml" "managed" 0 || return $?
  sync__apply_file "$root_dir/templates/github/ISSUE_TEMPLATE/config.yml" ".github/ISSUE_TEMPLATE/config.yml" "managed" 0 || return $?
  sync__apply_file "$root_dir/templates/github/pull_request_template.md" ".github/pull_request_template.md" "managed" 0 || return $?

  # 5. CODEOWNERS: install only if missing unless --force is passed.
  sync__apply_file "$root_dir/templates/github/CODEOWNERS.example" ".github/CODEOWNERS" "preserve_unless_force" 0 || return $?

  # 6. Always preserve repo-local guardrails.config.php.
  sync__mark_preserved "guardrails.config.php" || return $?

  # 7. Optional or auto-detected stack packs.
  while IFS= read -r pack_name; do
    [ -n "$pack_name" ] || continue
    sync__sync_pack "$root_dir" "$pack_name" || return $?
  done <<EOF
$active_packs
EOF

  # 8. Record repo-local custom pack skills as preserved if no pack sync handled them.
  for local_skill in backend-slice frontend-ui; do
    if [ -e "$target_dir/.agents/skills/$local_skill/SKILL.md" ]; then
      case "
$SYNC_SYNCED_TSV
" in
        *"
.agents/skills/$local_skill/SKILL.md	"*) ;;
        *) sync__mark_preserved ".agents/skills/$local_skill/SKILL.md" || return $? ;;
      esac
    fi
    if [ -d "$target_dir/skills" ] && [ ! -L "$target_dir/skills" ] && [ -e "$target_dir/skills/$local_skill/SKILL.md" ]; then
      case "
$SYNC_SYNCED_TSV
" in
        *"
skills/$local_skill/SKILL.md	"*) ;;
        *) sync__mark_preserved "skills/$local_skill/SKILL.md" || return $? ;;
      esac
    fi
  done

  # 9. Write sync manifest ONLY on real sync (never during --dry-run).
  if [ "$SYNC_DRY_RUN" -eq 0 ]; then
    sync__write_manifest \
      "$target_dir" \
      "${SLOPHOUND_VERSION:-0.1.0}" \
      "$active_packs" \
      "$SYNC_SYNCED_TSV" \
      "$SYNC_PRESERVED_LINES" || return $?
    printf 'slophound sync: updated %s\n' "$target_dir"
  else
    printf 'slophound sync: dry-run complete for %s (zero files modified)\n' "$target_dir"
  fi

  return 0
}
