#!/bin/sh
# Public CLI smoke test for fork PRs, which cannot check out easyp-test.
set -eu
work=$(mktemp -d)
trap 'rm -r "$work"' EXIT
export EASYPPATH="$work/cache" REMOTE_REPO="$work/remote"
mkdir -p "$REMOTE_REPO/google/type" "$work/project/proto" "$work/bin"
go build -o "$work/bin/easyp" ./cmd/easyp
cd "$REMOTE_REPO"
echo 'syntax = "proto3"; package google.type; message Date {}' > google/type/date.proto
echo 'syntax = "proto3"; package google.type; message Decimal {}' > google/type/decimal.proto
git init -q
git add .
git -c user.name=Test -c user.email=test@example.test commit -qm initial
commit=$(git rev-parse HEAD)

# One upstream connection, unlimited local Git cache operations.
cat > "$work/bin/serve-once" <<'SH'
#!/bin/sh
set -eu
echo request >> "$REMOTE_REPO.requests"
mkdir "$REMOTE_REPO.offline"
exec git upload-pack "$REMOTE_REPO"
SH
chmod +x "$work/bin/serve-once"
export PATH="$work/bin:$PATH" GIT_ALLOW_PROTOCOL=file:ext GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0=url.ext::serve-once.insteadOf
export GIT_CONFIG_VALUE_0=https://github.com/googleapis/googleapis
cd "$work/project"
printf 'module example.test/app\nroots proto\n' > protobuf.mod
cat > proto/app.proto <<'PROTO'
syntax = "proto3";
package app;
import "google/type/date.proto";
import "google/type/decimal.proto";
message Parcel {
  google.type.Date day = 1;
  google.type.Decimal price = 2;
}
PROTO
easyp get github.com/googleapis/googleapis
grep -Fx 'require github.com/googleapis/googleapis' protobuf.mod
grep -F "commit: $commit" protobuf.lock
easyp ls-files > files.json
jq -e '(.errors | length) == 0 and
  ([.files[] | select(.source == "dependency").import_path] | sort) ==
  ["google/type/date.proto", "google/type/decimal.proto"]' files.json
test "$(cat "$REMOTE_REPO.requests")" = request
