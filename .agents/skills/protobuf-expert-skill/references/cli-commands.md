# EasyP v1 CLI Commands Reference

Verified against `easyp --help` on EasyP `main` (`4c67c9c`, v1.2+ contract). Running a v0 binary? Its flags differ: see [v0 → v1 changes](#v0--v1-command-changes).

```text
easyp
├── build                       Compile proto files and optionally export a FileDescriptorSet
├── lint (l)                    Lint proto files with the effective easyp.yaml policy
├── generate (g)                Run easyp.gen.yaml generators
├── breaking                    Compare API compatibility against a Git ref
├── lsp                         Run the Protocol Buffers language server (LSP 3.17) over stdio
├── get                         Add/promote a requirement in protobuf.mod and lock it
├── mod (m)
│   ├── download                Install exactly what protobuf.lock pins
│   ├── update                  Upgrade within current majors, rewrite mod + lock
│   ├── tidy                    Resolve requirements, add indirects, write the lock
│   └── vendor                  Copy locked dependency protos into easyp_vendor/
├── init (i)                    Create protobuf.mod, easyp.yaml, easyp.gen.yaml
├── migrate                     Preview or apply v0 → v1 conversion
├── ls-files (ls)               List module sources and reachable imports
├── validate-config (validate)  Validate all four v1 files, recursively
├── schema-gen                  Write JSON Schemas for the v1 YAML files
└── completion bash|zsh
```

## Global flags

Put them before the command: `easyp --format json lint`.

| Flag | Short | Default | Env | Meaning |
|---|---|---|---|---|
| `--debug` | `-d` | `false` | `EASYP_DEBUG` | Debug logs on stderr |
| `--format` | `-f` | `text` (`json` for `ls-files`, `validate-config`) | `EASYP_FORMAT` | `text` or `json` |
| `--frozen` | — | `false` | — | Use the existing `protobuf.mod` + `protobuf.lock` exactly. No resolution, no file writes. **Never** inferred from `CI=true`. |

Global `--cfg`/`--config` and `EASYP_CFG` were removed. Pass `--config <path>` **after** the command name (`lint`, `breaking`, `generate`, `validate-config`, or `lsp`).

Other environment variables:
- `EASYPPATH`: cache root, default `$HOME/.easyp`; v1 uses `$EASYPPATH/v1/…`.
- `EASYP_INIT_DIR`: default for `init --dir`.
- `EASYP_GIT_TIMEOUT`: per-operation timeout for Git commands and cache-lock acquisition (default `5m`).
- `EASYP_PROXY`: host (or `host:port`) substituted when fetching Git dependencies; module identities, lock sources, and hashes remain unchanged.
- `EASYP_REMOTE_TIMEOUT`: per-request timeout for remote plugin gRPC calls (default `120s` for `GenerateCode`, `30s` for `Plugins` version lookup).
- `EASYP_TOKEN`: bearer token sent as gRPC `authorization: Bearer <token>` metadata on remote plugin `Plugins` and `GenerateCode` calls over TLS or loopback hosts only; refused on plaintext non-loopback `http://` (mTLS is not supported).

## build

Available since `easyp v1.2.0`. Compiles a producer protobuf module (or plain directory) with the built-in `easyprotoc` compiler and optionally exports a deterministic `FileDescriptorSet` — without requiring `easyp.gen.yaml`, running generation plugins, or applying consumer `managed` rewrites.

```bash
easyp build                                                    # compile-only check (no output file)
easyp build --frozen -o dist/api.pb                            # frozen binary FileDescriptorSet
easyp build --exclude-source-info -o dist/api.min.pb.gz        # gzip inferred from .gz suffix
easyp build --compression gzip -o dist/api.binpb.gz            # explicit gzip compression
easyp build --output-format json -o - | jq '.file[].name'      # compact JSON streamed to stdout
easyp build --output-format txtpb -o dist/api.txtpb            # multiline textproto output
easyp build --path proto/public --package acme.public.v1 -o dist/public.pb
easyp build --dir services/billing --exclude-imports -o dist/billing.pb
```

| Flag | Default | Meaning |
|---|---|---|
| `--dir` | nearest ancestor `protobuf.mod` or cwd | Module or plain source directory to build; when explicit, does not climb to ancestor manifests |
| `--output`, `-o` | empty (compile-only) | Output file path for serialized `FileDescriptorSet`, or `-` for stdout |
| `--output-format` | inferred from `--output` (`binpb` default) | Format: `binpb`, `json`, or `txtpb`. Requires `--output`. |
| `--compression` | inferred from `.gz` suffix (`none` default) | Compression: `none` or `gzip`. Requires `--output`. |
| `--exclude-imports` | `false` | Exclude transitive dependencies and well-known types (included by default for self-contained artifacts) |
| `--exclude-source-info` | `false` | Omit `SourceCodeInfo` (comments and source locations) |
| `--path`, `-p` | all module sources | Limit targets to a module-relative file or directory path (repeatable; unmatched selectors fail) |
| `--package` | all module packages | Limit targets to an exact protobuf package name (repeatable; intersected with `--path`) |
| `--frozen` | `false` | Require `protobuf.mod` and `protobuf.lock` without `replace` directives or dependency resolution |

- **Arguments:** rejects positional arguments; use `--dir`, `--path`, and `--package`.
- **Format & compression inference:** `.json` / `.json.gz` → `json`; `.txtpb` / `.textproto` (+ `.gz`) → `txtpb`; `.pb` / `.binpb` / `.protoset` / `-` (+ `.gz`) → `binpb`.
- **Guarantees:** target files are sorted, `binpb` / `json` / `gzip` outputs are byte-deterministic, file writes are atomic, and `json`/`txtpb` preserve custom option extensions even with `--exclude-imports`.
- **Exit codes:** `0` on success; `2` on compile errors, missing imports, import collisions, unmatched filters, or `--frozen` violations.

## lint

```bash
easyp lint                          # nearest easyp.yaml, its whole subtree
easyp lint --config strict.easyp.yaml
easyp lint --path proto             # only files under proto/
easyp --format json lint > issues.jsonl
```

| Flag | Default | Meaning |
|---|---|---|
| `--config` | policy discovery | Select a policy file (`easyp.yaml` or `*.easyp.yaml`) instead of discovering one |
| `--path`, `-p` | `.` | Source path relative to the operation root |
| `--root`, `-r` | policy directory | Override the operation root |
| `--frozen` | `false` | See global flag |

- **Policy discovery & `roots`:** `lint` uses the nearest ancestor `easyp.yaml`, defaults `--root` to that policy's directory, and resolves cross-file imports under subdirectory `roots` declared in `protobuf.mod` automatically. Descendant `easyp.yaml` files govern their own subtrees, so a nested **v0** file fails the whole run.
- **Output:** text is `path:line:col:source message (RULE)`. JSON is one object per line (JSONL), not an array.
- **Exit codes:**
  - `0`: clean;
  - `1`: lint findings reported on stdout;
  - `2`: config, usage, `--frozen`, missing import, syntax, or operational error;
  - `130`: interrupted (`SIGINT`/`SIGTERM`).

## generate

```bash
easyp generate                                        # nearest ancestor easyp.gen.yaml
easyp generate --config private.easyp.gen.yaml        # one named generation profile
easyp generate --project services/api --project services/web
easyp generate --all                                  # every easyp.gen.yaml below cwd
easyp --frozen generate                               # CI: no dependency resolution
easyp generate --descriptor_set_out api.binpb --include_imports
easyp generate --all --descriptor_set_out_dir descriptors
```

| Flag | Meaning |
|---|---|
| `--config FILE` | Select one native generation file (`easyp.gen.yaml` or `*.easyp.gen.yaml`); relative paths start at cwd. Exclusive with `--project` and `--all`. |
| `--project DIR` | Select a generator directory (repeatable). Exclusive with `--all` and `--config`. |
| `--all` | Recursively run every generator below the working directory. Skips hidden dirs, `easyp_vendor`, `node_modules`, nested Git repos. Exclusive with `--project` and `--config`. |
| `--workspace DIR` | Root for repository-relative module selectors (default: enclosing Git repo) |
| `--descriptor_set_out FILE` | One combined binary `FileDescriptorSet` |
| `--descriptor_set_out_dir DIR` | One descriptor set per project/module; exclusive with the above |
| `--include_imports` | Include transitive dependencies in descriptor sets |

- **Removed in v1:** `--path/-p`, `--root/-r` and `EASYP_ROOT_GENERATE_PATH`. Targets now come from `easyp.gen.yaml` (`inputs.modules`, `paths`, `packages`).
- Plugin `out` paths are relative to the generator file. Descriptor paths are relative to the working directory.
- Error `no selected easyp.gen.yaml`: run from inside a project, or pass `--config` / `--project` / `--all`.

## breaking

```bash
easyp breaking                          # against breaking.baseline from easyp.yaml, else master
easyp breaking --config strict.easyp.yaml --against main
easyp breaking --against main
easyp breaking --path proto --against origin/main
easyp --format json breaking --against HEAD~1
```

| Flag | Default | Meaning |
|---|---|---|
| `--config` | policy discovery | Select a policy file (`easyp.yaml` or `*.easyp.yaml`) instead of discovering one |
| `--against` | `breaking.baseline`, then `master` | Git ref overriding `breaking.baseline` |
| `--path`, `-p` / `--root`, `-r` | `.` / policy dir | Same as lint |

- **How revisions are compared:** each revision is compiled with its *own* manifest and lock. A v0 baseline with a committed `easyp.lock` works directly (even under `--frozen`); only v0 baselines missing `easyp.lock` pins or using unverifiable legacy local replacements fail.
- **Profiles:** set by `breaking.categories` (default FILE); see [breaking-checks.md](./breaking-checks.md).
- **Exit codes:**
  - `0`: compatible;
  - `1`: breaking changes reported on stdout;
  - `2`: ref or repository not found, missing import, config, `--frozen`, or operational error;
  - `130`: interrupted (`SIGINT`/`SIGTERM`).
- **CI:** needs full history (`fetch-depth: 0`).

## lsp

Available since `easyp v1.1.0`. Starts a built-in Protocol Buffers Language Server (LSP 3.17) over `stdio` powered directly by `easyprotoc` and the EasyP v1 linter (no external `protoc` or `clang-format` required).

```bash
easyp lsp --stdio
easyp lsp --stdio --config strict.easyp.yaml
easyp --debug lsp --stdio
```

| Flag | Default | Meaning |
|---|---|---|
| `--stdio` | `true` | Communicate over standard input/output using JSON-RPC 2.0 framing (only transport supported) |
| `--config` | policy discovery | Select an explicit `easyp.yaml` policy file instead of workspace discovery |

- **Capabilities:** live compile and lint diagnostics on unsaved buffers, go-to-definition, hover docs, document and workspace symbols, context-aware completion (imports, types, options, next field/enum tag numbers), find references, safe workspace rename, semantic tokens, lossless 2-space `.proto` formatting, and quick-fix code actions (`IMPORT_USED`, naming rule renames, `// easyp:disable <RULE>`).
- **Workspace & cache:** reads `protobuf.mod` (`roots`, local `replace`), cached `~/.easyp/v1` modules, `easyp_vendor/`, `easyp.yaml` (including `extends`), and embedded well-known types (materialized read-only under `~/.easyp/v1/wkt/`). Also works zero-config in plain `.proto` directories.
- **No network mutation:** `easyp lsp` never writes `protobuf.lock` or fetches remote dependencies; run `easyp mod download` first if remote dependencies are not yet cached.

## get

```bash
easyp get github.com/googleapis/googleapis                     # HEAD, pinned to a commit in the lock
easyp get github.com/acme/contracts@v1.2.3                     # semver tag (also accepts short v1 / v1.2)
easyp get github.com/acme/contracts@0.0.326                    # numeric tag → canonicalized to v0.0.326
easyp get github.com/acme/contracts@3f9c…(full commit)
easyp get github.com/googleapis/googleapis@common-protos-1_3_1 # named tag → full commit in protobuf.mod
easyp get --import-root proto gitlab.com/acme/svc              # dependency's import root hint (repeatable)
```

- **What it does:**
  - adds a new direct requirement, or promotes an `// indirect` one;
  - resolves the transitive graph;
  - checks every import of the module;
  - writes `protobuf.mod` + `protobuf.lock`.
- **Versions & tags:**
  - branch names are not accepted;
  - numeric unprefixed `MAJOR.MINOR.PATCH` tags (such as `0.0.326`) are accepted and canonicalized to `v0.0.326` in `protobuf.mod`/`protobuf.lock` (prefers `v`-prefixed when both point to the same commit; errors on divergence), and exact non-`+incompatible` short SemVer tags (`v1`, `v1.2`) match directly;
  - an unsuffixed module accepts any semantic major (`v2.26.0`, `v2.0.0+build.1`); a path ending in `/vN` is optional for parallel major lines and must match major `N` when present (`/v0`, `/v1`, `/v01`, `/v2.0` are invalid). `+incompatible` remains valid for an unsuffixed pre-native `v2+` requirement (cannot bypass a native `protobuf.mod`), and `easyp get` no longer adds it.
- **Pitfall:** adding several dependencies one at a time fails while the others are still missing (`cannot resolve imports`). Put them all in `protobuf.mod` and run `easyp mod tidy`.

## mod

All subcommands use the nearest ancestor `protobuf.mod` and accept `--frozen`. Remote tag resolution (`mod tidy`, `mod update`, `mod download`) accepts numeric unprefixed `MAJOR.MINOR.PATCH` tags (canonicalized to `vX.Y.Z`) and exact non-`+incompatible` short SemVer tags (`v1`, `v1.2`). When no semantic tag is required for a module, untagged full commits (including normalized legacy pseudo-versions) are ordered by UTC committer date with a zero-network cached `parent`-header tie-breaker (`git cat-file commit`, safe with `--depth=1`).

| Command | Behavior |
|---|---|
| `easyp mod download` | Validate the lock against the manifest, then install the exact pins (hash-verified). Missing lock → run `mod tidy`. |
| `easyp mod tidy` | Resolve `require`s (versionless → HEAD on first resolve, then kept), add/mark `// indirect`, write the lock. Also repairs consumer `import` paths after a dependency moved files, but only when the mapping is verified. Never upgrades. Refuses `--frozen`. |
| `easyp mod update` | Move semver requirements to the newest tag in the same major, refresh versionless ones to HEAD, keep commit pins; rewrite mod + lock. Refuses `--frozen`. |
| `easyp mod vendor` | Copy locked dependency protos into `easyp_vendor/`. |

With `replace` directives present, operations do not write the lock (it stays byte-identical). Remove replacements and run `mod tidy` before committing.

## init

```bash
easyp init --module github.com/acme/contracts           # in the repo root
easyp init --module github.com/acme/contracts --root api
easyp init --dir proto/billing --module github.com/acme/contracts/proto/billing
```

- Creates `protobuf.mod` (`module …`, plus `roots (...)` when `--root` / `-r` is passed), `easyp.yaml` (`linters.default: STANDARD`, `breaking.baseline` detected from the local Git default branch, falling back to `main`) and `easyp.gen.yaml` (`plugins: []`), then prints a per-file summary (`created` / `updated` / `unchanged` / `skipped`).
- No lock: run `easyp mod tidy` (or `get`) to create one.
- **Identity order:**
  1. `--module`;
  2. an existing manifest;
  3. the `origin` remote (only at the repo root);
  4. a prompt (terminal only).
- Asks before overwriting differing files. Non-interactive runs fail instead.
- Rejects directories with `buf.yaml` ([migration-from-buf.md](./migration-from-buf.md)) or legacy EasyP v0 configs (`easyp.yaml` / orphaned `easyp.lock`, directing to `easyp migrate`).

## migrate

```bash
easyp migrate --module github.com/acme/contracts                       # preview only
easyp migrate --module github.com/acme/contracts --resolve-lock        # preview + verify dependency pins
easyp migrate --module github.com/acme/contracts --resolve-lock --write
easyp migrate --dir examples/demo --module github.com/acme/contracts/examples/demo
easyp migrate                                                          # interactive wizard (terminal only)
```

| Flag | Meaning |
|---|---|
| `--dir` | Directory with the legacy `easyp.yaml` (default `.`) |
| `--module` | Canonical identity for `protobuf.mod`; required without the wizard |
| `--resolve-lock` | Allow network/cache access to verify `easyp.lock` pins, write `protobuf.lock`, and resolve unpinned remote plugin versions |
| `--write` | Apply the candidates. Backs up to `*.v0.bak`, keeps `easyp.lock`, never overwrites differing native files. |
| `--interactive` | Force (`true`) or disable (`false`) the wizard |

- Never runs plugins. Rejects `--frozen`.
- Full procedure, blockers and fixes: [migration-v0-to-v1.md](./migration-v0-to-v1.md).

## ls-files

```bash
easyp ls-files                                  # JSON by default: files, roots, errors
easyp ls-files --include-imports=false --format text
```

- **Reads:** the manifest in the **current directory**; it does not search upward.
- **Fields:**
  - each file has `import_path`, `source` (`workspace` / `dependency` / `wellknown`) and `abs_path`;
  - well-known types appear under `/wellknownimports`.
- **Exit code:** `1` if parse/import diagnostics were collected; `2` on operational/config/`--frozen` errors.

## validate-config

```bash
easyp validate-config                                   # whole tree below cwd, JSON by default
easyp validate-config --format text                     # VALID: true|false + table
easyp validate-config --config ./services/api           # one file or directory
```

- **Scope:** validates `easyp.yaml`, `*.easyp.yaml`, `easyp.gen.yaml`, `*.easyp.gen.yaml`, `protobuf.mod`, and `protobuf.lock` under the selected path, **hidden directories included**. A template named `easyp.yaml` or `*.easyp.yaml` under `.agents/` or `docs/` counts as config.
- **Checks:** structure and semantics only. It does not fetch dependencies or run plugins.
- **Exit code:** `1` when any discovered config is invalid; `2` on operational/usage/path errors. Legacy files report `legacy EasyP configuration detected`.

## schema-gen

```bash
easyp schema-gen --out-dir schemas
```

Writes `easyp{,-v1}.schema.json`, `easyp.gen{,-v1}.schema.json` and `protobuf.lock{,-v1}.schema.json`. `protobuf.mod` has no JSON Schema.

Wire one into an editor with a YAML comment:

```yaml
# yaml-language-server: $schema=./schemas/easyp.schema.json
```

## completion

```bash
easyp completion bash > "$(brew --prefix)/etc/bash_completion.d/easyp"
easyp completion zsh  > "${fpath[1]}/_easyp"
```

## Exit codes (summary)

| Code | Meaning |
|---|---|
| `0` | Success without errors or findings (also: wizard confirmation declined) |
| `1` | Operational success with findings (`lint`, `breaking`, `validate-config` invalid configs, `ls-files` collected diagnostics) |
| `2` | Operational, configuration, usage, input, `--frozen`, missing import, missing Git ref/repo, proto syntax, migration, or plugin/network/I/O error across any command |
| `130` | Interrupted by `SIGINT` or `SIGTERM` |

## v0 → v1 command changes

| v0 | v1 |
|---|---|
| `easyp --cfg path lint` / `EASYP_CFG` | removed; pass `--config <file>` after `lint`, `breaking`, `generate`, `validate-config`, or `lsp` |
| `easyp generate -p proto -r .` | `easyp generate` / `--config FILE` / `--project DIR` / `--all` |
| `EASYP_ROOT_GENERATE_PATH` | removed |
| `easyp mod download` reads `deps` from `easyp.yaml` | reads `protobuf.mod` + `protobuf.lock` |
| `easyp mod update` | same name, writes `protobuf.mod` + `protobuf.lock` |
| — | `easyp build`, `easyp lsp`, `easyp get`, `easyp mod tidy`, `easyp migrate`, `--frozen` |
| `easyp init` interactive rule-group wizard, buf import | writes 3 files with defaults; rejects `buf.yaml` |
| `easyp schema-gen --out-versioned/--out-latest` | `easyp schema-gen --out-dir` |
| `easyp validate-config` checks one `easyp.yaml` | recursive over all v1 files and `*.easyp(.gen)?.yaml` profiles |
| `breaking --against` defaults to `master` | `breaking.baseline`, then `master` |
| `lint/breaking -p/-r` | unchanged |
