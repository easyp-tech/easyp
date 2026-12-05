# EasyP Installation Guide

## Which version?

| Channel | Installs | Notes |
|---|---|---|
| `curl -fsSL https://easyp.tech/install.sh \| sh` | **v0.17.0** until `v1.0.0` GA (then **v1**) | SHA-256 verified; installs `easyp` (and `easyp-mcp` on v1) into `~/.local/bin`; supports `-b <dir> <tag>` for CI and pinned nightlies |
| `brew install easyp-tech/tap/easyp` | **v0.17.0** until `v1.0.0` GA (then **v1**) | Installs `easyp` (and `easyp-mcp` once `v1.0.0` is tagged) |
| `go install github.com/easyp-tech/easyp/cmd/easyp@latest` | **v0.17.0** until `v1.0.0` GA (then **v1**) | `@latest` skips prerelease tags |
| `ghcr.io/easyp-tech/easyp:latest` | **v0** until `v1.0.0` GA (then **v1**) | Nightlies never move Docker `latest` |
| `go install github.com/easyp-tech/easyp/cmd/easyp@main` | **v1 (`main`)** | Full v1.0 contract (command-local `--config`, 44 lint rules, `0/1/2/130` exit codes) before `v1.0.0` is tagged |
| `v1.0.0-nightly.YYYYMMDD.N` tags | **v1 (nightly)** | Explicit opt-in: install script (`sh -s -- <tag>`), release archive, Docker tag, or Go install |

Check `easyp --version` and `gh release list -R easyp-tech/easyp --limit 10` before picking a channel. Until the stable `v1.0.0` tag is published, `install.sh` (without a tag), `brew`, `@latest`, and `:latest` still point to v0.17.0; once `v1.0.0` is published, all four select v1 directly. A v1 binary refuses v0 configuration, and v0 cannot read v1 files.

List published releases and nightlies:

```bash
gh release list -R easyp-tech/easyp --limit 10      # or https://github.com/easyp-tech/easyp/releases
```

## v1 (pre-GA `@main` / nightly, or `v1.0.0` once tagged)

### Install script (Linux, macOS & CI/CD)

Downloads the release archive, verifies SHA-256 against `easyp-<ver>-checksums.txt`, and installs `easyp` and `easyp-mcp` without needing Go or `protoc`:

```bash
# Latest stable release into ~/.local/bin (v1 once v1.0.0 is tagged):
curl -fsSL https://easyp.tech/install.sh | sh

# Pin a specific tag and isolated directory (CI or pre-GA nightly):
curl -fsSL https://easyp.tech/install.sh | sh -s -- -b "$HOME/.local/share/easyp-v1/bin" v1.0.0-nightly.20261014.1
```

### Go install (Go 1.26.6+)

Install into a separate directory while keeping v0 available side by side:

```bash
EASYP_VERSION=main   # or v1.0.0 once tagged, or a nightly such as v1.0.0-nightly.20261014.1
EASYP_V1_BIN="$HOME/.local/share/easyp-v1/bin"
mkdir -p "$EASYP_V1_BIN"
GOBIN="$EASYP_V1_BIN" go install "github.com/easyp-tech/easyp/cmd/easyp@$EASYP_VERSION"
GOBIN="$EASYP_V1_BIN" go install "github.com/easyp-tech/easyp/cmd/easyp-mcp@$EASYP_VERSION"   # optional MCP server
"$EASYP_V1_BIN/easyp" --version
```

Put `$EASYP_V1_BIN` first in `PATH` for v1 projects, or call the binary by full path.

### Release archive

Archives are named `easyp-<version-without-v>-<os>-<arch>.tar.gz` (`.zip` on Windows) and contain `easyp` and `easyp-mcp`, plus a `checksums.txt`:

```bash
V=1.0.0-nightly.20261014.1   # or 1.0.0 once GA
gh release download "v$V" -R easyp-tech/easyp -p "easyp-$V-linux-amd64.tar.gz" -p "easyp-$V-checksums.txt"
sha256sum -c --ignore-missing "easyp-$V-checksums.txt"
tar xzf "easyp-$V-linux-amd64.tar.gz"
sudo install "easyp-$V-linux-amd64/easyp" /usr/local/bin/easyp
```

Platforms: `darwin-amd64`, `darwin-arm64`, `linux-amd64`, `linux-arm64`, `linux-armv6`, `linux-armv7`, `windows-amd64`, `windows-arm64`.

### Docker

```bash
docker run --rm -v "$PWD:/workspace" -w /workspace \
  ghcr.io/easyp-tech/easyp:v1.0.0-nightly.20261014.1 lint
```

Once `v1.0.0` is published, use `ghcr.io/easyp-tech/easyp:v1.0.0` (or `:latest`). Nightlies publish only exact tags.

### From source

```bash
git clone https://github.com/easyp-tech/easyp && cd easyp
go build -o easyp ./cmd/easyp
```

## v0 (stable, legacy configuration)

Use these only for projects that have not migrated yet, or to record a baseline before migrating:

```bash
brew install easyp-tech/tap/easyp
go install github.com/easyp-tech/easyp/cmd/easyp@v0.17.0
go run github.com/easyp-tech/easyp/cmd/easyp@v0.17.0 --version     # one-off, nothing installed
docker run --rm -v "$PWD:/workspace" -w /workspace ghcr.io/easyp-tech/easyp:v0.17.0 lint
```

## Verify

```bash
easyp --version          # v1.0.0-nightly.… or v0.x
easyp --help             # v1 lists: get, migrate, mod tidy
```

## Shell completions

```bash
easyp completion bash > "$(brew --prefix)/etc/bash_completion.d/easyp"
easyp completion zsh  > "${fpath[1]}/_easyp"
```

## Official documentation

[easyp.tech/docs](https://easyp.tech/docs) and the [EasyP README](https://github.com/easyp-tech/easyp#installation).
