#!/bin/sh
set -eu

REPO="LendYourAI/slophound"
SLOPHOUND_VERSION="${SLOPHOUND_VERSION:-latest}"
SLOPHOUND_INSTALL_DIR="${SLOPHOUND_INSTALL_DIR:-${HOME}/.local/bin}"
SLOPHOUND_UNINSTALL=0

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Install the slophound CLI binary from GitHub Releases (with SHA256 verification)
or fall back to `go install` when no release is published yet.

Options:
  --version <ver>   Release tag to install (e.g. v0.6.1-alpha or latest; default: latest)
  --dir <path>      Installation directory (default: $HOME/.local/bin)
  --uninstall       Remove the installed slophound binary from --dir
  -h, --help        Show this help message

Environment:
  SLOPHOUND_VERSION      Overrides default version (same as --version)
  SLOPHOUND_INSTALL_DIR  Overrides install directory (same as --dir)
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --version)
      if [ "$#" -lt 2 ]; then
        printf 'install.sh: --version requires a value\n' >&2
        exit 2
      fi
      SLOPHOUND_VERSION="$2"
      shift 2
      ;;
    --version=*)
      SLOPHOUND_VERSION="${1#--version=}"
      shift
      ;;
    --dir)
      if [ "$#" -lt 2 ]; then
        printf 'install.sh: --dir requires a value\n' >&2
        exit 2
      fi
      SLOPHOUND_INSTALL_DIR="$2"
      shift 2
      ;;
    --dir=*)
      SLOPHOUND_INSTALL_DIR="${1#--dir=}"
      shift
      ;;
    --uninstall)
      SLOPHOUND_UNINSTALL=1
      shift
      ;;
    --)
      shift
      break
      ;;
    *)
      printf 'install.sh: unknown option: %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

case "$SLOPHOUND_VERSION" in
  ""|*/*|*..*)
    printf 'install.sh: invalid version: %s\n' "$SLOPHOUND_VERSION" >&2
    exit 2
    ;;
esac
if ! printf '%s' "$SLOPHOUND_VERSION" | grep -Eq '^[A-Za-z0-9._+-]+$'; then
  printf 'install.sh: invalid characters in version: %s\n' "$SLOPHOUND_VERSION" >&2
  exit 2
fi

if [ -z "$SLOPHOUND_INSTALL_DIR" ]; then
  printf 'install.sh: install directory must not be empty\n' >&2
  exit 2
fi

if [ "$SLOPHOUND_UNINSTALL" -eq 1 ]; then
  target_bin="${SLOPHOUND_INSTALL_DIR%/}/slophound"
  if [ -e "$target_bin" ] || [ -L "$target_bin" ]; then
    rm -f -- "$target_bin"
    printf 'Removed %s\n' "$target_bin"
  else
    printf 'No slophound binary found at %s\n' "$target_bin"
  fi
  exit 0
fi

fallback_go_install() {
  if ! command -v go >/dev/null 2>&1; then
    printf 'install.sh: no published release binary found for %s and `go` is not installed.\n' "$SLOPHOUND_VERSION" >&2
    printf 'Install Go 1.21+ from https://go.dev/dl/ and re-run, or run:\n' >&2
    printf '  go install github.com/LendYourAI/slophound/cmd/slophound@latest\n' >&2
    exit 1
  fi

  go_ref="latest"
  if [ "$SLOPHOUND_VERSION" != "latest" ]; then
    go_ref="v${SLOPHOUND_VERSION#v}"
  fi

  mkdir -p -- "$SLOPHOUND_INSTALL_DIR"
  SLOPHOUND_INSTALL_DIR=$(CDPATH= cd -- "$SLOPHOUND_INSTALL_DIR" && pwd)
  printf 'Falling back to `go install github.com/LendYourAI/slophound/cmd/slophound@%s`...\n' "$go_ref"
  GOBIN="$SLOPHOUND_INSTALL_DIR" go install "github.com/LendYourAI/slophound/cmd/slophound@${go_ref}"
  printf 'Installed slophound to %s/slophound\n' "$SLOPHOUND_INSTALL_DIR"
}

uname_s=$(uname -s 2>/dev/null || printf 'unknown')
case "$uname_s" in
  Linux) target_os="linux" ;;
  Darwin) target_os="darwin" ;;
  *)
    printf 'install.sh: unsupported OS %s (for Windows use install.ps1).\n' "$uname_s" >&2
    fallback_go_install
    exit 0
    ;;
esac

uname_m=$(uname -m 2>/dev/null || printf 'unknown')
case "$uname_m" in
  x86_64|amd64) target_arch="amd64" ;;
  aarch64|arm64) target_arch="arm64" ;;
  *)
    printf 'install.sh: unsupported architecture %s.\n' "$uname_m" >&2
    fallback_go_install
    exit 0
    ;;
esac

download_file() {
  src_url="$1"
  dest_path="$2"
  show_progress="${3:-0}"
  if command -v curl >/dev/null 2>&1; then
    if [ "$show_progress" -eq 1 ] && [ -t 2 ]; then
      curl -fSL --progress-bar --connect-timeout 15 --speed-time 30 --speed-limit 1 --proto '=https' --tlsv1.2 -o "$dest_path" -- "$src_url"
    else
      curl -fsSL --connect-timeout 15 --speed-time 30 --speed-limit 1 --proto '=https' --tlsv1.2 -o "$dest_path" -- "$src_url"
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ "$show_progress" -eq 1 ] && [ -t 2 ]; then
      wget --https-only --connect-timeout=15 --read-timeout=30 --progress=bar:force --output-document="$dest_path" -- "$src_url"
    else
      wget -q --https-only --connect-timeout=15 --read-timeout=30 --output-document="$dest_path" -- "$src_url"
    fi
  else
    printf 'install.sh: curl or wget is required to download release artifacts.\n' >&2
    return 127
  fi
}

compute_sha256() {
  target_file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -- "$target_file" | awk '{print $1}' | tr '[:upper:]' '[:lower:]'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 -- "$target_file" | awk '{print $1}' | tr '[:upper:]' '[:lower:]'
  else
    printf 'install.sh: sha256sum or shasum is required for SHA256 verification.\n' >&2
    return 1
  fi
}

if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
  printf 'install.sh: neither curl nor wget is installed.\n' >&2
  fallback_go_install
  exit 0
fi

if ! command -v tar >/dev/null 2>&1; then
  printf 'install.sh: tar is required to extract release archives.\n' >&2
  fallback_go_install
  exit 0
fi

if [ "$SLOPHOUND_VERSION" = "latest" ]; then
  base_url="https://github.com/${REPO}/releases/latest/download"
  asset_pattern="slophound_*_${target_os}_${target_arch}.tar.gz"
else
  clean_ver="${SLOPHOUND_VERSION#v}"
  tag="v${clean_ver}"
  base_url="https://github.com/${REPO}/releases/download/${tag}"
  asset_pattern="slophound_${clean_ver}_${target_os}_${target_arch}.tar.gz"
fi

tmp_dir=$(mktemp -d)
trap 'rm -rf -- "$tmp_dir"' EXIT

checksums_file="${tmp_dir}/checksums.txt"
if ! download_file "${base_url}/checksums.txt" "$checksums_file"; then
  printf 'Release checksums not available at %s/checksums.txt.\n' "$base_url"
  fallback_go_install
  exit 0
fi

expected_sha=""
asset_name=""
while IFS= read -r line || [ -n "$line" ]; do
  line=$(printf '%s' "$line" | tr -d '\r')
  [ -n "$line" ] || continue
  sha="${line%%[[:space:]]*}"
  rest="${line#"$sha"}"
  file=$(printf '%s' "$rest" | sed 's/^[[:space:]]*//; s/^\*//')
  case "$file" in
    */*|*..*|'') continue ;;
  esac
  # shellcheck disable=SC2254
  case "$file" in
    $asset_pattern)
      expected_sha=$(printf '%s' "$sha" | tr '[:upper:]' '[:lower:]')
      asset_name="$file"
      break
      ;;
  esac
done < "$checksums_file"

if [ -z "$asset_name" ] || ! printf '%s' "$expected_sha" | grep -Eq '^[0-9a-f]{64}$'; then
  printf 'install.sh: checksum entry missing in checksums.txt for %s\n' "$asset_pattern" >&2
  exit 1
fi

archive_path="${tmp_dir}/${asset_name}"
if ! download_file "${base_url}/${asset_name}" "$archive_path" 1; then
  printf 'install.sh: failed to download %s/%s\n' "$base_url" "$asset_name" >&2
  fallback_go_install
  exit 0
fi

actual_sha=$(compute_sha256 "$archive_path")
if [ "$actual_sha" != "$expected_sha" ]; then
  printf 'install.sh: SHA256 checksum mismatch for %s (expected %s, got %s)\n' "$asset_name" "$expected_sha" "$actual_sha" >&2
  exit 1
fi

extract_dir="${tmp_dir}/extract"
mkdir -p -- "$extract_dir"
tar -xzf "$archive_path" -C "$extract_dir"

if [ ! -f "${extract_dir}/slophound" ]; then
  printf 'install.sh: extracted archive %s does not contain slophound binary\n' "$asset_name" >&2
  exit 1
fi

mkdir -p -- "$SLOPHOUND_INSTALL_DIR"
cp -- "${extract_dir}/slophound" "${SLOPHOUND_INSTALL_DIR}/slophound"
chmod 755 -- "${SLOPHOUND_INSTALL_DIR}/slophound"

printf 'Installed %s to %s/slophound\n' "$asset_name" "$SLOPHOUND_INSTALL_DIR"
"${SLOPHOUND_INSTALL_DIR}/slophound" --version

case ":${PATH}:" in
  *":${SLOPHOUND_INSTALL_DIR}:"*) ;;
  *)
    printf 'Note: add %s to your PATH, for example:\n' "$SLOPHOUND_INSTALL_DIR"
    printf '  export PATH="%s:$PATH"\n' "$SLOPHOUND_INSTALL_DIR"
    ;;
esac
