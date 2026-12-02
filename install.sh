#!/bin/sh
set -eu

usage() {
  cat <<'USAGE'
Usage: sh install.sh [options]

Install a prebuilt am binary on macOS without Go or administrator privileges.

Options:
  --repository OWNER/REPO  Release repository (default: wizicer/agents-management)
  --version VERSION        Release version, with or without v (default: latest)
  --bin-dir DIRECTORY      Installation directory (default: ~/.local/bin)
  --base-url URL           Override the release asset directory for a mirror or test
  --help                   Show this help

The installer verifies checksums and replaces only the am executable. It does not
modify shell startup files. Run am install separately to configure completion.
USAGE
}

fail() {
  printf 'install: %s\n' "$*" >&2
  exit 1
}

REPOSITORY=wizicer/agents-management
VERSION=latest
BIN_DIR="${HOME:?HOME must be set}/.local/bin"
BASE_URL=

while [ "$#" -gt 0 ]; do
  case "$1" in
    --repository|--version|--bin-dir|--base-url)
      [ "$#" -ge 2 ] || fail "missing value for $1"
      case "$1" in
        --repository) REPOSITORY=$2 ;;
        --version) VERSION=$2 ;;
        --bin-dir) BIN_DIR=$2 ;;
        --base-url) BASE_URL=$2 ;;
      esac
      shift 2
      ;;
    --help)
      usage
      exit 0
      ;;
    *) fail "unknown option: $1 (use --help)" ;;
  esac
done

[ "$(uname -s)" = Darwin ] || fail "this release currently supports macOS only"
case "$(uname -m)" in
  arm64|aarch64) ARCH=arm64 ;;
  x86_64) ARCH=amd64 ;;
  *) fail "unsupported architecture: $(uname -m)" ;;
esac

[ -n "$BIN_DIR" ] || fail "--bin-dir cannot be empty"
if [ "$VERSION" != latest ]; then
  printf '%s\n' "$VERSION" | grep -Eq '^v?[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$' ||
    fail "invalid release version: $VERSION"
fi
if [ -z "$BASE_URL" ]; then
  printf '%s\n' "$REPOSITORY" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$' ||
    fail "pass --repository OWNER/REPO"
  if [ "$VERSION" = latest ]; then
    BASE_URL="https://github.com/$REPOSITORY/releases/latest/download"
  else
    BASE_URL="https://github.com/$REPOSITORY/releases/download/v${VERSION#v}"
  fi
fi
BASE_URL=${BASE_URL%/}

for tool in curl tar shasum install; do
  command -v "$tool" >/dev/null 2>&1 || fail "required command not found: $tool"
done

WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/am-install.XXXXXX")
STAGED_BINARY=
cleanup() {
  if [ -n "$STAGED_BINARY" ]; then
    rm -f "$STAGED_BINARY"
  fi
  rm -rf "$WORK_DIR"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

ARCHIVE="am_darwin_${ARCH}.tar.gz"
download() {
  curl --fail --location --silent --show-error --retry 2 \
    --proto '=https,http' --connect-timeout 10 --max-time 120 \
    --url "$BASE_URL/$1" --output "$WORK_DIR/$1"
}

printf 'Downloading %s (%s)...\n' "$ARCHIVE" "$VERSION"
download checksums.txt || fail "could not download release checksums"
download "$ARCHIVE" || fail "could not download the macOS release archive"
EXPECTED=$(awk -v name="$ARCHIVE" '$2 == name || $2 == "*" name { print $1 }' "$WORK_DIR/checksums.txt")
[ "${#EXPECTED}" -eq 64 ] || fail "missing or ambiguous archive checksum"
case "$EXPECTED" in
  *[!0-9a-f]*) fail "invalid archive checksum" ;;
esac
ACTUAL=$(shasum -a 256 "$WORK_DIR/$ARCHIVE" | awk '{ print $1 }')
[ "$ACTUAL" = "$EXPECTED" ] || fail "checksum mismatch; installation was not changed"

tar -xzf "$WORK_DIR/$ARCHIVE" -C "$WORK_DIR" am
[ -f "$WORK_DIR/am" ] && [ ! -L "$WORK_DIR/am" ] || fail "archive does not contain a regular am executable"
SUMMARY=$("$WORK_DIR/am" --version) || fail "downloaded executable could not run on this Mac"
if [ "$VERSION" = latest ]; then
  case "$SUMMARY" in
    "am version "*) ;;
    *) fail "unexpected executable version output" ;;
  esac
else
  case "$SUMMARY" in
    "am version ${VERSION#v}"|"am version ${VERSION#v} ("*) ;;
    *) fail "downloaded executable does not match version $VERSION" ;;
  esac
fi

mkdir -p "$BIN_DIR"
[ ! -d "$BIN_DIR/am" ] || fail "the destination am path is a directory"
STAGED_BINARY=$(mktemp "$BIN_DIR/.am-install.XXXXXX")
install -m 755 "$WORK_DIR/am" "$STAGED_BINARY"
mv -f "$STAGED_BINARY" "$BIN_DIR/am"
STAGED_BINARY=
printf 'Installed %s\n%s\n' "$BIN_DIR/am" "$SUMMARY"
case ":${PATH:-}:" in
  *":$BIN_DIR:"*) ;;
  *) printf 'Add the installation directory to PATH: %s\n' "$BIN_DIR" ;;
esac
printf 'Optional: run am install to configure Bash/Zsh completion.\n'
