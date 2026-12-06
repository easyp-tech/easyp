# EasyP v1.0 release notes

EasyP v1.0 is the current stable release. Homebrew, `https://easyp.tech/install.sh`,
GitHub Latest and the Docker `latest` tag all select it. v0 remains available
by its exact version (`v0.17.0`), and `easyp migrate` moves a v0 project to v1.
The implementation and the current `.spec` documents are the source of truth
for the v1 contract.

## Standardized CLI exit codes

EasyP v1.0 uses a uniform Unix linter exit-code contract across all CLI commands so CI pipelines can distinguish reported findings from operational or configuration failures:

- `0` — command succeeded without errors or findings.
- `1` — check or inspection command succeeded operationally and reported findings (`easyp lint`, `easyp breaking`, `easyp validate-config`, and `easyp ls-files` with collected diagnostics). Findings are written to stdout (and text-mode `ls-files` diagnostics to stderr) with no extra wrapper error line appended to stderr.
- `2` — operational, configuration, usage, input, or runtime error across any command (invalid flags, invalid/missing config, `--frozen` violations, missing imports, missing Git refs/repositories, proto syntax errors aborting parsing, network/cache/plugin/I/O failures).
- `130` — interrupted by `SIGINT` or `SIGTERM`.

## Command-local configuration selection

The global <code>--cfg</code>/<code>--config</code> flag and the
<code>EASYP_CFG</code> environment variable are removed. Each command that reads
a configuration file has its own <code>--config</code> flag, placed after the
command name:

~~~sh
easyp lint --config strict.easyp.yaml
easyp breaking --config strict.easyp.yaml --against main
easyp generate --config private.easyp.gen.yaml
easyp validate-config --config ./services
~~~

<code>lint</code> and <code>breaking</code> select a policy file,
<code>generate</code> selects a generation file and replaces the former
<code>--gen-config</code> flag, and <code>validate-config</code> selects a file
or directory. <code>mod</code>, <code>get</code>, <code>ls-files</code>,
<code>init</code> and <code>migrate</code> keep their directory-based discovery.
Names ending in <code>.easyp.yaml</code> are policy files and names ending in
<code>.easyp.gen.yaml</code> are generation files. A command rejects a file of
another recognized kind; other names are read as the format the command expects.
<code>validate-config</code> validates such named profiles, both when selected
explicitly and when scanning a directory.

## Migration fixes since the earlier nightlies

Migration accepts Buf v2 <code>includes</code> and <code>excludes</code> metadata.
Historical archive hashes are verified against the pinned Git revision, before
producer filters are applied to the native source snapshot. Filtered import-only
dependencies are checked against the consumer generation/import closure; a used
excluded source still stops migration rather than silently changing its binding.

BSR compatibility snapshots prefer a verified historical Git pin during migration.
Exact BSR resolutions and explicit Git requirements are not overridden. The
original BSR request and the selected Git pin remain recorded in the native lock.

Git commands and cache-lock acquisition have a five-minute per-operation limit,
configurable through <code>EASYP_GIT_TIMEOUT</code>. Cancellation or a timeout
stops further repository candidates and full-history fallback. Dependency phases
report elapsed progress every 15 seconds; <code>--debug</code> adds commands,
snapshot/source/archive timings and file counts. Immutable Git trees and blob
metadata are indexed and reused to avoid repeated object reads in large mirrors.
Native snapshots now retain proto files and canonical EasyP/Buf metadata,
omitting unrelated source, documentation and build outputs. Arbitrarily named
producer-policy fragments are read on demand from verified pinned Git objects.
Read-only policy validation does not fetch or write verification stamps; explicit
mod download repairs missing policy objects. Existing nightly locks whose hashes
covered unrelated files must be regenerated with the updated CLI: preserve the
old protobuf.lock as a backup, then run easyp mod tidy. Existing immutable-hash
guards intentionally reject reusing that old lock unchanged. There is one
v1 hash policy and no backward-compatibility cache namespace. Actual legacy lock
digests still use the original pinned tree/archive; no-lock migrations do not
hash the entire repository.

Breaking checks can read a v0 baseline's own <code>easyp.lock</code>, including in
frozen mode. They verify the historical hashes and never borrow the current
project's dependency pins or resolve an unpinned HEAD. Missing historical locks
and unverifiable legacy local replacements fail explicitly. Baseline plugins are
not executed and neither baseline nor current project files are migrated.

Lint range directives retain standalone comments at EOF and before closing
braces. Migration reports all invalid remote-plugin pins together and does not
produce a partial generator candidate.

## Distribution and Go module compatibility

v1 is published from `main` by `v1.X.Y` tags as the stable release: GitHub
Latest, the Homebrew formula (now installing `easyp` and `easyp-mcp`), Go
`@latest` and the Docker `latest` tag. Prereleases use exact
<code>v1.X.Y-nightly.YYYYMMDD.N</code> tags, also update the Docker
<code>nightly</code> tag, and update none of the stable channels. See
[installation](README.md#installation) and [release operations](.spec/DEPLOYMENT.md).

The Go module path remains `github.com/easyp-tech/easyp`: v0 and v1 share a path,
and `/vN` is required only for v2 and later. Code that imports EasyP as a
library therefore moves to v1 on `go get -u` or `@latest`, and the v1 API and
configuration contract may break v0 callers. Pin `v0.17.0` until that code is
ported.

Go uses one version per module path in each build. A dependency that requires
v1 also raises the selected EasyP version through
[minimal version selection](https://go.dev/ref/mod#minimal-version-selection).
The v0/v1 path therefore provides no API isolation between them.

An earlier pilot design RFC was used to bootstrap the v1 branch. Some of its examples and proposed defaults were intentionally superseded during implementation and review. They must not be used as compatibility requirements when they conflict with the contracts below.

## Superseded pilot RFC decisions

| Pilot RFC area | Current v1.0 contract |
|---|---|
| Module identity could be implicit | Every native `protobuf.mod` has exactly one `module <identity>` directive. Nested modules include their repository subdirectory in that identity. |
| A v2+ semantic version could use an unsuffixed module identity | Module identities follow Go major-version semantics: v0/v1 are unsuffixed and native v2+ modules use `/vN`. Verified pre-native repositories can use `+incompatible`; a native manifest cannot bypass the suffix rule. |
| Lock examples used short commits and no content hash | `protobuf.lock` stores a full 40- or 64-character Git commit and an `h1:` content hash for each locked Git module. Both identity and installed contents are verified. |
| `generate` without selectors recursively ran every generator below the working directory | Automatic generation selects the nearest ancestor `easyp.gen.yaml`. Recursive execution is explicit with `easyp generate --all`; individual projects use repeatable `--project`. |
| Plugin `version` was required for both local/bundled and remote plugins | `remote` plugins require a separate pinned semantic `version`. `name`, `path`, and `command` plugins must not declare `version`, because EasyP cannot verify that field against the selected local executable. |
| Go package layout followed the pilot source-layout examples | `managed.go.package_prefix` derives Go import/output paths from the protobuf package hierarchy. This keeps independently selected modules such as `user.v1` and `order.v1` in distinct generated Go directories even when both source modules contain `v1/*.proto`. Explicit managed `go_package_prefix` overrides keep their existing buf-compatible file-path semantics. |
| Empty `breaking.categories` selected the historical checker | A v1 policy with omitted or empty `breaking.categories` defaults to the descriptor-backed `FILE` profile. Explicit `FILE`, `PACKAGE`, `WIRE_JSON`, and `WIRE` profiles remain available. |

## Dependency and lock compatibility

The native dependency format is documented in [`.spec/config/dependency.md`](.spec/config/dependency.md). In particular:

- `require` versions are separate tokens, not part of module identity.
- `replace` is a main-module local development overlay. Local replacement state is not written into the shared `protobuf.lock`.
- `--frozen` is explicit; it validates an existing manifest/lock graph and never infers frozen behavior from `CI=true`.
- `mod tidy` does not discover arbitrary Git repositories from proto import strings.
- `mod tidy` ignores unused duplicate import paths and resolves reachable byte-identical proto copies as one logical source. Different bytes under a used import name remain an error before source/manifest/lock writes. All compared copies and their aliases are rechecked; local replacements keep their validation-only behavior. Generation and other commands retain their strict collision checks.
- `mod tidy` does not reject a valid current import solely because its old lock contained unused conflicting copies. It retains an unchanged name only after checking every selected current module's verified candidates; ambiguous historical renames and conflicting current contents remain errors.
- Metadata-free declared dependencies can resolve missing import roots from an unambiguous pinned source/import map inside that same module. Consumer code only validates the resolved namespace and cannot select roots. Checked `get --import-root` and legacy Git input roots supply explicit hints; verified fallback roots are stored in the dependency's `protobuf.lock` entry and replayed in frozen/cold-cache operation. Existing native/Buf/legacy root metadata remains authoritative.
- After a declared dependency revision changes its namespace, `mod tidy` repairs uniquely verified consumer import bindings, validates the proposed source and commits source/manifest/lock together. It preserves non-import bytes and reports applied renames; ambiguous or deleted imported bindings stop before writes. Tidy uses manifest versions without upgrading them; generation selectors and SDK output paths remain separate.
- Known BSR dependencies encountered inside Git dependency metadata can be mapped through the current compatibility-snapshot resolver. Unknown BSR modules fail explicitly; no Git repository is guessed.

## Generation compatibility

The current command behavior is documented in [`.spec/CLI.md`](.spec/CLI.md):

- generation discovery is nearest-project by default and recursive only with `--all`; `generate --config <file>` explicitly selects a named native profile such as `private.easyp.gen.yaml` without relocating it. Relative file paths start at the working directory; plugin output and module coordinates retain their existing rules. The flag is exclusive with `--project`/`--all`, and missing or invalid profiles never fall back to the standard file;
- `inputs.modules` selects module identities or workspace module paths; object entries add per-module paths/packages, intersected with global filters;
- `inputs.packages` selects exact protobuf package names;
- `inputs.paths` selects literal module-directory-relative files or directory subtrees, intersecting packages; it remains available without a module list;
- top-level `managed` configures descriptor rules (`enabled`, `go.package_prefix`, `disable`, `override`); `managed.enabled` defaults to `true` when `override` is non-empty (or `disable` is non-empty without `go.package_prefix`);
- dependencies are available for imports but are not automatically generation targets;
- `with_imports` is per-plugin and does not change descriptor-export `--include_imports` semantics.
- source-relative Go output follows the effective descriptor `go_package`, including disable rules, overrides, and path markers; plugin-controlled import layouts stay intact. See [generation details](.spec/config/review-generation-and-baselines.md).

## Migration

`easyp migrate` is the supported v0-to-v1 transition path. It accepts the documented legacy compatibility metadata, preserves legacy inputs until apply succeeds, folds equivalent legacy lint selections into canonical v1 presets (`STANDARD`, `BASIC`, `MINIMAL`, or `NONE`), rewrites `plugins.beta.easyp.tech` hosts to `plugins.easyp.tech`, resolves unpinned `<host>/<group>/<name>` (or `:latest`) remote plugins to their highest published semver version when `--resolve-lock` (or wizard network access) is confirmed, and does not silently reinterpret a pilot-RFC file as a native v1 manifest.

Legacy Git inputs become requirements and generation module selections. Custom
`root` is a checked resolution hint; `sub_directory` becomes module-local paths
after pinned source/import-name verification. Local and Git input filters keep
their own module scope. Corrections appear in the verified preview, and failures
do not write consumer manifest/lock files.

The wizard preserves legacy directory selections through literal
<code>inputs.paths</code>, retaining root <code>.</code>, source locations and
import names. Paths select files or component-bounded directory subtrees and
intersect optional package selectors. Same-package build copies outside the
selected path stay out of generation. Complete packages remain a mixed-root
fallback. Unknown selectors fail before plugins, including no-plugin parents
selected with <code>--all</code>. Historical lock entries with annotated-tag spelling such as
`v0.4.0^{}` retain their original hash verification and unchanged backup bytes.
Released v0 proto archive hashes are verified before the native materialized-snapshot
hash is calculated. Archive attributes that omit selected/reachable proto sources
or change verified bytes block migration. Unused export-ignored sources outside
a verified filtered Git selection are permitted; whole-input target widening
still fails.

Internal file, directory, import-root and metadata symlinks are supported.
Logical paths keep their protobuf import names. Git targets resolve only from
the pinned tree; installed snapshots contain regular resolved bytes and work
with <code>core.symlinks=false</code>. Selected inputs cannot escape their owner,
cross undeclared nested repositories/submodules or form cycles. Invalid unused
auxiliary links are omitted. Migration verifies historical archive contents
separately; it never substitutes the new snapshot hash for a v0 input hash.

When reviewing v1.0, treat differences listed in this document as deliberate pre-release contract changes. A failing literal example from the earlier pilot RFC is not by itself a product defect if the current behavior matches this document and the linked `.spec` contract.
