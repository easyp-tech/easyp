# EasyP

[![License](https://img.shields.io/github/license/easyp-tech/easyp?color=blue)](https://github.com/easyp-tech/easyp/blob/main/LICENSE)
[![Stable release](https://img.shields.io/github/v/release/easyp-tech/easyp)](https://github.com/easyp-tech/easyp/releases/latest)
[![CI](https://github.com/easyp-tech/easyp/actions/workflows/tests.yml/badge.svg)](https://github.com/easyp-tech/easyp/actions/workflows/tests.yml)

**Modern Protocol Buffers toolkit for streamlined development workflows**

The `easyp` CLI is a comprehensive tool for working with [Protocol Buffers](https://protobuf.dev). It provides:

- A **linter** that enforces good API design choices and structure
- A **breaking change detector** that ensures compatibility at the source code level
- A **generator** that invokes plugins based on configuration files
- A **package manager** with Git-based dependency management
- **Integration with remote plugins** for consistent, isolated execution

## Installation

The current release is **v1**. Projects still on v0 can preview and apply the
move with `easyp migrate` (see [Quick Start](#quick-start)).

### Homebrew

You can install `easyp` and `easyp-mcp` using [Homebrew](https://brew.sh) (macOS or Linux):

```sh
brew install easyp-tech/tap/easyp
```

### Install Script (Linux, macOS & CI/CD)

Install the latest release (`easyp` and `easyp-mcp`) into `~/.local/bin` with SHA-256 checksum verification:

```sh
curl -fsSL https://easyp.tech/install.sh | sh
```

Pin a specific release and destination directory in CI/CD:

```sh
curl -fsSL https://easyp.tech/install.sh | sh -s -- -b /usr/local/bin v1.2.0
```

### Docker

```sh
docker run --rm -v "$PWD:/workspace" -w /workspace ghcr.io/easyp-tech/easyp:latest --version
```

### Other methods

Release archives contain both `easyp` and `easyp-mcp`, with a checksums file in
the same [GitHub Release](https://github.com/easyp-tech/easyp/releases/latest).
See the [installation guide](https://easyp.tech/docs/introduction/install).

### Staying on v0

v0 remains available by its exact version, for example
`curl -fsSL https://easyp.tech/install.sh | sh -s -- v0.17.0` or
`ghcr.io/easyp-tech/easyp:v0.17.0`.

Go modules use the same `github.com/easyp-tech/easyp` path for v0 and v1; there is
no `/v1` suffix, and `/v2` is required starting with v2. Code that imports EasyP
as a library and is not ready for the v1 API must pin v0: `go get -u` selects v1.
Go also selects one version per module path for a build, so another dependency
requiring v1 raises the selected version through
[minimal version selection](https://go.dev/ref/mod#minimal-version-selection).

### Prereleases

Prerelease builds are published as `v1.X.Y-nightly.YYYYMMDD.N` tags on
[GitHub Releases](https://github.com/easyp-tech/easyp/releases) and as
<code>ghcr.io/easyp-tech/easyp:&lt;nightly-tag&gt;</code> and the floating
<code>ghcr.io/easyp-tech/easyp:nightly</code> tag. Pin the exact tag for
reproducible builds. Nightlies never update Homebrew, GitHub Latest or the
Docker <code>latest</code> tag.

## Quick Start

For an existing v0 project, run `easyp migrate` to preview its migration and
`easyp migrate --write` to apply the plan.

```sh
easyp --version

# Initialize a new project
mkdir my-proto-project && cd my-proto-project
easyp init --module github.com/acme/my-proto-project

# Add your .proto files to the project
mkdir api
# ... add your .proto files to api/ ...

# Compile and verify proto files (or export a FileDescriptorSet with -o api.pb)
easyp build

# Download dependencies and generate code
easyp mod tidy
easyp mod download
easyp generate

# Lint your proto files
easyp lint

# Check for breaking changes
easyp breaking --against main
```

## Usage

EasyP's help interface provides summaries for commands and flags:

```sh
easyp --help
```

For comprehensive usage information, consult EasyP's [documentation](https://easyp.tech), especially these guides:

* [What is EasyP?](https://easyp.tech/docs/introduction/what-is) - Overview and key concepts
* [`easyp lint`](https://easyp.tech/docs/cli/linter) - Code linting and validation
* [`easyp breaking`](https://easyp.tech/docs/cli/breaking-changes) - Breaking change detection
* [`easyp mod`](https://easyp.tech/docs/cli/package-manager) - Package management
* [`easyp generate`](https://easyp.tech/docs/cli/generator) - Code generation
* [`easyp build`](https://easyp.tech/docs/cli/build) - Compile proto modules and optionally export a deterministic `FileDescriptorSet` (`binpb`, `json`, `txtpb`, optional `gzip`, or stdout `-`) without requiring `easyp.gen.yaml`
* [`easyp lsp`](https://easyp.tech/docs/cli/lsp) - Run the Protocol Buffers language server over stdio (diagnostics, navigation, completion, formatting, and code actions)
* `easyp validate-config` - Validate `easyp.yaml`, `easyp.gen.yaml`, `protobuf.mod`, and `protobuf.lock` (JSON or text output)
* Global flag: `--format, -f` / env `EASYP_FORMAT` (`text` or `json`) for commands that support formatted output

## Key Features

- **🔍 Comprehensive Linting** - Built-in support for buf's linting rules with customizable configurations
- **📦 Smart Package Manager** - Git-based dependency management with lock file support
- **⚡ Code Generation** - Multi-language generation with local and remote plugin support
- **🔄 Breaking Change Detection** - Automated API compatibility verification against Git branches
- **🌐 Remote Plugin Support** - Execute plugins via centralized EasyP API service
- **🎯 Developer Experience** - Auto-completion, intuitive commands, and clear error messages

## Why choose EasyP over buf.build?

While buf.build provides excellent protobuf tooling, EasyP offers several key advantages:

| Feature | EasyP | buf.build |
|---------|--------|-----------|
| **Dependencies** | Any Git repository | Buf Schema Registry (BSR) required |
| **Vendor Lock-in** | None | Tied to BSR for full features |
| **Plugin Execution** | Local + Remote plugins | local + BSR |
| **Enterprise** | Works with existing Git infrastructure | Requires BSR setup |

**Key Benefits:**
- **No infrastructure changes**: Use your existing Git repositories for proto dependencies
- **Enhanced flexibility**: Execute plugins both locally and remotely for consistent results
- **Separated configuration**: `protobuf.mod`, `easyp.gen.yaml`, and `easyp.yaml` each own one part of the workflow
- **Buf dependency roots**: Git dependencies using Buf v1 or v2 configuration can supply import roots

## Our goals for Protobuf

EasyP's goal is to make Protocol Buffers development more accessible and reliable by providing a **unified toolkit** that eliminates the complexity of traditional protobuf workflows. We've built on the proven foundation of Protocol Buffers and buf's excellent design principles to create a modern development experience.

While Protocol Buffers offer significant technical advantages over REST/JSON, actually _using_ them has traditionally been more challenging than necessary. EasyP aims to change that by consolidating the entire protobuf workflow into a single, intuitive tool with Git-native dependency management and both local and remote plugin execution.

## Configuration

EasyP v1 uses `protobuf.mod` for module identity, source roots, and dependencies. `easyp.gen.yaml` selects modules and plugins; `easyp.yaml` configures lint and breaking checks. Run `easyp get <module>[@version|@tag|@commit] ...` from the module directory to add one or more direct requirements atomically and record transitive dependencies as `// indirect`. Named Git tags are resolved to full commits before the requirement is written. The command writes pinned commits and content hashes to `protobuf.lock`; `easyp mod tidy` resolves requirements already in the manifest.

Git dependencies using Buf can resolve known BSR dependencies through fixed Git snapshots, including the Googleapis dependency of grpc-gateway and grpc-federation. The lock retains the original BSR reference, commit and digest with `resolution: compatibility_snapshot`; the CLI explicitly reports that BSR revision equivalence and digest verification are not guaranteed. Frozen commands reuse the recorded bindings. Unknown BSR modules without a mapping emit a warning and are recorded with `resolution: unresolved` (and no `git` target); if any consumer-reachable import requires a file from an unresolved BSR module and no explicit Git `require` supplies it, import validation fails and lists the skipped BSR modules. See [supported mappings and resolver boundaries](.spec/config/dependency.md#bsr-compatibility-snapshots).

The [`easyp_config_describe` MCP tool](mcp/easypconfig/README.md) describes the editable v1 YAML files and uses the same JSON Schemas as the CLI.

In `easyp.yaml` and `easyp.gen.yaml`, EasyP expands environment variables before parsing and validation. Use `${NAME}`, `${NAME:-default}` for a fallback, or `$${NAME}` to keep a literal `${NAME}`. An unset variable without a fallback expands to an empty string. Substitutions inside YAML comments are ignored. `protobuf.mod` and `protobuf.lock` do not expand environment variables.

```text
# protobuf.mod
module github.com/acme/contracts
roots proto
require github.com/acme/weather v1.2.0
```

```yaml
# easyp.gen.yaml
version: v1
inputs:
  modules: [github.com/acme/contracts]
plugins:
  - name: go
    out: ./gen/go
    opts:
      paths: source_relative
```

A plugin can select one source: `name` for a local or bundled plugin, `path` for an explicit binary, `command` for an executable and its arguments, or `remote` with a pinned `version`. Relative binary paths and commands run from the directory where `easyp generate` starts.

Keep generation profiles such as `private.easyp.gen.yaml` and
`public.easyp.gen.yaml` alongside the module and select one explicitly:

```sh
easyp generate --config private.easyp.gen.yaml
easyp generate --config public.easyp.gen.yaml
```

`--config` accepts a working-directory-relative or absolute file path within
the workspace and cannot be combined with `--project` or `--all`. Plugin output
paths stay relative to the selected file's directory; module selectors keep
their existing module/workspace coordinates. Without the flag, discovery still
uses `easyp.gen.yaml`.

`--config` is a command flag, not a global one. `lint` and `breaking` select a
policy file with it, `generate` selects a generation file, and `validate-config`
selects a file or directory to validate. Profiles named `*.easyp.yaml` are
policy files and `*.easyp.gen.yaml` are generation files; passing a file of the
other kind fails instead of being parsed as the wrong format.

```yaml
# easyp.yaml
version: v1
linters:
  default: STANDARD
breaking:
  baseline: main
```

## Configuration validation

`easyp validate-config` recursively validates every `easyp.yaml`, `easyp.gen.yaml`, `protobuf.mod`, and `protobuf.lock` under the current directory, plus named profiles matching `*.easyp.yaml` and `*.easyp.gen.yaml`. Use `--config` to validate one file or all matching files under a selected directory. Errors include the file path and, for YAML structure errors, the line and column. The command exits with a non-zero status when errors are found.

```sh
# Validate all EasyP configuration and module files below the current directory
easyp validate-config

# Validate one generator file with text output
easyp --format text validate-config --config easyp.gen.yaml

# Validate every matching file below a directory
easyp validate-config --config ./services
```

## Migrating from v0

Run `easyp migrate` in a terminal for the interactive migration wizard, or preview non-interactively before writing files:

```sh
easyp migrate --module github.com/acme/contracts
easyp migrate --module github.com/acme/contracts --write
```

See the [EasyP v1.0 release notes](V1_RELEASE_NOTES.md) for the full v1 contract and migration details.

## Community

For help and discussion around EasyP and Protocol Buffers best practices:

- **📖 [Documentation](https://easyp.tech)** - Comprehensive guides and API reference
- **💬 [Telegram Chat](https://t.me/easyptech)** - Community discussion and support
- **🐛 [GitHub Issues](https://github.com/easyp-tech/easyp/issues)** - Bug reports and feature requests
- **✉️ [Contact](mailto:support@easyp.tech)** - Direct contact for enterprise support

## Next steps

Once you've installed `easyp`, we recommend completing the [Quick Start tutorial](https://easyp.tech/docs/introduction/quickstart), which provides a hands-on overview of the core functionality. The tutorial takes about 10 minutes to complete.

After completing the tutorial, check out the [documentation](https://easyp.tech) for your specific areas of interest.

## License

EasyP is released under the [Apache License 2.0](LICENSE).

---

*Built with ❤️ for the Protocol Buffers community*
