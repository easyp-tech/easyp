#!/bin/sh
# Offline regression test for scripts/install.sh.
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
INSTALL_SH="${SCRIPT_DIR}/install.sh"

sh -n "$INSTALL_SH"

TMPDIR_TEST=$(mktemp -d)
SERVER_PID=""
cleanup() {
  if [ -n "$SERVER_PID" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMPDIR_TEST"
}
trap cleanup EXIT INT TERM

uname_s=$(uname -s)
case "$uname_s" in
  Darwin*) OS="darwin" ;;
  Linux*) OS="linux" ;;
  *)
    printf 'skipping check-install.sh on unsupported test host: %s\n' "$uname_s" >&2
    exit 0
    ;;
esac

uname_m=$(uname -m)
case "$uname_m" in
  x86_64 | amd64) ARCH="amd64" ;;
  arm64 | aarch64) ARCH="arm64" ;;
  armv6*) ARCH="armv6" ;;
  armv7* | arm*) ARCH="armv7" ;;
  *)
    printf 'skipping check-install.sh on unsupported arch: %s\n' "$uname_m" >&2
    exit 0
    ;;
esac

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

VERSION="1.0.0"
TAG="v${VERSION}"
STEM="easyp-${VERSION}-${OS}-${ARCH}"
ARCHIVE="${STEM}.tar.gz"
CHECKSUMS="easyp-${VERSION}-checksums.txt"

REL_ROOT="${TMPDIR_TEST}/releases"
DL_DIR="${REL_ROOT}/download/${TAG}"
STAGE_DIR="${TMPDIR_TEST}/stage/${STEM}"
mkdir -p "$DL_DIR" "$STAGE_DIR"

cat > "${STAGE_DIR}/easyp" <<'EOF'
#!/bin/sh
printf 'easyp version v1.0.0-test\n'
EOF
cat > "${STAGE_DIR}/easyp-mcp" <<'EOF'
#!/bin/sh
printf 'easyp-mcp version v1.0.0-test\n'
EOF
chmod 0755 "${STAGE_DIR}/easyp" "${STAGE_DIR}/easyp-mcp"

tar -czf "${DL_DIR}/${ARCHIVE}" -C "${TMPDIR_TEST}/stage" "$STEM"
HASH=$(sha256_of "${DL_DIR}/${ARCHIVE}")
printf '%s  %s\n' "$HASH" "$ARCHIVE" > "${DL_DIR}/${CHECKSUMS}"

# 1. Explicit v-prefixed version installs both easyp and easyp-mcp.
OUT1="${TMPDIR_TEST}/out1"
EASYP_RELEASE_BASE_URL="file://${REL_ROOT}" sh "$INSTALL_SH" -b "$OUT1" "$TAG"
[ -x "${OUT1}/easyp" ]
[ -x "${OUT1}/easyp-mcp" ]
[ "$("${OUT1}/easyp" --version)" = "easyp version v1.0.0-test" ]
[ "$("${OUT1}/easyp-mcp" --version)" = "easyp-mcp version v1.0.0-test" ]

# 2. Version without leading v is accepted.
OUT2="${TMPDIR_TEST}/out2"
EASYP_RELEASE_BASE_URL="file://${REL_ROOT}" sh "$INSTALL_SH" -b "$OUT2" "$VERSION"
[ -x "${OUT2}/easyp" ]

# 3. Redirect resolution for default "latest" works without GitHub API.
if command -v python3 >/dev/null 2>&1; then
  PORT_FILE="${TMPDIR_TEST}/port"
  python3 - "$REL_ROOT" "$TAG" "$PORT_FILE" <<'PY' &
import functools, http.server, socketserver, sys

root, tag, port_file = sys.argv[1], sys.argv[2], sys.argv[3]

class Handler(http.server.SimpleHTTPRequestHandler):
    def do_HEAD(self):
        if self.path == "/latest":
            self.send_response(302)
            self.send_header("Location", f"/tag/{tag}")
            self.end_headers()
            return
        if self.path == f"/tag/{tag}":
            self.send_response(200)
            self.end_headers()
            return
        super().do_HEAD()

    def do_GET(self):
        if self.path == "/latest":
            self.send_response(302)
            self.send_header("Location", f"/tag/{tag}")
            self.end_headers()
            return
        if self.path == f"/tag/{tag}":
            self.send_response(200)
            self.end_headers()
            return
        super().do_GET()

    def log_message(self, format, *args):
        pass

class NoReverseDNSServer(http.server.ThreadingHTTPServer):
    # HTTPServer.server_bind resolves the bind address with socket.getfqdn,
    # a reverse DNS lookup that can take tens of seconds on some CI hosts
    # (seen on GitHub's macos-15-intel runners). The test never uses the name.
    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = self.server_address[:2]

handler = functools.partial(Handler, directory=root)
server = NoReverseDNSServer(("127.0.0.1", 0), handler)
with open(port_file, "w") as f:
    f.write(str(server.server_address[1]))
server.serve_forever()
PY
  SERVER_PID=$!
  i=0
  while [ ! -s "$PORT_FILE" ] && [ "$i" -lt 50 ]; do
    sleep 0.1
    i=$((i + 1))
  done
  PORT=$(cat "$PORT_FILE")
  OUT_LATEST="${TMPDIR_TEST}/out-latest"
  EASYP_RELEASE_BASE_URL="http://127.0.0.1:${PORT}" sh "$INSTALL_SH" -b "$OUT_LATEST"
  [ -x "${OUT_LATEST}/easyp" ]
  [ -x "${OUT_LATEST}/easyp-mcp" ]
fi

# 4. Tampered checksum MUST fail closed and leave target dir empty.
printf '0000000000000000000000000000000000000000000000000000000000000000  %s\n' "$ARCHIVE" > "${DL_DIR}/${CHECKSUMS}"
OUT_BAD="${TMPDIR_TEST}/out-bad"
if EASYP_RELEASE_BASE_URL="file://${REL_ROOT}" sh "$INSTALL_SH" -b "$OUT_BAD" "$TAG" 2>/dev/null; then
  printf 'expected tampered checksum to fail\n' >&2
  exit 1
fi
[ ! -e "${OUT_BAD}/easyp" ]

printf 'check-install.sh: PASS\n'
