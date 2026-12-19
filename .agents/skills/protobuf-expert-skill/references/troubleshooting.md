# EasyP v1 Troubleshooting Guide

Start with:

```bash
easyp --version                         # v1.0.0-nightly.… vs v0.x — most confusion starts here
easyp validate-config --format text     # all four files, whole tree
easyp --debug <command>                 # verbose logs on stderr
```

## Version mismatch

| Symptom | Cause | Fix |
|---|---|---|
| `legacy EasyP configuration detected; run easyp migrate --module <identity> …` | v1 binary, v0 `easyp.yaml` (top-level `lint`/`deps`/`generate`) | Migrate: [migration-v0-to-v1.md](./migration-v0-to-v1.md). Or use a v0 binary for now. |
| Same error for a file you did not expect (`examples/…/easyp.yaml`, `.agents/…/easyp.yaml`) | `validate-config` scans every directory; `lint` reads descendant policies | Migrate that nested project, or rename templates that are not real configs |
| v0 binary: unknown field `linters` / `version: v1`, or it ignores `easyp.gen.yaml` | v0 binary, v1 config | Install a v1 nightly ([installation.md](./installation.md)); check that CI does not pin v0 |
| `brew upgrade` / unpinned `install.sh` still gives v0.17.0 | Until `v1.0.0` GA is tagged, `releases/latest` skips prereleases | Pin a nightly tag explicitly (`curl -fsSL https://easyp.tech/install.sh | sh -s -- v1.0.0-nightly.20261014.1`) |

## Configuration errors

| Message (substring) | Fix |
|---|---|
| `easyp.yaml version must be v1` | `version: v1` (or omit it) |
| `unknown v1 linter preset` | `linters.default`: `NONE`, `MINIMAL`, `BASIC`, `STANDARD`, or `COMMENTS`. Put `UNARY_RPC` in `enable`. |
| `invalid rule: DEFAULT` | The v0 `DEFAULT` group was renamed to `STANDARD` in v1 (`enable`/`disable`/`exclude_rules`). |
| `flag provided but not defined: -cfg` / `--cfg` rejected | Global `--cfg` and `EASYP_CFG` were removed in v1 | Pass command-local `--config <file>` **after** `lint`, `breaking`, `generate`, or `validate-config` |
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
| Major-version / `+incompatible` errors | A `/vN` path does not match the version major, or `+incompatible` is on v0/v1, on a suffixed path, or on a revision that already has a native `protobuf.mod` | Use the matching `/vN` version, or an unsuffixed version such as `v2.3.0`. Drop `+incompatible` when the revision has a native manifest. |
| `locked version changed` (`ErrLockedVersionChanged`) or hash mismatch after upgrading from an early `2026-10` nightly | Either an upstream tag moved, or an old nightly `protobuf.lock` hashed non-proto files (current v1 hashes only proto files and canonical EasyP/Buf metadata) | If upgrading from an early nightly, back up `protobuf.lock` (`cp protobuf.lock protobuf.lock.bak`) and run `easyp mod tidy`; otherwise investigate whether a tag moved before re-pinning. |
| `using BSR compatibility snapshot; BSR revision equivalence and digest are not verified` (warning) | A dependency's `buf.yaml` declares BSR deps, mapped to fixed Git snapshots (googleapis, grpc-gateway, protovalidate, protoc-gen-validate, grpc-federation, temporalio/nexus-annotations) | Informational. Unmapped BSR modules emit a warning and are recorded as `resolution: unresolved`; if an import actually needs one, add the corresponding Git module to `protobuf.mod`. |
| `incompatible requirement X@A: historical commit is B` | Two pins for the same module disagree (often the BSR snapshot vs your pin) | Align the versions. During migration, see the [re-resolution fallback](./migration-v0-to-v1.md#fallback-re-resolve-dependencies). |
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
| Conflicting descriptor in a combined export | Use `--descriptor_set_out_dir` (one set per project/module) |

## Lint and breaking

| Symptom | Fix |
|---|---|
| `multiple independent policies found` | Choose one with `easyp lint --config path/easyp.yaml` (or `easyp breaking --config …`) |
| `COMPILE`: `"X" is already defined` or `"pkg.X" is not defined` during `easyp lint` | `easyp.yaml` is at `.` while `protobuf.mod` uses `roots proto`, so bare `lint` walks `proto/acme/...` while imports resolve as `acme/...` | Pass `--root proto` (`easyp lint --root proto`, matching `protobuf.mod`'s `roots`) |
| `EVENT_TYPE_UNSPECIFIED enum zero value suffix is not valid (ENUM_ZERO_VALUE_SUFFIX)` | EasyP defaults `ENUM_ZERO_VALUE_SUFFIX` to `NONE` when `linters.settings` is omitted | Set `linters.settings.ENUM_ZERO_VALUE_SUFFIX.suffix: _UNSPECIFIED` in `easyp.yaml` |
| `compile baseline descriptors: Compile: examples/.../*.proto: File not found` against a v0 baseline | The v0 baseline has nested v0 subprojects without `protobuf.mod` boundaries | Scope the root check with `--path proto` (`easyp breaking --path proto --against main`) until the v1 migration is merged |
| More lint findings after switching to `default: STANDARD` | v0 `use: [DEFAULT]` meant only 8 rules; STANDARD is 35 (including `PACKAGE_NO_IMPORT_CYCLE`, `SYNTAX_SPECIFIED`, `FIELD_NOT_REQUIRED`). Disable rules or keep the migrated lists. |
| `symbol "…" already defined at …` in breaking | Module root `.` contains duplicate example/test protos. Scope with `--path proto`, or narrow `roots`. |
| Breaking: ref not found (exit 2) | Fetch history: `git fetch origin main`, `fetch-depth: 0` in CI. Check the branch name: `master` vs `main`. |
| `compile baseline descriptors: …` on a v0 baseline | v1 `breaking` reads a v0 baseline's `easyp.lock`, so this occurs only when the v0 baseline lacked `easyp.lock` pins or used unverifiable legacy local replacements | Run v0 `easyp breaking` for the migration PR; once merged both sides are v1. |
| `module X has conflicting requirements A and B` | Two requirements pin X differently, often your pin vs a dependency's fixed BSR snapshot. Pin X to the commit the dependency requires, or drop the version. |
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
| `EASYPPATH` | Cache root (default `~/.easyp`; v1 data under `~/.easyp/v1`) |

`EASYP_CFG` and `EASYP_ROOT_GENERATE_PATH` were removed in v1.
