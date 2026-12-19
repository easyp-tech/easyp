# EasyP v1 CI/CD Integration

Principles for v1 pipelines:

- **Pin the exact EasyP version.** Pin a stable v1 release tag such as `v1.2.0` for reproducible CI (`latest` resolves to the latest stable v1 release).
- **Use `--frozen`.** It is never enabled automatically, not even when `CI=true`. With it, CI uses the committed `protobuf.mod` + `protobuf.lock` exactly and fails if they are stale, instead of re-resolving.
- **Commit `protobuf.mod` and `protobuf.lock`.** A module without dependencies needs an empty lock (`modules: []`).
- **Breaking needs history.** Use `fetch-depth: 0`.
- **Cache `~/.easyp/v1`**, keyed on `protobuf.lock`.
- **Private remote plugin registries:** pass `EASYP_TOKEN` from CI secrets (sent as `authorization: Bearer <token>` over TLS or loopback only; refused on plaintext non-loopback `http://`; mTLS unsupported) and optionally `EASYP_REMOTE_TIMEOUT` (default `120s` for `GenerateCode`, `30s` for `Plugins` lookup).

```bash
# the canonical v1 CI sequence
easyp --frozen mod download
easyp --frozen lint
easyp --frozen build                                 # optional compile / descriptor check
easyp --frozen breaking --against origin/main
easyp --frozen generate && git diff --exit-code      # generated code is up to date
```

## GitHub Actions — official actions

[easyp-tech/actions](https://github.com/easyp-tech/actions) install and cache SHA-256-verified native EasyP binaries across Linux, macOS, and Windows runners (`easyp-tech/actions@v1` or `setup`, plus `validate-config`, `lint`, `breaking`, `generate`). Once `setup` runs, subsequent actions in the same job reuse the installed binary automatically; `--frozen` defaults to `auto` (enabled whenever `protobuf.lock` exists) and `mod download` is skipped cleanly when a v1 repository has no `protobuf.mod`.

**Pin `version` explicitly** (e.g. `v1.2.0`) for reproducible pipelines, or omit it to use `latest`.

```yaml
name: easyp
on:
  push:
    branches: [main]
  pull_request:

permissions:
  contents: read

env:
  EASYP_VERSION: v1.2.0

jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0

      - uses: easyp-tech/actions/setup@v1
        with:
          version: ${{ env.EASYP_VERSION }}

      - uses: easyp-tech/actions/validate-config@v1

      - uses: easyp-tech/actions/lint@v1
        with:
          directory: proto

      - if: github.event_name == 'pull_request'
        uses: easyp-tech/actions/breaking@v1
        with:
          directory: proto
          against: origin/${{ github.base_ref }}

      - uses: easyp-tech/actions/generate@v1
        with:
          check-path: gen
```

## GitHub Actions — direct CLI via `install.sh` (no Go required)

```yaml
name: proto
on: [push, pull_request]

env:
  EASYP_VERSION: v1.2.0

jobs:
  proto:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/cache@v4
        with:
          path: ~/.easyp/v1
          key: easyp-${{ env.EASYP_VERSION }}-${{ hashFiles('**/protobuf.lock') }}
      - name: Install EasyP
        run: curl -fsSL https://easyp.tech/install.sh | sudo sh -s -- -b /usr/local/bin "${EASYP_VERSION}"
      - run: easyp validate-config --format text
      - run: easyp mod download --frozen
      - run: easyp lint --frozen
      - name: Breaking
        if: github.event_name == 'pull_request'
        run: easyp breaking --frozen --against "origin/${{ github.base_ref }}"
      - name: Generated code is up to date
        run: |
          easyp generate --frozen        # add --all for multi-project repos
          git diff --exit-code
```

Local plugins (`name: go`, `name: go-grpc`) must be on `PATH` in the job. Install them with pinned versions (`go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11`), or use `remote:` plugins.

## GitLab CI

Include the reusable EasyP v1 template from any GitLab CE/EE or GitLab.com instance (or mirror `easyp-tech/actions` for GitLab 16+ CI/CD Components in `templates/`):

```yaml
include:
  - remote: 'https://easyp.tech/ci/gitlab.yml'

variables:
  EASYP_VERSION: "v1.2.0"
  EASYP_PROTO_PATH: "proto"
  EASYP_GEN_CHECK_PATH: "gen"

stages: [validate]

proto:validate-config:
  stage: validate
  extends: .easyp:validate-config

proto:lint:
  stage: validate
  extends: .easyp:lint

proto:breaking:
  stage: validate
  extends: .easyp:breaking
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"

proto:generate:
  stage: validate
  extends: .easyp:generate
```

Or inline explicit jobs without remote includes (the official image installs `easyp` on `PATH` at `/usr/local/bin/easyp`):

```yaml
variables:
  EASYP_IMAGE: ghcr.io/easyp-tech/easyp:v1.2.0
  EASYPPATH: $CI_PROJECT_DIR/.easyp

.easyp:
  image:
    name: $EASYP_IMAGE
    entrypoint: [""]
  cache:
    key:
      files: [protobuf.lock]
    paths: [.easyp/v1]
  before_script:
    - '[ -f protobuf.mod ] && easyp mod download --frozen || true'

proto-lint:
  extends: .easyp
  script:
    - easyp lint --frozen

proto-breaking:
  extends: .easyp
  variables:
    GIT_DEPTH: 0
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  script:
    - git fetch origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    - easyp breaking --frozen --against "refs/remotes/origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
```

## Makefile / Taskfile

```makefile
EASYP ?= easyp

.PHONY: proto-deps proto-lint proto-breaking proto-gen proto-check
proto-deps:      ; $(EASYP) mod tidy                      # after editing protobuf.mod
proto-lint:      ; $(EASYP) lint
proto-breaking:  ; $(EASYP) breaking --against origin/main
proto-gen:       ; $(EASYP) generate
proto-check:     ; $(EASYP) --frozen lint && $(EASYP) --frozen generate && git diff --exit-code
```

```yaml
# Taskfile.yml
version: '3'
tasks:
  proto:lint:     { cmds: [easyp lint] }
  proto:breaking: { cmds: [easyp breaking --against origin/main] }
  proto:gen:      { cmds: [easyp generate] }
  proto:check:
    cmds:
      - easyp --frozen lint
      - easyp --frozen generate
      - git diff --exit-code
```

## Pre-commit hook

```sh
#!/bin/sh
# .git/hooks/pre-commit — lint when protos or EasyP files are staged
if git diff --cached --name-only | grep -qE '\.proto$|(^|/)(easyp(\.gen)?\.yaml|protobuf\.(mod|lock))$'; then
  easyp lint || exit 1
fi
```

## Docker (any CI)

```bash
docker run --rm -v "$PWD:/workspace" -w /workspace \
  -e EASYPPATH=/workspace/.easyp \
  ghcr.io/easyp-tech/easyp:v1.2.0 --frozen lint
```

## Migrating a v0 pipeline

| v0 | v1 |
|---|---|
| `version: v0.x` / image `:v0.x` | a pinned v1 tag such as `v1.2.0` |
| `easyp mod download` | `easyp --frozen mod download` |
| `easyp generate -p proto -r .` | `easyp --frozen generate` (`--project` / `--all`) |
| cache path `~/.easyp`, key `easyp.lock` | path `~/.easyp/v1`, key `protobuf.lock` |
| `breaking --against` required | optional when `breaking.baseline` is set |

Full procedure: [migration-v0-to-v1.md](./migration-v0-to-v1.md#step-9--ci-scripts-and-cleanup).
