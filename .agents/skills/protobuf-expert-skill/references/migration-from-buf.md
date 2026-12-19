# Migration from buf to EasyP v1

The EasyP v1 layout is close to buf's:

| buf | EasyP v1 |
|---|---|
| module identity in `buf.yaml` | `protobuf.mod` (`module`, `roots`, `require`) |
| `buf.lock` | `protobuf.lock` |
| `buf.yaml` lint/breaking | `easyp.yaml` (`linters`, `breaking`) |
| `buf.gen.yaml` | `easyp.gen.yaml` |

The main differences:
- Dependencies are **Git repositories**, not BSR modules.
- `easyp init` refuses to run next to `buf.yaml`, so the conversion is manual.

Coming from EasyP v0 instead? Use [migration-v0-to-v1.md](./migration-v0-to-v1.md).

## Command mapping

| buf | EasyP v1 | Notes |
|---|---|---|
| `buf lint` | `easyp lint` | Same rule names |
| `buf breaking --against …` | `easyp breaking --against <git-ref>` | Profiles FILE / PACKAGE / WIRE_JSON / WIRE |
| `buf generate` | `easyp generate` | `name` / `path` / `command` / `remote` plugins |
| `buf dep update` / `buf mod update` | `easyp mod update` | Git tags/commits |
| `buf dep prune` / tidy | `easyp mod tidy` | |
| add a dep | `easyp get github.com/org/repo[@v1.2.3]` | |
| `buf config init` / `buf mod init` | `easyp init --module …` | Remove `buf.yaml` first |
| `buf build -o x.binpb` | `easyp build -o x.binpb` | Supports `binpb`, `json`, `txtpb`, `--compression gzip`, `-o -`, `--exclude-imports`, `--exclude-source-info`, `--frozen` |
| `buf format` | `easyp lsp` (`textDocument/formatting`) | Built-in lossless 2-space `.proto` formatter in LSP (no standalone CLI formatter yet) |
| `buf push`, `buf registry` | — | No registry (Git is the registry) |

## Step by step

1. **Pick the module identity.** Usually the Git path (`github.com/acme/contracts`, plus a subdirectory for nested modules). Confirm it with the user.
2. **Move buf files aside:** `git mv buf.yaml buf.yaml.old`, the same for `buf.gen.yaml` and `buf.lock`. Then run `easyp init --module github.com/acme/contracts`.
3. **`protobuf.mod`.** Copy the module roots: buf v2 `modules[].path`, or the v1 workspace `directories`. Then convert dependencies (table below), list them all in `require ( … )`, and run `easyp mod tidy`.
4. **`easyp.yaml`.** Convert lint and breaking (below).
5. **`easyp.gen.yaml`.** Convert plugins (below).
6. **Verify.** Run `easyp validate-config`, `easyp lint`, then `easyp generate`, and diff the generated code against the buf output. Run `easyp breaking --against main`.
7. **Update CI.** See [ci-cd-integration.md](./ci-cd-integration.md). Then delete the `*.old` buf files.

## Dependencies: BSR → Git

| buf.yaml `deps` | `protobuf.mod` |
|---|---|
| `buf.build/googleapis/googleapis` | `require github.com/googleapis/googleapis` |
| `buf.build/grpc-ecosystem/grpc-gateway` | `require github.com/grpc-ecosystem/grpc-gateway v2.26.0` (unsuffixed `v2+` is valid as written; `+incompatible` is optional and cannot bypass a native `protobuf.mod`) |
| `buf.build/bufbuild/protovalidate` | `require github.com/bufbuild/protovalidate` |
| `buf.build/envoyproxy/protoc-gen-validate` | `require github.com/envoyproxy/protoc-gen-validate` |
| `buf.build/mercari/grpc-federation` | `require github.com/mercari/grpc-federation` |
| `buf.build/temporalio/nexus-annotations` | `require github.com/nexus-rpc/nexus-proto-annotations` |
| Other BSR modules | Find the source Git repo, then `easyp get <repo>`; use `--import-root` when the protos sit in a subdirectory |

A Git dependency may itself carry a `buf.yaml` with BSR deps. EasyP maps the 6 known modules above to fixed Git compatibility snapshots (`resolution: compatibility_snapshot`, including `protovalidate v1.3.0`) and logs a warning. Unknown BSR modules emit a warning and are recorded in `protobuf.lock` with `resolution: unresolved` instead of failing fetch; if a consumer-reachable import actually needs a file from one, add the corresponding Git module to `protobuf.mod`.

## Lint: buf.yaml → easyp.yaml

```yaml
# buf.yaml (v1/v2)                   # easyp.yaml
lint:                                 version: v1
  use: [STANDARD]   # or DEFAULT      linters:
  except:                               default: STANDARD
    - SERVICE_SUFFIX                    disable: [SERVICE_SUFFIX]
  ignore: [proto/vendor]                allow_comment_ignores: true
  ignore_only:                          ignore: [proto/vendor]
    FIELD_LOWER_SNAKE_CASE:             exclude_rules:
      - proto/legacy                      - path: proto/legacy
  allow_comment_ignores: true               linters: [FIELD_LOWER_SNAKE_CASE]
  enum_zero_value_suffix: _UNSPECIFIED  settings:
  service_suffix: Service                 ENUM_ZERO_VALUE_SUFFIX: {suffix: _UNSPECIFIED}
                                          SERVICE_SUFFIX: {suffix: Service}
```

| buf `use` | `linters.default` |
|---|---|
| *(empty / custom rules only)* | `NONE` + `enable: [...]` |
| `MINIMAL` | `MINIMAL` |
| `BASIC` | `BASIC` |
| `DEFAULT` (v1) / `STANDARD` (v2) | `STANDARD` |
| `+ COMMENTS` | `default: COMMENTS`, or `enable: [COMMENTS]` |
| `+ UNARY_RPC` | `enable: [UNARY_RPC]` |

`// buf:lint:ignore RULE` comments keep working. The native form is `// easyp:disable RULE` / `// easyp:enable RULE`.

> **Important default difference:** Unlike `buf`'s `STANDARD` (which defaults `ENUM_ZERO_VALUE_SUFFIX` to `_UNSPECIFIED`), EasyP defaults `ENUM_ZERO_VALUE_SUFFIX` to `NONE` when `linters.settings` is omitted. Always set `linters.settings.ENUM_ZERO_VALUE_SUFFIX.suffix: _UNSPECIFIED` in `easyp.yaml` when migrating a `buf` repo.

## Breaking: buf.yaml → easyp.yaml

```yaml
# buf.yaml                            # easyp.yaml
breaking:                             breaking:
  use: [FILE]                           categories: [FILE]     # FILE | PACKAGE | WIRE_JSON | WIRE
  ignore: [proto/internal]              ignore: [proto/internal]
  ignore_unstable_packages: true        ignore_unstable: true
                                        baseline: main         # buf has no equivalent; --against overrides
```

## Generation: buf.gen.yaml → easyp.gen.yaml

```yaml
# buf.gen.yaml (v2)                    # easyp.gen.yaml
version: v2                            version: v1
managed:                               managed:
  enabled: true                          override:           # auto-enables managed mode
  override:                                - file_option: go_package_prefix
    - file_option: go_package_prefix         value: github.com/acme/gen/go
      value: github.com/acme/gen/go    plugins:
plugins:                                 - name: go
  - local: protoc-gen-go                   out: gen/go
    out: gen/go                            opts:
    opt: paths=source_relative               paths: source_relative
  - remote: buf.build/grpc/go:v1.6.2     - remote: plugins.easyp.tech/grpc/go
    out: gen/go                            version: v1.6.2
    opt:                                   out: gen/go
      - paths=source_relative              opts:
      - require_unimplemented_servers=false  paths: source_relative
inputs:                                      require_unimplemented_servers: false
  - directory: proto                   inputs:
                                         paths: [proto]
```

- `local: protoc-gen-X` → `name: X`. `local: ./bin/x` → `path: ./bin/x`.
- `remote: buf.build/…:v` → an EasyP remote plus a separate `version`; or a local plugin.
- `opt` strings → the `opts` map: `a=b` becomes `a: b`; a repeated key becomes a list.
- `inputs` → targets come from the local module (`protobuf.mod` roots) by default. Use `inputs.paths` / `inputs.packages` / `inputs.modules` to narrow or add targets.

## Dependency management differences

| Concept | buf | EasyP v1 |
|---|---|---|
| Registry | BSR | Any Git host (system `git` credentials) |
| Manifest | `buf.yaml` `deps` | `protobuf.mod` `require` |
| Pinning | `buf.lock` | `protobuf.lock` (commit + `h1:` hash) |
| CI reproducibility | `buf.lock` | `easyp --frozen …` |
| Vendoring | — | `easyp mod vendor` → `easyp_vendor/` |
| Local overrides | workspaces | `replace module => ../path` |
