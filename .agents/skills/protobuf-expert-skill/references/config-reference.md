# EasyP v1 Configuration Reference

In v1 a project has four files, each with one job:

| File | Role | Format | Written by |
|---|---|---|---|
| `protobuf.mod` | Module identity, source roots, dependencies, local replacements | Text (Go-mod-like) | `easyp init`, `easyp get`, `easyp mod tidy/update`, by hand |
| `protobuf.lock` | Exact commit + content hash of every Git dependency | YAML | `easyp get`, `easyp mod tidy/update`, `easyp migrate` — **never by hand** |
| `easyp.yaml` (or `*.easyp.yaml`) | Producer policy: lint and breaking checks (named profiles use `*.easyp.yaml`) | YAML | `easyp init`, by hand |
| `easyp.gen.yaml` (or `*.easyp.gen.yaml`) | Consumer generation: targets, plugins, managed mode (named profiles use `*.easyp.gen.yaml`) | YAML | `easyp init`, by hand |

Commit all four. Validate with `easyp validate-config`, which checks the whole tree recursively. JSON Schemas for the YAML files come from `easyp schema-gen --out-dir schemas`.

If you see `lint:`, `deps:`, `generate.inputs` or `breaking.against_git_ref` in `easyp.yaml`, it is a **v0** config. Go to [migration-v0-to-v1.md](./migration-v0-to-v1.md).

Environment variables (`$VAR`, `${VAR}`) are expanded in `easyp.yaml` and `easyp.gen.yaml` only, never in `protobuf.mod`/`protobuf.lock`.

---

## protobuf.mod

```text
module github.com/acme/contracts/orders

roots (
	proto
)

require (
	github.com/acme/contracts/common
	github.com/googleapis/googleapis 03a91044136a014466d4293eb1fe91f2b02075d2
	github.com/grpc-ecosystem/grpc-gateway v2.31.0 // indirect
	github.com/acme/types v1.2.3
)

replace github.com/acme/types => ../types
```

| Directive | Rules |
|---|---|
| `module <identity>` | Exactly one. Includes the subdirectory for a module nested in a repository. A `/vN` suffix, when present, is the module major. |
| `roots <dir>` / `roots ( … )` | Import roots relative to this file; default `.`. Cannot escape the module directory. |
| `require <module> [version]` | One per dependency, as a line or inside a `( … )` block. The version is a **separate token**: omitted (Git HEAD, pinned in the lock on first resolve), semver tag `v1.2.3`, or a full 40/64-hex commit. `module@v1.2.3` is rejected. |
| `replace <module> => <path>` | Local development overlay; relative to this file. Never written to the lock. `--frozen` rejects any `replace`. |
| `// indirect` | Added by `get`/`tidy` for transitive requirements. |

Major versions:
- An unsuffixed identity accepts any semantic major, including `v2.26.0`.
- A path ending in `/vN` must use that major. `/v0`, `/v1`, and `/v01` are invalid.
- `+incompatible` remains a valid spelling of an unsuffixed v2+ tag. It cannot bypass a native `protobuf.mod`. `easyp get` does not add it.

For a nested module, semver tags are directory-prefixed (`common/v1.2.3`).

Prefer editing through commands:

```bash
easyp get github.com/googleapis/googleapis                # add or promote a requirement, resolve, write mod + lock
easyp get github.com/acme/contracts@v1.2.3
easyp get github.com/googleapis/googleapis@common-protos-1_3_1   # named tag → full commit pin
easyp get --import-root api/svc/v1 gitlab.com/acme/svc   # hint where the dependency's import root is
easyp mod tidy                                            # after hand edits: resolve, add indirects, write lock
```

## protobuf.lock

```yaml
# protobuf.lock - GENERATED FILE, DO NOT EDIT MANUALLY
version: v1
modules:
  - source: github.com/googleapis/googleapis
    version: 03a91044136a014466d4293eb1fe91f2b02075d2
    commit: 03a91044136a014466d4293eb1fe91f2b02075d2
    hash: h1:…
```

| Field | Meaning |
|---|---|
| `version: v1` | Lock format version (string `"v1"`, matching `easyp.yaml` and `easyp.gen.yaml`). |
| `modules[].source` | Module identity. |
| `modules[].version` | Requested semver or the commit. |
| `modules[].commit` | Full commit hash. |
| `modules[].hash` | `h1:` directory hash of the installed snapshot, verified on every cache hit. |
| `modules[].roots` | Import roots inferred for a dependency without metadata (or given via `get --import-root`). |
| `modules[].bsr` | Record of a BSR dependency mapped to a fixed Git compatibility snapshot. |

A module without dependencies still needs a lock (`modules: []`) for `--frozen` runs.

## easyp.yaml — lint and breaking policy

```yaml
version: v1

linters:
  default: STANDARD            # NONE | MINIMAL | BASIC | STANDARD | COMMENTS (cumulative); default STANDARD
  enable:                      # extra rules or groups: MINIMAL, BASIC, STANDARD, COMMENTS, UNARY_RPC, any rule name
    - COMMENTS
    - UNARY_RPC
  disable:                     # rules or groups to switch off
    - SERVICE_SUFFIX
  allow_comment_ignores: true  # honour // easyp:disable / // easyp:enable (default: true)
  extends: ./.policies/lint.yaml   # optional base policy for this section
  settings:
    ENUM_ZERO_VALUE_SUFFIX:
      suffix: _UNSPECIFIED     # default is NONE; set _UNSPECIFIED explicitly for Google/buf style
    SERVICE_SUFFIX:
      suffix: Service
  ignore:                      # skip every rule under these policy-relative paths/globs
    - proto/legacy
  exclude_rules:
    - path: proto/old/**
      linters: [FIELD_LOWER_SNAKE_CASE] # skip only these rules here
    - linters: [PACKAGE_VERSION_SUFFIX]  # no path = disable these rules everywhere

breaking:
  baseline: main               # default Git ref for `easyp breaking` (optional git:<ref> also accepted)
  categories: [FILE]           # FILE (default) | PACKAGE | WIRE_JSON | WIRE
  ignore_unstable: false       # skip packages whose last component is unstable (v1alpha1, v1beta2, v1test)
  ignore:
    - proto/internal           # same policy-relative path/glob syntax as linters.ignore
  extends: example.com/policies#breaking/base.yaml
```

Presets (`linters.default`):

| Preset | Rules |
|---|---|
| `NONE` | 0 rules by default (whitelist mode — only rules/groups listed in `linters.enable` run) |
| `MINIMAL` | 5 package-layout and import-cycle rules (`PACKAGE_NO_IMPORT_CYCLE` included) |
| `BASIC` | MINIMAL + 22 naming, import, syntax (`SYNTAX_SPECIFIED`), field (`FIELD_NOT_REQUIRED`), and package-option rules (27 total) |
| `STANDARD` | BASIC + 8 API-shape rules: enum prefix and zero suffix, file names, RPC request/response names, package version suffix, service suffix (35 total) |
| `COMMENTS` | STANDARD + 7 comment rules (42 total) |

`UNARY_RPC` (no client or server streaming) is never in a preset; add it via `enable`. Rule details are in [lint-rules.md](./lint-rules.md).

`linters.settings` accepts only `ENUM_ZERO_VALUE_SUFFIX.suffix` and `SERVICE_SUFFIX.suffix`.

`linters.ignore`, `linters.exclude_rules[].path`, and `breaking.ignore` are relative to this file:
- they support `*`, `?`, `[...]` and whole-segment `**`;
- a literal directory covers its descendants, and a literal `.proto` path matches that file only.

`extends` (in `linters` or `breaking`) loads a base for that section only:
- `./path.yaml` or a directory, meaning the `easyp.yaml` inside it;
- `module#path/in/module.yaml` for a policy shipped in a declared, locked dependency.

**Policy discovery.** `lint`/`breaking` use the nearest ancestor `easyp.yaml`. Descendant `easyp.yaml` files apply to their own subtrees. Pass command-local `--config <file>` (e.g. `easyp lint --config strict.easyp.yaml`) when selecting a named profile or when several independent policies exist.

## easyp.gen.yaml — generation

```yaml
version: v1

inputs:
  modules:                       # what to generate; empty = the local module enclosing this file
    - github.com/acme/contracts  # module identity (local or a required dependency)
    - module: github.com/googleapis/googleapis
      paths: [google/api]        # per-module file/dir filter
      packages: [google.api]     # per-module package filter
  packages: [acme.orders.v1]     # global exact protobuf package filter
  paths: [proto/orders]          # global module-relative file/dir filter

managed:
  # enabled: true                # auto-enabled when override is non-empty (or disable without go.package_prefix); set false to disable
  go:
    package_prefix: github.com/acme/contracts/gen/go   # derive go_package from protobuf package (Go-only unless managed.enabled is active; inheritable)
  disable:
    - module: github.com/googleapis/googleapis
  override:
    - file_option: go_package_prefix
      value: github.com/acme/contracts/gen/go

plugins:
  - name: go                     # protoc-gen-go from PATH; builtins: python, java, kotlin, cpp, csharp, objc, php, ruby, grpc_*
    out: gen/go                  # relative to this file
    opts:
      paths: source_relative
  - name: go-grpc
    out: gen/go
    opts:
      paths: source_relative
      require_unimplemented_servers: false
  - remote: plugins.easyp.tech/grpc-ecosystem/gateway
    version: v2.29.0             # required for remote, forbidden for name/path/command
    out: gen/go
    opts:
      paths: source_relative
  - path: ./bin/protoc-gen-custom
    out: gen/custom
  - command: ["go", "run", "./cmd/protoc-gen-mcp"]
    out: .
    with_imports: false          # also generate for imported files
```

Plugin rules:
- Exactly one of `name`, `path`, `command`, `remote`.
- `out` is required.
- `version` must be a pinned semver and is allowed **only** with `remote`. `remote: host/p:v1` is rejected: split it into `remote` + `version`.
- `opts` values may be scalars or lists; a list repeats the option.

Generation rules:
- Dependencies are available for imports, but are generated only when listed in `inputs.modules`.
- `managed` lives at top level with `enabled`, `go.package_prefix`, `disable[]` selectors (`module`, `package`, `path`, `file_option`, `field_option`, `field`), and `override[]` (`file_option` or `field_option` + `value`, optionally scoped). When `enabled` is omitted, `override` rules (or `disable` rules without `go.package_prefix`) automatically enable managed mode; set `enabled: false` to disable rules explicitly. `managed.go.package_prefix` alone activates Go-only mode without turning on defaults for other languages and inherits from ancestor `easyp.gen.yaml` files (`package_prefix: ""` blocks inheritance).
- `easyp generate` picks the nearest ancestor `easyp.gen.yaml`. `--config FILE` selects one named profile (such as `private.easyp.gen.yaml`, exclusive with `--project`/`--all`); `--project DIR` (repeatable) selects other project directories; `--all` runs every `easyp.gen.yaml` below the working directory.

## Layouts

Single module, generation in the same repo:

```text
repo/
├── protobuf.mod        # module github.com/acme/contracts, roots proto
├── protobuf.lock
├── easyp.yaml
├── easyp.gen.yaml
└── proto/acme/orders/v1/orders.proto
```

API repo consumed by a service repo:

```text
contracts/ (producer)            service/ (consumer)
├── protobuf.mod                 ├── protobuf.mod   # module github.com/acme/service
├── protobuf.lock                │                  # require github.com/acme/contracts v1.4.0
├── easyp.yaml                   ├── protobuf.lock
└── proto/...                    └── easyp.gen.yaml # inputs.modules: [github.com/acme/contracts]
```

Monorepo: one `protobuf.mod` per module directory. Generators sit next to the consumers (`services/billing/easyp.gen.yaml`); run them with `easyp generate --all` or `--project services/billing`.
