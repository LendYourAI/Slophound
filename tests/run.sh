#!/bin/sh
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

race_flag=""
for arg in "$@"; do
  case "$arg" in
    --race) race_flag="-race" ;;
    -h|--help)
      printf 'Usage: %s [--race]\n' "$0"
      exit 0
      ;;
    *)
      printf 'Unknown argument: %s\n' "$arg" >&2
      exit 2
      ;;
  esac
done

log_stage() {
  printf '==> %s\n' "$1"
}

fail_with() {
  printf 'FAIL: %s\n' "$1" >&2
  printf '\nRAN: ./tests/run.sh\n'
  printf 'RESULT: FAILED at %s\n' "$2"
  printf 'TESTS: go failed\n'
  printf 'SEEDS: n/a\n'
  printf 'NOT RUN: subsequent stages skipped after failure\n'
  exit 1
}

# 1. LF line-ending hygiene check (PowerShell .ps1 files are excluded per .gitattributes).
log_stage "Checking LF line endings"
cr_char=$(printf '\r')
lf_failures=0
for check_root in "$ROOT_DIR/bin" "$ROOT_DIR/tests" "$ROOT_DIR/.agents" "$ROOT_DIR/templates" "$ROOT_DIR/packs" "$ROOT_DIR/cmd" "$ROOT_DIR/internal" "$ROOT_DIR/schema"; do
  [ -d "$check_root" ] || continue
  while IFS= read -r file; do
    [ -f "$file" ] || continue
    case "$file" in
      *.ps1|*.png|*.jpg|*.webp|*.avif|*.woff2) continue ;;
    esac
    if LC_ALL=C grep -q "$cr_char" -- "$file"; then
      printf 'CRLF detected: %s\n' "$file" >&2
      lf_failures=$((lf_failures + 1))
    fi
  done <<EOF
$(find "$check_root" -type f)
EOF
done

while IFS= read -r file; do
  [ -f "$file" ] || continue
  if LC_ALL=C grep -q "$cr_char" -- "$file"; then
    printf 'CRLF detected: %s\n' "$file" >&2
    lf_failures=$((lf_failures + 1))
  fi
done <<EOF
$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o -type f \( -name '*.sh' -o -name '*.go' -o -name '*.md' -o -name '*.yml' -o -name '*.yaml' \) -print)
EOF

if [ "$lf_failures" -ne 0 ]; then
  fail_with "$lf_failures file(s) contain CRLF line endings" "lf-hygiene"
fi

# 2. POSIX sh -n syntax validation across all shell scripts.
log_stage "Checking POSIX shell syntax (sh -n)"
sh_failures=0
for fixed_script in "$ROOT_DIR/bin/slophound" "$ROOT_DIR/bin/check" "$ROOT_DIR/tests/run.sh" "$ROOT_DIR/install.sh"; do
  if [ -f "$fixed_script" ]; then
    if ! sh -n -- "$fixed_script"; then
      printf 'Syntax error: %s\n' "$fixed_script" >&2
      sh_failures=$((sh_failures + 1))
    fi
  fi
done

while IFS= read -r sh_file; do
  [ -f "$sh_file" ] || continue
  if ! sh -n -- "$sh_file"; then
    printf 'Syntax error: %s\n' "$sh_file" >&2
    sh_failures=$((sh_failures + 1))
  fi
done <<EOF
$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o -type f -name '*.sh' -print)
EOF

if [ "$sh_failures" -ne 0 ]; then
  fail_with "$sh_failures shell script(s) failed sh -n" "sh-syntax"
fi

# 3. no-node, zero .php, and zero hardcoded downstream namespace checks.
log_stage "Checking no-node, zero .php, and zero proprietary namespaces"
node_hits=$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o \( -name 'node_modules' -o -name 'package.json' -o -name 'package-lock.json' -o -name 'pnpm-lock.yaml' -o -name 'yarn.lock' \) -print)
if [ -n "$node_hits" ]; then
  printf '%s\n' "$node_hits" >&2
  fail_with "Node/npm artifacts are forbidden" "no-node"
fi

php_hits=$(find "$ROOT_DIR" -path "$ROOT_DIR/.git" -prune -o -type f -name '*.php' -print)
if [ -n "$php_hits" ]; then
  printf '%s\n' "$php_hits" >&2
  fail_with "Zero .php files allowed in Slophound repo" "no-php"
fi

ns_pattern='LendYourAi[\\]+Modules'
ns_failures=0
for ns_dir in "$ROOT_DIR/bin" "$ROOT_DIR/.agents" "$ROOT_DIR/templates" "$ROOT_DIR/packs" "$ROOT_DIR/schema" "$ROOT_DIR/cmd" "$ROOT_DIR/internal"; do
  [ -d "$ns_dir" ] || continue
  if grep -rnEi "$ns_pattern" -- "$ns_dir" >&2; then
    ns_failures=$((ns_failures + 1))
  fi
done
if [ "$ns_failures" -ne 0 ]; then
  fail_with "Hardcoded downstream module namespace found" "no-proprietary-namespace"
fi

# 4. Go vet.
log_stage "Running go vet ./..."
if ! command -v go >/dev/null 2>&1; then
  fail_with "go toolchain not found on PATH" "go-vet"
fi
if ! (cd -- "$ROOT_DIR" && go vet ./...); then
  fail_with "go vet ./... failed" "go-vet"
fi

# 5. Go test suite (-race when --race is passed).
log_stage "Running go test ./..."
if [ -n "$race_flag" ]; then
  if ! (cd -- "$ROOT_DIR" && go test -race -count=1 ./...); then
    fail_with "go test failed" "go-tests"
  fi
else
  if ! (cd -- "$ROOT_DIR" && go test -count=1 ./...); then
    fail_with "go test failed" "go-tests"
  fi
fi

# 6. Compiled Go binary smoke test (version, doctor, check).
log_stage "Running compiled Go binary smoke tests"
tmp_smoke=$(mktemp -d)
trap 'rm -rf -- "$tmp_smoke"' EXIT

ext=""
case "$(uname -s 2>/dev/null || true)" in
  *MINGW*|*MSYS*|*CYGWIN*) ext=".exe" ;;
esac
smoke_bin="$tmp_smoke/slophound$ext"
build_out="$smoke_bin"
smoke_repo="$tmp_smoke/smoke-repo"
if command -v cygpath >/dev/null 2>&1; then
  build_out=$(cygpath -m -- "$smoke_bin")
  smoke_repo_host=$(cygpath -m -- "$smoke_repo")
  root_dir_host=$(cygpath -m -- "$ROOT_DIR")
else
  smoke_repo_host="$smoke_repo"
  root_dir_host="$ROOT_DIR"
fi

if ! (cd -- "$ROOT_DIR" && go build -o "$build_out" ./cmd/slophound); then
  fail_with "go build ./cmd/slophound failed" "smoke-build"
fi

if ! "$smoke_bin" --version | grep -q '^slophound '; then
  fail_with "compiled binary --version failed" "smoke-version"
fi

if ! "$smoke_bin" doctor --repo-dir "$root_dir_host" >/dev/null; then
  fail_with "compiled binary doctor failed" "smoke-doctor"
fi

mkdir -p -- "$smoke_repo/src"
(
  cd -- "$smoke_repo"
  git init -q
  git config user.name "Smoke"
  git config user.email "smoke@slophound.local"
  printf 'package main\n' >src/main.go
  git add -- src/main.go
)
if ! "$smoke_bin" check --repo-dir "$smoke_repo_host" --staged --allowed "src/**" >/dev/null; then
  fail_with "compiled binary check smoke test failed" "smoke-check"
fi

printf '\nRAN: ./tests/run.sh\n'
printf 'RESULT: all stages passed\n'
printf 'TESTS: go passed, smoke passed\n'
printf 'SEEDS: n/a\n'
printf 'NOT RUN: none\n'
exit 0
