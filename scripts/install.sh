#!/bin/sh
# Install easyp (and easyp-mcp when bundled) from GitHub Releases.
# Usage:
#   curl -fsSL https://easyp.tech/install.sh | sh
#   curl -fsSL https://easyp.tech/install.sh | sh -s -- -b /usr/local/bin v1.0.0
set -eu

REPO="easyp-tech/easyp"
BASE_URL="${EASYP_RELEASE_BASE_URL:-https://github.com/${REPO}/releases}"
BINDIR="${HOME}/.local/bin"
DEBUG=0
RAW_VERSION="latest"
TMPDIR_WORK=""

usage() {
  cat <<'EOF'
Install EasyP CLI (easyp and easyp-mcp) from GitHub Releases.

Usage:
  install.sh [-b bindir] [-d] [-h] [version]

Options:
  -b <dir>   Destination directory (default: ~/.local/bin)
  -d         Enable debug output
  -h         Show this help message

Arguments:
  version    Release tag to install (default: latest), e.g. v1.0.0 or 1.0.0

Environment:
  EASYP_RELEASE_BASE_URL  Override release base URL (default: GitHub Releases)
EOF
}

log() {
  printf '%s\n' "$*" >&2
}

debug() {
  if [ "$DEBUG" -eq 1 ]; then
    printf 'debug: %s\n' "$*" >&2
  fi
}

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  if [ -n "$TMPDIR_WORK" ] && [ -d "$TMPDIR_WORK" ]; then
    rm -rf "$TMPDIR_WORK"
  fi
}

have_cmd() {
  command -v "$1" >/dev/null 2>&1
}

detect_os() {
  uname_s="${EASYP_UNAME_S:-$(uname -s)}"
  case "$uname_s" in
    Darwin*) printf 'darwin' ;;
    Linux*) printf 'linux' ;;
    MINGW* | MSYS* | CYGWIN*) printf 'windows' ;;
    *) die "unsupported operating system: ${uname_s}" ;;
  esac
}

detect_arch() {
  os_name="$1"
  uname_m="${EASYP_UNAME_M:-$(uname -m)}"
  case "$uname_m" in
    x86_64 | amd64) arch="amd64" ;;
    arm64 | aarch64) arch="arm64" ;;
    armv6*) arch="armv6" ;;
    armv7* | arm*) arch="armv7" ;;
    *) die "unsupported architecture: ${uname_m}" ;;
  esac

  case "${os_name}/${arch}" in
    darwin/amd64 | darwin/arm64 | linux/amd64 | linux/arm64 | linux/armv6 | linux/armv7 | windows/amd64 | windows/arm64)
      printf '%s' "$arch"
      ;;
    *)
      die "unsupported platform combination: ${os_name}/${arch}"
      ;;
  esac
}

http_download() {
  src_url="$1"
  dst_path="$2"
  debug "downloading ${src_url} -> ${dst_path}"
  if have_cmd curl; then
    curl -fsSL -o "$dst_path" "$src_url" || die "failed to download ${src_url}"
  elif have_cmd wget; then
    case "$src_url" in
      file://*)
        cp "${src_url#file://}" "$dst_path" || die "failed to read ${src_url}"
        ;;
      *)
        wget -q -O "$dst_path" "$src_url" || die "failed to download ${src_url}"
        ;;
    esac
  else
    die "neither curl nor wget is installed"
  fi
}

resolve_latest_tag() {
  latest_url="${BASE_URL}/latest"
  debug "resolving latest release tag via redirect: ${latest_url}"
  effective_url=""
  if have_cmd curl; then
    effective_url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$latest_url") || die "failed to resolve latest release from ${latest_url}"
  elif have_cmd wget; then
    effective_url=$(wget --max-redirect=10 -S -O /dev/null "$latest_url" 2>&1 | awk 'BEGIN{IGNORECASE=1} /^[[:space:]]*Location:/ {url=$2} END{sub(/\r$/, "", url); print url}')
    [ -n "$effective_url" ] || die "failed to resolve latest release from ${latest_url}"
  else
    die "neither curl nor wget is installed"
  fi

  effective_url="${effective_url%%\?*}"
  effective_url="${effective_url%/}"
  case "$effective_url" in
    */tag/*)
      printf '%s' "${effective_url##*/tag/}"
      ;;
    *)
      die "could not determine latest tag from redirect URL: ${effective_url}"
      ;;
  esac
}

sha256_file() {
  file_path="$1"
  if have_cmd sha256sum; then
    sha256sum "$file_path" | awk '{print tolower($1)}'
  elif have_cmd shasum; then
    shasum -a 256 "$file_path" | awk '{print tolower($1)}'
  elif have_cmd openssl; then
    openssl dgst -sha256 "$file_path" | awk '{print tolower($NF)}'
  else
    die "cannot verify checksum: install sha256sum, shasum, or openssl"
  fi
}

verify_checksum() {
  archive_path="$1"
  archive_name="$2"
  checksums_path="$3"

  expected=$(awk -v f="$archive_name" '
    {
      name = $2
      sub(/^\*/, "", name)
      sub(/^\.\//, "", name)
      if (name == f) {
        print tolower($1)
        exit
      }
    }
  ' "$checksums_path")

  [ -n "$expected" ] || die "checksum entry for ${archive_name} not found in checksums file"

  actual=$(sha256_file "$archive_path")
  debug "expected sha256: ${expected}"
  debug "actual   sha256: ${actual}"

  if [ "$actual" != "$expected" ]; then
    die "checksum mismatch for ${archive_name}: expected ${expected}, got ${actual}"
  fi
}

install_binary() {
  src_bin="$1"
  dst_dir="$2"
  bin_name="$3"

  if have_cmd install; then
    install -m 0755 "$src_bin" "${dst_dir}/${bin_name}"
  else
    cp "$src_bin" "${dst_dir}/${bin_name}"
    chmod 0755 "${dst_dir}/${bin_name}"
  fi
}

while getopts "b:dh" opt; do
  case "$opt" in
    b) BINDIR="$OPTARG" ;;
    d) DEBUG=1 ;;
    h)
      usage
      exit 0
      ;;
    *)
      usage >&2
      exit 2
      ;;
  esac
done
shift $((OPTIND - 1))

if [ $# -gt 1 ]; then
  usage >&2
  exit 2
fi
if [ $# -eq 1 ]; then
  RAW_VERSION="$1"
fi

if [ "$RAW_VERSION" = "latest" ]; then
  TAG=$(resolve_latest_tag)
else
  case "$RAW_VERSION" in
    v*) TAG="$RAW_VERSION" ;;
    *) TAG="v${RAW_VERSION}" ;;
  esac
fi

VERSION="${TAG#v}"
OS=$(detect_os)
ARCH=$(detect_arch "$OS")

if [ "$OS" = "windows" ]; then
  EXT="zip"
  EXE=".exe"
else
  EXT="tar.gz"
  EXE=""
fi

ASSET_STEM="easyp-${VERSION}-${OS}-${ARCH}"
ARCHIVE="${ASSET_STEM}.${EXT}"
CHECKSUMS="easyp-${VERSION}-checksums.txt"

if [ ! -d "$BINDIR" ]; then
  mkdir -p "$BINDIR" 2>/dev/null || die "cannot create ${BINDIR}; pass -b ~/.local/bin or re-run with sudo"
fi
if [ ! -w "$BINDIR" ]; then
  die "directory ${BINDIR} is not writable; pass -b ~/.local/bin or re-run with sudo"
fi

TMPDIR_WORK=$(mktemp -d)
trap cleanup EXIT INT TERM

ARCHIVE_PATH="${TMPDIR_WORK}/${ARCHIVE}"
CHECKSUMS_PATH="${TMPDIR_WORK}/${CHECKSUMS}"

log "Installing easyp ${TAG} (${OS}/${ARCH}) into ${BINDIR}..."
http_download "${BASE_URL}/download/${TAG}/${ARCHIVE}" "$ARCHIVE_PATH"
http_download "${BASE_URL}/download/${TAG}/${CHECKSUMS}" "$CHECKSUMS_PATH"
verify_checksum "$ARCHIVE_PATH" "$ARCHIVE" "$CHECKSUMS_PATH"

UNPACK_DIR="${TMPDIR_WORK}/unpack"
mkdir -p "$UNPACK_DIR"
if [ "$EXT" = "zip" ]; then
  have_cmd unzip || die "unzip is required to extract ${ARCHIVE}"
  unzip -q "$ARCHIVE_PATH" -d "$UNPACK_DIR"
else
  have_cmd tar || die "tar is required to extract ${ARCHIVE}"
  tar -xzf "$ARCHIVE_PATH" -C "$UNPACK_DIR"
fi

SRC_DIR="${UNPACK_DIR}/${ASSET_STEM}"
if [ ! -f "${SRC_DIR}/easyp${EXE}" ] && [ -f "${UNPACK_DIR}/easyp${EXE}" ]; then
  SRC_DIR="$UNPACK_DIR"
fi

[ -f "${SRC_DIR}/easyp${EXE}" ] || die "easyp${EXE} binary not found inside ${ARCHIVE}"

install_binary "${SRC_DIR}/easyp${EXE}" "$BINDIR" "easyp${EXE}"
INSTALLED="easyp${EXE}"

if [ -f "${SRC_DIR}/easyp-mcp${EXE}" ]; then
  install_binary "${SRC_DIR}/easyp-mcp${EXE}" "$BINDIR" "easyp-mcp${EXE}"
  INSTALLED="${INSTALLED}, easyp-mcp${EXE}"
fi

log "Installed ${INSTALLED} (${TAG}) to ${BINDIR}"

case ":${PATH}:" in
  *":${BINDIR}:"*) ;;
  *)
    log ""
    log "Add ${BINDIR} to your PATH to run easyp directly:"
    log "  export PATH=\"${BINDIR}:\$PATH\""
    ;;
esac
