# EasyP v1 Troubleshooting Guide

Start with:

```bash
easyp --version                         # v1.2.0+ vs v0.x — most confusion starts here
easyp validate-config --format text     # all four files, whole tree
easyp --debug <command>                 # verbose logs on stderr
```

## Version mismatch

| Symptom | Cause | Fix |
|---|---|---|
| `legacy EasyP configuration detected; run easyp migrate --module <identity> …` | v1 binary, v0 `easyp.yaml` (top-level `lint`/`deps`/`generate`) | Migrate: [migration-v0-to-v1.md](./migration-v0-to-v1.md). Or use a v0 binary for now. |
| Same error for a file you did not expect (`examples/…/easyp.yaml`, `.agents/…/easyp.yaml`) | `validate-config` scans every directory; `lint` reads descendant policies | Migrate that nested project, or rename templates that are not real configs |
| v0 binary: unknown field `linters` / `version: v1`, or it ignores `easyp.gen.yaml` | v0 binary, v1 config | Install EasyP v1 ([installation.md](./installation.md)); check that CI does not pin v0 |
| `easyp --version` still shows `v0.x` after installing v1 | An older v0 binary appears earlier on `PATH` | Run `which -a easyp` and put `~/.local/bin` (or your pinned install dir) ahead of the old binary |

## Configuration errors

| Message (substring) | Fix |
|---|---|
| `easyp.yaml version must be v1` | `version: v1` (or omit it) |
| `unknown v1 linter preset` | `linters.default`: `NONE`, `MINIMAL`, `BASIC`, `STANDARD`, or `COMMENTS`. Put `UNARY_RPC` in `enable`. |
| `invalid rule: DEFAULT` | The v0 `DEFAULT` group was renamed to `STANDARD` in v1 (`enable`/`disable`/`exclude_rules`). |
| `flag provided but not defined: -cfg` / `--cfg` rejected | Global `--cfg` and `EASYP_CFG` were removed in v1; pass command-local `--config <file>` **after** `lint`, `breaking`, `generate`, `validate-config`, or `lsp` |
| `unsupported linters.settings rule` | Only `ENUM_ZERO_VALUE_SUFFIX.suffix` and `SERVICE_SUFFIX.suffix` exist |
| `breaking.baseline must be empty, a Git ref, or git:<ref>` | Use a valid Git ref without whitespace (e.g. `baseline: main` or `baseline: git:main`); unknown schemes like `image:...` or empty `git:` are rejected |
| `breaking.categories: unknown profile` | `FILE`, `PACKAGE`, `WIRE_JSON`, `WIRE` |
| `exactly one of name, path, command or remote is required` | One plugin source per entry |
| `specify the remote plugin version only in version: split remote into …` | `remote: host/org/plugin` + `version: vX.Y.Z` |
| `remote plugin requires a pinned semantic version` | Add `version: vX.Y.Z`; `latest` is rejected |
| `local and bundled plugin versions are selected by the executable` | Remove `version` from `name`/`path`/`command` plugins |
| `field … not found in type` (YAML decode) | Unknown key; v1 files are strict. Compare with [config-reference.md](./config-reference.md). |
| `malformed lint directive "easyp:off"` | v1 supports only `// easyp:disable RULE` / `// easyp:enable RULE` (plus `buf:lint:ignore`, `nolint:`) — see [lint-rules.md](./lint-rules.md#inline-comment-directives) |
| `unknown or unsupported lint rule "X" in comment directive` | Typo in a rule name inside an inline directive |
| `suppression X must annotate a declaration or have a matching easyp:enable` | Put the directive directly above a declaration, or close it with `easyp:enable X` |

## Dependencies

| Message (substring) | Cause | Fix |
|---|---|---|
| `cannot resolve imports [...]` | An import is not provided by any root or `require` | Add the module to `protobuf.mod` (`easyp get repo`), or fix `roots`. Several missing at once: write them all and run `easyp mod tidy`. |
| lock missing during `mod download` | No `protobuf.lock` yet | `easyp mod tidy`, then commit both files |
| `--frozen` rejects a missing/stale lock or `replace` | Lock out of date, or a local overlay is present | Outside frozen mode: remove `replace`, `easyp mod tidy`, commit `protobuf.mod` + `protobuf.lock` |
| `require module@v1.2.3` rejected | The version is a separate token | `require module v1.2.3` |
| Major-version / `+incompatible` errors | A `/vN` suffix is invalid (`/v0`, `/v1`, `/v01`, `/v2.0`) or does not match the version major, or `+incompatible` is used on v0/v1, on a suffixed path, or on a revision that has a native `protobuf.mod` | Use an unsuffixed identity with any semantic major (e.g. `v2.3.0`, `v2.0.0+build.1`) or match the `/vN` major. Drop `+incompatible` when the revision has a native manifest. |
| `git tags 0.0.326 and v0.0.326 resolve to different commits` | Both a numeric tag and a `v`-prefixed tag exist on the remote and peel to different commits | EasyP accepts both only when they point to the same commit (preferring `v`-prefixed). Pin the exact commit hash or fix the conflicting upstream tag. |
| `locked version changed` (`ErrLockedVersionChanged`) or hash mismatch | Either an upstream tag moved, or an older pre-GA `protobuf.lock` hashed non-proto files (current v1 hashes only proto files and canonical EasyP/Buf metadata) | If upgrading from an older pre-GA lock, back up `protobuf.lock` (`cp protobuf.lock protobuf.lock.bak`) and run `easyp mod tidy`; otherwise investigate whether a tag moved before re-pinning. |
| `using BSR compatibility snapshot; BSR revision equivalence and digest are not verified` (warning) | A dependency's `buf.yaml` declares BSR deps, mapped to 6 fixed Git snapshots (googleapis, grpc-gateway, protovalidate `v1.3.0`, protoc-gen-validate, grpc-federation, temporalio/nexus-annotations) | Informational. Unmapped BSR modules emit a warning and are recorded as `resolution: unresolved`; if an import actually needs one, add the corresponding Git module to `protobuf.mod`. |
| `incompatible requirement X@A: historical commit is B` | Untagged commits are ordered by UTC committer date (`CommitTime`), so this occurs when the historical pin is older than a newer required commit (for example a BSR snapshot), two same-second commits are incomparable, or a tag disagrees with an exact commit | Align the versions. During migration, see the [re-resolution fallback](./migration-v0-to-v1.md#fallback-re-resolve-dependencies). |
| Private Git dependency fails to fetch | EasyP uses system `git` | Configure git credentials or `url.<base>.insteadOf` as for `git clone` |

## Generation

| Symptom | Fix |
|---|---|
| `no selected easyp.gen.yaml` | Run inside a project directory, or `easyp generate --project DIR` / `--all` |
| `generate -p/-r` flags rejected | Removed in v1. Targets come from `easyp.gen.yaml` (`inputs.paths`, `modules`, `packages`). |
| Nothing generated for a dependency | Dependencies are import-only; list them in `inputs.modules` to generate them |
| Files outside a directory are no longer generated after migration | `inputs.paths` limits targets to the old input directory (by design) |
| `protoc-gen-X: executable not found` | `name: X` runs `protoc-gen-X` from `PATH`; install it or use `path:` / `remote:` |
| Only the `// protoc v…-easyp` header line changed after migration | Expected: the header carries the EasyP version |
| Conflicting descriptor in a combined export | Use `--descriptor_set_out_dir` (one set per project/module), or `easyp build -o api.pb` for a single producer module |
| `refusing to send EASYP_TOKEN over insecure non-loopback connection` | `EASYP_TOKEN` is only forwarded over TLS (`https://` or omitted scheme) or loopback hosts; switch the remote plugin URL away from plaintext `http://` |
| Remote plugin gRPC timeout (`DeadlineExceeded`) | Default timeout is `120s` for `GenerateCode` and `30s` for `Plugins` version lookup; raise it with `EASYP_REMOTE_TIMEOUT=5m` |
| Private plugin registry requires mTLS client certificates | The CLI does not support mTLS; use `EASYP_TOKEN` bearer authentication over TLS instead |

## Lint and breaking

| Symptom | Fix |
|---|---|
| `multiple independent policies found` | Choose one with `easyp lint --config path/easyp.yaml` (or `easyp breaking --config …`) |
| `EVENT_TYPE_UNSPECIFIED enum zero value suffix is not valid (ENUM_ZERO_VALUE_SUFFIX)` | EasyP defaults `ENUM_ZERO_VALUE_SUFFIX` to `NONE` when `linters.settings` is omitted; set `linters.settings.ENUM_ZERO_VALUE_SUFFIX.suffix: _UNSPECIFIED` in `easyp.yaml` |
| `compile baseline descriptors: Compile: examples/.../*.proto: File not found` against a v0 baseline | The v0 baseline has nested v0 subprojects without `protobuf.mod` boundaries; scope the root check with `--path proto` (`easyp breaking --path proto --against main`) until the v1 migration is merged |
| More lint findings after switching to `default: STANDARD` | v0 `use: [DEFAULT]` meant only 8 rules; STANDARD is 35 (including `PACKAGE_NO_IMPORT_CYCLE`, `SYNTAX_SPECIFIED`, `FIELD_NOT_REQUIRED`). Disable rules or keep the migrated lists. |
| `symbol "…" already defined at …` in breaking or build | Module root `.` contains duplicate example/test protos. Scope with `--path proto`, or narrow `roots`. |
| Breaking: ref not found (exit 2) | Fetch history: `git fetch origin main`, `fetch-depth: 0` in CI. Check the branch name: `master` vs `main`. |
| `compile baseline descriptors: …` on a v0 baseline | v1 `breaking` reads a v0 baseline's `easyp.lock`, so this occurs only when the v0 baseline lacked `easyp.lock` pins or used unverifiable legacy local replacements; run v0 `easyp breaking` for the migration PR (once merged both sides are v1) |
| `module X has conflicting requirements A and B` | Untagged full commits (including normalized legacy pseudo-versions) order by UTC committer date with a zero-network cached `parent`-header tie-breaker (`--depth=1` safe), so this conflict triggers only when a SemVer tag disagrees with an exact commit or two same-second commits are incomparable. Align the requirement to the required commit/tag, or drop the version from `require`. |
| Many new FILE findings after migration | The v1 descriptor checker is stricter (file moves, `go_package`); choose a looser profile if appropriate |

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success without errors or findings |
| `1` | Operational success with findings (`lint`, `breaking`, `validate-config` invalid configs, `ls-files` collected diagnostics) |
| `2` | Operational, configuration, usage, input, `--frozen`, missing import, missing Git ref/repo, proto syntax, migration, or plugin/network/I/O error across any command |
| `130` | Interrupted by `SIGINT` or `SIGTERM` |

## Debugging techniques

```bash
easyp --debug lint                               # resolution and policy details
easyp --format json lint | jq -s 'group_by(.rule) | map({rule: .[0].rule, n: length})'   # JSONL → summary
easyp ls-files                                   # what EasyP sees: import_path, source, abs path
easyp ls-files --include-imports=false           # local files only
easyp validate-config --config easyp.gen.yaml    # one file (or *.easyp.gen.yaml)
easyp schema-gen --out-dir /tmp/easyp-schemas    # current JSON Schemas
```

## Environment variables

| Variable | Meaning |
|---|---|
| `EASYP_DEBUG` | Same as `--debug` |
| `EASYP_FORMAT` | Same as `--format` |
| `EASYP_INIT_DIR` | Default for `init --dir` |
| `EASYP_GIT_TIMEOUT` | Per-operation timeout for Git commands and cache-lock acquisition (default `5m`) |
| `EASYP_PROXY` | Host (or `host:port`) substituted when fetching Git dependencies without changing module identities or lock hashes |
| `EASYP_REMOTE_TIMEOUT` | Per-request timeout for remote plugin gRPC calls (default `120s` for `GenerateCode`, `30s` for `Plugins` version lookup) |
| `EASYP_TOKEN` | Bearer token sent as gRPC `authorization: Bearer <token>` metadata over TLS or loopback hosts only (blocked on plaintext non-loopback `http://`; mTLS unsupported) |
| `EASYPPATH` | Cache root (default `~/.easyp`; v1 data under `~/.easyp/v1`) |

`EASYP_CFG` and `EASYP_ROOT_GENERATE_PATH` were removed in v1.
