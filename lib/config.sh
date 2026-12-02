#!/bin/sh
# Repository configuration loader for .slophound.json with documented defaults.
# Expects lib/json.sh to be sourced (or locates it relative to this file).

if ! command -v json_validate_object >/dev/null 2>&1; then
  _CFG_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_CFG_LIB_DIR/json.sh" ]; then
    . "$_CFG_LIB_DIR/json.sh"
  fi
fi

SLOPHOUND_CFG_ALLOWED_PATHS=""
SLOPHOUND_CFG_PROTECTED_PATHS=""
SLOPHOUND_CFG_HELD_PATHS=""
SLOPHOUND_CFG_MAX_FILES="40"
SLOPHOUND_CFG_MAX_CHANGED_LINES="1200"
SLOPHOUND_CFG_PACKS=""
SLOPHOUND_CFG_LEASE_TTL_HOURS="3"
SLOPHOUND_CFG_QUOTA_PAUSE_TTL_HOURS="6"

config__is_pos_int() {
  case "${1:-}" in
    ""|*[!0-9]*) return 1 ;;
    0) return 1 ;;
    *) return 0 ;;
  esac
}

config__validate_glob_list() {
  list_val=${1:-}
  field_name=${2:-}
  [ -n "$list_val" ] || return 0
  while IFS= read -r entry; do
    [ -n "$entry" ] || continue
    case "$entry" in
      /*)
        printf 'slophound: %s entry must not start with /: %s\n' "$field_name" "$entry" >&2
        return 2
        ;;
      ..|../*|*/..|*/../*)
        printf 'slophound: %s entry must not contain .. traversal: %s\n' "$field_name" "$entry" >&2
        return 2
        ;;
    esac
  done <<EOF
$list_val
EOF
  return 0
}

config__set_defaults() {
  SLOPHOUND_CFG_ALLOWED_PATHS="src/**
tests/**"
  SLOPHOUND_CFG_PROTECTED_PATHS=".github/workflows/**
.slophound.json
guardrails.config.php
.agents/**
.claude/**
bin/**
lib/**
packs/**
tests/**"
  SLOPHOUND_CFG_HELD_PATHS="**/*.lock
**/package.json
**/composer.json
**/go.mod
**/Cargo.toml
**/pyproject.toml
.github/**"
  SLOPHOUND_CFG_MAX_FILES="40"
  SLOPHOUND_CFG_MAX_CHANGED_LINES="1200"
  SLOPHOUND_CFG_PACKS=""
  SLOPHOUND_CFG_LEASE_TTL_HOURS="3"
  SLOPHOUND_CFG_QUOTA_PAUSE_TTL_HOURS="6"
}

config_load() {
  target_dir=${1:-.}
  config__set_defaults

  cfg_file="$target_dir/.slophound.json"
  if [ ! -e "$cfg_file" ]; then
    return 0
  fi

  if [ ! -f "$cfg_file" ] || ! json_validate_object "$cfg_file"; then
    printf 'slophound: invalid JSON object in %s\n' "$cfg_file" >&2
    return 2
  fi

  if json_has_key "$cfg_file" "max_files"; then
    val=$(json_get "$cfg_file" "max_files" "") || return 2
    if ! config__is_pos_int "$val"; then
      printf 'slophound: max_files must be a positive integer\n' >&2
      return 2
    fi
    SLOPHOUND_CFG_MAX_FILES=$val
  fi

  if json_has_key "$cfg_file" "max_changed_lines"; then
    val=$(json_get "$cfg_file" "max_changed_lines" "") || return 2
    if ! config__is_pos_int "$val"; then
      printf 'slophound: max_changed_lines must be a positive integer\n' >&2
      return 2
    fi
    SLOPHOUND_CFG_MAX_CHANGED_LINES=$val
  fi

  if json_has_key "$cfg_file" "lease_ttl_hours"; then
    val=$(json_get "$cfg_file" "lease_ttl_hours" "") || return 2
    if ! config__is_pos_int "$val"; then
      printf 'slophound: lease_ttl_hours must be a positive integer\n' >&2
      return 2
    fi
    SLOPHOUND_CFG_LEASE_TTL_HOURS=$val
  fi

  if json_has_key "$cfg_file" "quota_pause_ttl_hours"; then
    val=$(json_get "$cfg_file" "quota_pause_ttl_hours" "") || return 2
    if ! config__is_pos_int "$val"; then
      printf 'slophound: quota_pause_ttl_hours must be a positive integer\n' >&2
      return 2
    fi
    SLOPHOUND_CFG_QUOTA_PAUSE_TTL_HOURS=$val
  fi

  if json_has_key "$cfg_file" "packs"; then
    SLOPHOUND_CFG_PACKS=$(json_get_list "$cfg_file" "packs") || return 2
  fi

  if json_has_key "$cfg_file" "allowed_paths"; then
    SLOPHOUND_CFG_ALLOWED_PATHS=$(json_get_list "$cfg_file" "allowed_paths") || return 2
    config__validate_glob_list "$SLOPHOUND_CFG_ALLOWED_PATHS" "allowed_paths" || return 2
  fi

  if json_has_key "$cfg_file" "protected_paths"; then
    SLOPHOUND_CFG_PROTECTED_PATHS=$(json_get_list "$cfg_file" "protected_paths") || return 2
    config__validate_glob_list "$SLOPHOUND_CFG_PROTECTED_PATHS" "protected_paths" || return 2
  fi

  if json_has_key "$cfg_file" "held_paths"; then
    SLOPHOUND_CFG_HELD_PATHS=$(json_get_list "$cfg_file" "held_paths") || return 2
    config__validate_glob_list "$SLOPHOUND_CFG_HELD_PATHS" "held_paths" || return 2
  fi

  return 0
}

config_allowed_paths() {
  [ -n "$SLOPHOUND_CFG_ALLOWED_PATHS" ] && printf '%s\n' "$SLOPHOUND_CFG_ALLOWED_PATHS" || true
}

config_protected_paths() {
  [ -n "$SLOPHOUND_CFG_PROTECTED_PATHS" ] && printf '%s\n' "$SLOPHOUND_CFG_PROTECTED_PATHS" || true
}

config_held_paths() {
  [ -n "$SLOPHOUND_CFG_HELD_PATHS" ] && printf '%s\n' "$SLOPHOUND_CFG_HELD_PATHS" || true
}

config_max_files() {
  printf '%s\n' "$SLOPHOUND_CFG_MAX_FILES"
}

config_max_changed_lines() {
  printf '%s\n' "$SLOPHOUND_CFG_MAX_CHANGED_LINES"
}

config_packs() {
  [ -n "$SLOPHOUND_CFG_PACKS" ] && printf '%s\n' "$SLOPHOUND_CFG_PACKS" || true
}

config_lease_ttl_hours() {
  printf '%s\n' "$SLOPHOUND_CFG_LEASE_TTL_HOURS"
}

config_quota_pause_ttl_hours() {
  printf '%s\n' "$SLOPHOUND_CFG_QUOTA_PAUSE_TTL_HOURS"
}
