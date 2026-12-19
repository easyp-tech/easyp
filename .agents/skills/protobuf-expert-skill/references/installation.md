# EasyP Installation Guide

## Which version?

| Channel | Installs | Notes |
|---|---|---|
| `curl -fsSL https://easyp.tech/install.sh \| sh` | **v1 (latest stable)** | SHA-256 verified; installs `easyp` and `easyp-mcp` into `~/.local/bin`; supports `-b <dir> <tag>` for CI and pinned releases |
| `brew install easyp-tech/tap/easyp` | **v1 (latest stable)** | Installs `easyp` and `easyp-mcp` |
| `ghcr.io/easyp-tech/easyp:latest` | **v1 (latest stable)** | Pin a specific tag such as `:v1.2.0` in CI |
| `v0.17.0` tag | **v0 (legacy)** | Explicit opt-in for unmigrated v0 repositories |

Check `easyp --version` and `gh release list -R easyp-tech/easyp --limit 10` before picking a channel. Stable v1 (`v1.2.0+`) is live across `install.sh`, Homebrew, Docker `:latest`, and `go install …@latest`. A v1 binary refuses v0 configuration, and v0 cannot read v1 files.

List published releases:

```bash
gh release list -R easyp-tech/easyp --limit 10      # or https://github.com/easyp-tech/easyp/releases
```

## v1 (stable)

### Install script (Linux, macOS & CI/CD)

Downloads the release archive, verifies SHA-256 against `easyp-<ver>-checksums.txt`, and installs `easyp` and `easyp-mcp` without needing Go or `protoc`:

```bash
# Latest stable v1 release into ~/.local/bin:
curl -fsSL https://easyp.tech/install.sh | sh

# Pin a specific release tag and directory (for CI):
curl -fsSL https://easyp.tech/install.sh | sh -s -- -b "$HOME/.local/bin" v1.2.0
```

### Release archive

Archives are named `easyp-<version-without-v>-<os>-<arch>.tar.gz` (`.zip` on Windows) and contain `easyp` and `easyp-mcp`, plus a `checksums.txt`:

```bash
V=1.2.0
gh release download "v$V" -R easyp-tech/easyp -p "easyp-$V-linux-amd64.tar.gz" -p "easyp-$V-checksums.txt"
sha256sum -c --ignore-missing "easyp-$V-checksums.txt"
tar xzf "easyp-$V-linux-amd64.tar.gz"
sudo install "easyp-$V-linux-amd64/easyp" /usr/local/bin/easyp
```

Platforms: `darwin-amd64`, `darwin-arm64`, `linux-amd64`, `linux-arm64`, `linux-armv6`, `linux-armv7`, `windows-amd64`, `windows-arm64`.

### Docker

```bash
docker run --rm -v "$PWD:/workspace" -w /workspace \
  ghcr.io/easyp-tech/easyp:v1.2.0 lint
```

Use a pinned tag such as `ghcr.io/easyp-tech/easyp:v1.2.0` in CI (or `:latest` for local use).

### From source

```bash
git clone https://github.com/easyp-tech/easyp && cd easyp
go build -o easyp ./cmd/easyp
```

## v0 (stable, legacy configuration)

Use these only for projects that have not migrated yet, or to record a baseline before migrating:

```bash
curl -fsSL https://easyp.tech/install.sh | sh -s -- -b "$HOME/.local/bin" v0.17.0
docker run --rm -v "$PWD:/workspace" -w /workspace ghcr.io/easyp-tech/easyp:v0.17.0 lint
```

## Verify

```bash
easyp --version          # v1.2.0+ or v0.x
easyp --help             # v1 lists: build, get, lsp, migrate, mod tidy
```

## Shell completions

```bash
easyp completion bash > "$(brew --prefix)/etc/bash_completion.d/easyp"
easyp completion zsh  > "${fpath[1]}/_easyp"
```

## Official documentation

[easyp.tech/docs](https://easyp.tech/docs) and the [EasyP README](https://github.com/easyp-tech/easyp#installation).
