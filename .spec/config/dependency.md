# EasyP v1 Dependency Management

Source of truth: <code>internal/modules</code>, <code>internal/config/v1</code>, <code>internal/adapters/gitmodules</code> and <code>internal/adapters/module_config</code>. The architectural boundaries are documented in [ARCHITECTURE.md](../ARCHITECTURE.md).

## Declaration

Each independently required module has a native text <code>protobuf.mod</code>, parsed by
<code>ParseModule</code> in <code>internal/config/v1/module.go</code>. This is the dependency source;
<code>easyp.gen.yaml</code> selects modules for generation and does not declare dependencies
through the removed <code>generate.inputs</code> format. Example manifest:

~~~text
module github.com/acme/contracts/orders
roots proto
require (
    github.com/acme/contracts/common
    github.com/acme/types v1.2.3
)
~~~

- Exactly one <code>module</code> directive is required; it identifies the module, including its directory when nested in a repository. <code>roots</code>, <code>require</code> and <code>replace</code> accept multiline blocks or individual directives. Block entries cannot share the opening/closing line. Duplicate require/replace sources are errors.
- <code>roots</code> are relative to that manifest's directory and default to <code>.</code>.
- Each dependency is a separate <code>require</code>. A version may be omitted, a semantic version, or a full Git commit, and is always a separate token: <code>require module v1.2.3</code>. Forms such as <code>require module@v1.2.3</code> or <code>replace module@v1.2.3 =&gt; path</code> are rejected instead of treating <code>@version</code> as part of module identity. An <code>@</code> inside a URL authority, such as <code>ssh://git@host/repo</code>, remains part of the transport URL.
- Versionless requirements resolve repository HEAD on first use. Tidy preserves an existing locked commit; update refreshes it. Tags are not required for this path or explicit commits.
- Semantic versions resolve actual tags. For a nested module, that means a directory-prefixed tag such as <code>common/v1.2.3</code>; an untagged module should use an omitted version or commit.
- <code>easyp get repo@common-protos-1_3_1</code> also accepts named Git tags. It resolves the tag and writes the full commit into the requirement and lock; subsequent frozen operations do not depend on that tag. Branch names are not named tags.
- <code>replace &lt;module&gt; =&gt; &lt;local-path&gt;</code> supplies local source roots. Relative paths resolve from the consuming manifest directory; absolute replacement paths are used directly. Roots within a module cannot escape its directory.
- Normal project commands use v1 manifests. Legacy metadata is read by dependency compatibility adapters and the explicit <code>easyp migrate</code> preview/apply workflow. <code>easyp migrate --interactive</code> starts the migration wizard; migration never consists of simply renaming a legacy lock. See [CLI.md](../CLI.md).

Nested modules get separate lock entries even when their commits match. The Git adapter tries repository candidates and the metadata reader confirms the requested module name at the candidate directory. A root manifest does not hide named nested modules.

## Minimal version selection

Each semantic <code>require</code> declares a minimum for that exact module
identity. EasyP selects the highest of the direct and transitive minima and
records one revision of that module in <code>protobuf.lock</code>. If a consumer
requires <code>common v1.2.0</code> and its dependency requires
<code>common v1.5.0</code>, both use <code>v1.5.0</code>. An available
<code>v1.9.0</code> is not selected unless the graph requires it.

Only the selected revision supplies source roots and proto contents to tidy,
generation and frozen replay. The <code>v1.2.0</code> and <code>v1.5.0</code>
files may differ: unselected versions are not competing import candidates.
The reachable byte comparison below applies to multiple copies in the final
selected graph, not to alternative versions of one module.

Module identity includes the major suffix described below; MVS does not select
the lowest major or merge different identities. Untagged full Git commits
(including normalized legacy pseudo-versions) are ordered by UTC committer
date when no semantic tag is required, with a zero-network cached commit
parent-header ancestry tie-breaker for commits sharing the same Unix second;
incomparable commits sharing a committer second remain a conflict, and a tag
combined with an exact commit must resolve to that commit.

The real-Git regression
<code>internal/generation/mvs_integration_test.go</code> covers both directions
of a direct/transitive version difference, requirement ordering, an existing
lower lock, idempotent tidy, and warm/cold frozen generation.

## Major versions and Git mapping

EasyP uses Go-style semantic import versioning for module identities. Native <code>module</code>, <code>require</code>, <code>replace</code> source identities, fetched metadata and lock entries are checked; changing only the consumer manifest cannot bypass the check.

- An unsuffixed identity accepts any semantic major, including v0, v1, and v2 or later (including non-<code>+incompatible</code> build metadata such as <code>v2.0.0+build.1</code>). When the final path component is <code>vN</code>, N is a decimal integer of at least 2 without leading zeros, and the SemVer major must equal N.
- <code>/v0</code>, <code>/v1</code>, <code>/v01</code> and numeric dotted suffixes such as <code>/v2.0</code> are invalid module suffixes. Ordinary components such as <code>/2024</code> or <code>/v2beta</code> are not major suffixes. The check concerns module identities, not directories or protobuf import paths inside a module.
- <code>golang.org/x/mod/module.SplitPathVersion</code> and <code>CheckPathMajor</code> validate major suffixes (including Go's <code>gopkg.in/name.vN</code> spelling), while unsuffixed module identities accept any semantic major without requiring <code>+incompatible</code>. Absolute local Git fixture paths and explicit transport URLs remain supported; the URL host/path is checked without treating credentials or a port as a module suffix. Transport spelling remains part of identity and is not silently normalized.
- Omitting a version or using a full commit does not waive exact native manifest identity checks. These refs provide no semantic major to infer; a valid declared identity is still required.

| Requested identity | Allowed physical manifest directory | Release tag |
|---|---|---|
| <code>repo</code> at <code>v1.2.0</code> | repository root | <code>v1.2.0</code> |
| <code>repo/v2</code> at <code>v2.0.0</code> | root or <code>v2/</code> | <code>v2.0.0</code> |
| <code>repo/sub/v2</code> at <code>v2.0.0</code> | <code>sub/</code> or <code>sub/v2/</code> | <code>sub/v2.0.0</code> |

The final slash major suffix is logical: it is excluded from the repository candidate and the tag prefix. A tag alone does not establish module identity; the manifest at an allowed location must declare the exact requested source. Lightweight and annotated tags resolve to commits. A <code>v2/v2.0.0</code> tag does not release <code>repo/v2</code>.

<code>repo</code> and <code>repo/v2</code> are separate MVS, lock, cache and replacement identities. They may coexist when their protobuf import paths are distinct. Major-version identities do not rename protobuf packages or disambiguate import paths. Generation, lint, breaking and other module operations reject duplicate import paths; tidy uses the reachable exact-byte comparison described below. Checked tidy may repair consumer import declarations after a verified dependency namespace change. Same-identity maximum-minimum selection, exact SHA/tag agreement, immutable tags, local overlays and explicit frozen checks remain in force.

An unsuffixed v2+ requirement is valid as written, for example <code>repo v2.26.0</code>. It resolves the root tag of that version. The Go pre-module <code>+incompatible</code> spelling remains accepted for the same unsuffixed v2+ requirement and resolves that same root tag, never a tag literally ending in <code>+incompatible</code>. The marker cannot bypass a native root <code>protobuf.mod</code> or a matching nested native manifest. Fetch, migration, cold installation and warm cache reads verify that boundary for a marked revision. Markers on v0/v1 or on suffixed identities are rejected. <code>easyp get</code> keeps the requested version and does not add the marker.

Migration does not invent a namespace, add a compatibility marker, or change a source/version. An unsuffixed v2+ dependency stays as written. A published native manifest can never qualify for the <code>+incompatible</code> exception. As in Go, an unversioned local replacement may contain a native manifest with the same unsuffixed identity even when replacing an explicit legacy <code>+incompatible</code> requirement. This overlay does not certify a published revision and cannot change the shared lock; frozen mode rejects replacements. Requirements read from older metadata are checked again when used at the actual source boundary.

See [Go major version suffixes](https://go.dev/ref/mod#major-version-suffixes) and [mapping versions to commits](https://go.dev/ref/mod#vcs-version).

## Lock and cache

<code>protobuf.lock</code> is YAML with <code>version: v1</code> and a <code>modules</code> sequence. Each entry has <code>source</code>, <code>version</code>, <code>commit</code> and <code>hash</code>; the resolver sorts by source. Commits must be full 40- or 64-character hexadecimal hashes; <code>hash</code> is <code>h1:</code> plus a base64 SHA-256 digest. A commit-valued version must equal the commit. Duplicate sources, unknown fields and multiple YAML documents are rejected. The hash covers the installed proto/configuration snapshot using Go's directory-hash algorithm. Internal file, directory/root and metadata aliases resolve from the pinned Git tree and are materialized under logical names; Git pointer targets must be relative and stay within that tree. Selected unsafe, dangling, cyclic or submodule-crossing inputs fail. Raw descendant submodules remain opaque skipped boundaries. Invalid unused auxiliary links are omitted. Buf filters select logical proto paths before hashing and installation; unrelated source, documentation and build files are omitted. Canonical module/Buf/EasyP configuration remains included. Explicit producer-policy fragments with arbitrary names are read from the pinned Git object source, including bounded aliases; commit, tree-path and blob identities are verified separately from the native snapshot hash. The sole v1 hash policy is h1/Hash1 over this snapshot. Cache identity includes source, commit and hash. Historical v0 archive reconstruction is used only by explicit migrate input verification.

The CLI resolves <code>EASYPPATH</code> once for a command that needs the cache (default <code>$HOME/.easyp</code>). <code>gitmodules.Cache</code> owns <code>&lt;EASYPPATH&gt;/v1/git</code>, source keys, temporary checkout names and installation paths. Installed snapshots live under its <code>modules/&lt;source-key&gt;/&lt;snapshot-key&gt;</code> layout, where the snapshot key hashes commit plus content hash; reusable bare object stores live under <code>objects/&lt;remote-key&gt;</code>, with OS locks for concurrent fetches. Source/commit bindings under <code>sources/</code> identify these stores for read-only policy access. Application callers request cached module metadata and its physical directory; they do not assemble cache paths.

<code>Cache.Install</code> verifies a snapshot on its first use by a cache handle, then reuses that successful verification and its file inventory within the command. The key includes source, commit, content hash and root selection. Installed snapshots are immutable for that lifetime; local replacements are never admitted to this cache. A new command creates a new handle and checks installed contents again. <code>Cache.VerifyCached</code> explicitly rechecks contents even on the same handle, without downloading or writing verification stamps; a failed check invalidates the remembered result.

A newly acquired snapshot is checked with the full <code>h1:</code> directory hash. On Darwin/Linux, an unchanged snapshot from a previous command can use a sidecar stamp keyed by the expected lock hash plus an inode/ctime metadata fingerprint; any metadata change forces the full directory hash again. Content changes remain detectable on the next command or explicit verification even when size and mtime are restored. Platforms without a strong change token keep the full-hash path on first use. Stamp hits first check the current snapshot selection policy. The stamp is an optimization of the per-user local cache, not an additional source of dependency identity. A completed, hashed snapshot produced during revision resolution is installed atomically and reused by the following install step; provisional root inspections cannot publish an incomplete snapshot.

The optional <code>Cache.SourceFiles</code> capability exposes a copy of the verified snapshot's regular-file inventory, including configuration markers needed for nested module boundaries. Dependency source discovery, global import-collision checks and module ownership use this inventory instead of walking the installed filesystem for each target. Generation shares one collision/ownership index across managed options and descriptor attribution. This does not limit collision detection to files reached by compilation.

Cached objects support shallow pinned-commit fetches with an advertised-history fallback; neither path substitutes HEAD for an unavailable pin. <code>Cache.Cached</code> reads installed metadata without downloading or rewriting module contents and requires prior verification. Git credentials and transport configuration remain the responsibility of system Git. Ordinary native source use does not require objects for unselected policies. Explicit <code>mod download</code> repairs missing policy object sources, preserving every reached pin in a shared repository; validation reports missing sources without fetching or writing.

<code>EASYP_PROXY</code>, when set to a host or <code>host:port</code>, replaces the host of Git remotes used to fetch dependencies. A module declared as <code>github.com/group/package</code> is cloned from <code>https://gitlab.com/group/package</code> when the variable is <code>gitlab.com</code>. Explicit <code>https</code> and <code>ssh</code> URLs keep their path and user; only the host changes, including a port supplied by the variable. Absolute local paths are unchanged. The published module identity, lock source, and content hash stay the original module path. An empty value disables substitution. <code>config.Config.LoadEnvironment</code> reads the variable into <code>Config.Proxy</code>; it is not an <code>easyp.yaml</code> field.

## Operations

Git commands and acquisition of object/install cache locks each have a default
five-minute limit. Set <code>EASYP_GIT_TIMEOUT=10m</code> to increase it; values
must be positive Go durations. Earlier caller deadlines and cancellation still
apply. A command timeout stops repository-candidate searches and the historical
fetch fallback, retaining the cancellation cause. This limit applies to each
operation, not to the entire dependency graph. On Unix, cancellation terminates
the Git process group; inherited output pipes also have a bounded cleanup wait.

With <code>easyp --debug migrate</code> or <code>easyp --debug mod tidy</code>,
dependency diagnostics identify source/revision, repository candidate, command,
snapshot materialization, source inspection, legacy archive proof and cache lock
phases. Start/finish records include status and elapsed time; inventories include
file counts and selected roots/filters. Slow phases report elapsed progress every
15 seconds at info level, including without <code>--debug</code>. While a nested
phase runs, its parent pauses periodic reporting. For example, a slow clone
reports the Git command once per interval. These messages do not indicate
retries or change source selection or dependency identity. Indexed tree and blob
metadata are reused within one immutable Git filesystem. Verified installed
snapshot inventories are reused within one command. Mutable local source
resolution remains uncached between calls. A walk resolves its local boundary
once; reusing descendant metadata is restricted to explicitly immutable views.

Deleting the old <code>easyp.lock</code> is not required for migration. Its absence
does not change an explicit <code>git_repo.url: repo@&lt;commit&gt;</code> pin.
Migration verifies retained and excluded historical archive files against that
same commit before checking the consumer's native import bindings. A filtered
native snapshot must never stand in for the complete historical archive.

| Command | Application operation | Behavior |
|---------|-----------------------|----------|
| <code>get &lt;module&gt;[@version\|@commit]</code> | <code>modules.Get</code> | Add/promote a direct requirement, resolve the graph and add transitive requirements |
| <code>mod tidy</code> | <code>modules.Tidy</code> | Resolve requirements, preserve versionless pins, repair verified consumer imports, validate proposed sources and commit source/manifest/lock together |
| <code>mod download</code> | <code>modules.Download</code> | Validate the lock against the manifest before installing exact locked contents |
| <code>mod update</code> | <code>modules.Update</code> | Refresh HEAD requirements and tagged requirements within the existing major version; retain explicit commit pins |
| <code>mod vendor</code> | <code>modules.Vendor</code> | Verify locked sources and copy their import paths into <code>easyp_vendor</code> |

Tidy/get/update preserve existing manifest comments while editing requirements.
<code>Get</code> adds/promotes the requested requirement as direct and records other derived
requirements as <code>// indirect</code>. <code>Update</code> resolves from explicit direct entries,
then classifies transitive requirements imported by root proto files as direct.
<code>Tidy</code> also classifies newly added transitive entries and promotes an existing
<code>// indirect</code> entry when a root proto directly imports it. The current
<code>augmentV1ManifestRequirements</code> checks existing derived entries instead of
skipping them, preserves their version spelling, and removes only the indirect
marker. Its regression case is <code>TestTidyPromotesIndirectWithoutChangingLock</code>
in <code>internal/modules/operations_test.go</code>.
Sources: <code>internal/modules/get.go</code>, <code>internal/modules/update.go</code>,
<code>internal/modules/operations.go</code>, <code>internal/modules/manifest_requirements.go</code>.

### Tidy import collisions

<code>mod tidy</code> checks consumer targets and their reachable import closure.
Duplicate import paths that are unused by that closure do not fail tidy. For a
used name, every allowed candidate must contain exactly the same proto bytes;
identical copies resolve as one logical source, and different contents fail with
the import name and conflicting paths before project writes. Comments count as
bytes, so descriptor or package equality alone is insufficient. No physical
proto file is deleted or deduplicated in the installed snapshots.

Consumer roots precede dependency roots; dependencies retain lock order and
each module's declared root order. Tidy validates all equal copies, including
noncanonical candidates, and rechecks their bytes, alias identities and used-name
membership before committing. Producer exclusions and module boundaries still
apply. Used-name rechecks bypass cached snapshot inventories so newly added
candidates remain observable after explicit cache verification. Verified
historical import repairs preserve the previous canonical owner
and physical source, so updating a noncanonical copy cannot rename another
producer's import. Local replacements use the same checks without writes.

Conflicting copies in an old lock may have been unused. If the current selected
modules prove that the unchanged logical name now has byte-identical candidates,
tidy keeps that name without using the ambiguous history as rename evidence.
This includes removal of the conflicting provider. An absent or conflicting
current name still cannot be repaired from ambiguous history; equal historical
copies retain their previous canonical owner and physical-source binding.

### Local effective graph

Only replacements in the main (consuming) module apply, including to required transitive modules. Dependency manifests contribute their requirements, but their replacements are ignored. A replacement alone never introduces a dependency; unused replacements are not read or downloaded. All relative replacement paths are based on the main manifest directory, even at transitive depths. Absolute paths work directly. A native replacement manifest must declare the replaced identity; missing directories and identity mismatches are contextual errors. Legacy metadata uses the existing roots/requirements adapter without executing dependency plugins or loading dependency generation policy.

<code>EnsureEffectiveGraph</code> reuses the existing version resolver with local metadata lookup. Local modules have no synthetic version, commit, hash or lock entry. Ordinary dependency cycles are deduplicated; contradictory local directory identities fail. Needed unreplaced modules reuse matching published revisions (or versionless pins) after <code>Cache.Install</code> verification. New fork requirements resolve through the real <code>Source.Fetch</code> interface and immutable-version guard, then install verified snapshots. Selection and roots remain in memory.

While the main manifest contains any replacements, every operation preserves existing <code>protobuf.lock</code> bytes and does not create a missing lock. No local source information or fork-only transitive graph is persisted there. This is an explicit EasyP lock invariant: <code>protobuf.lock</code> is not Go's <code>go.sum</code>, and this does not claim that Go never changes <code>go.sum</code> with replacements.

- <code>mod tidy</code> validates the effective graph/imports and installs needed remote snapshots without changing the manifest or lock.
- <code>get</code> can add/promote/change the explicitly requested requirement; <code>mod update</code> refreshes unreplaced direct requirements with the existing version rules. Replaced requirements need no remote fetch or version lookup. Neither command promotes fork-only transitives or writes a lock.
- <code>mod download</code> resolves and verifies only needed unreplaced snapshots, including new fork dependencies, without downloading replaced roots or unused published-lock entries.
- Generate (including selected dependencies and both descriptor modes), lint, ls-files and breaking use the same overlay. In-repository baseline replacements are mapped into the Git snapshot; external baseline replacements remain errors. A versionless remote dependency introduced by a historical fork requires a historical lock pin; current HEAD cannot stand in for the baseline.
- <code>mod vendor</code> snapshots the effective local and remote dependency sources into <code>easyp_vendor</code> without writing the shared lock. It is a local artifact, not proof of a reproducible published graph. Remove replacements and run <code>mod tidy</code> before publishing the manifest/lock.

When a consumer wraps one local native module and adds no requirements outside or stronger than its locked graph, the ordinary resolver may reuse its complete <code>protobuf.lock</code>. Every locked revision must be reachable and justified by the combined semantic, commit or versionless requirements; cache installation still checks each content hash. Local sources remain live, and <code>mod tidy</code> observes the replacement lock alongside its manifest. An absent lock or changed graph falls back to resolution; <code>mod update</code>, historical snapshots and explicit import-root hints do not take this shortcut. The consumer lock is never written by this optimization.

A pure-local graph works unpublished and offline without a lock. New remote requirements can require network access; matching published revisions and versionless pins use verified cache when available. Remote plugins retain their own network requirements. These overlay rules apply outside explicit frozen mode; <code>CI=true</code> alone does not change them.

Import checking parses root sources and their reachable dependency/embedded
imports, validates portable relative import paths, and reports the importing file.
Unresolved imports fail resolution with <code>cannot resolve imports</code>;
tidy does not infer a new Git module identity from an unknown proto import.
<code>modules.ErrLockedVersionChanged</code> protects an already locked semantic version
from silently changing commit/hash; explicit versionless updates still refresh
HEAD. See <code>internal/modules/immutable_versions.go</code> and [ERRORS.md](../ERRORS.md)
for the distinction between such errors and CLI exit classification.

The resolver accepts <code>Source.Fetch</code>, independent of Git/cache. It selects the highest required semantic version, treats versionless requirements as weak constraints, orders untagged commits by committer date (breaking same-second ties only via cached commit parent headers), and rejects incomparable same-second commits or tag/commit disagreement. It caches revision fetches within a resolution, rebuilds provisional HEAD edges when stronger requirements appear, and sorts resulting entries. <code>Update</code> additionally needs version enumeration; vendor and published download only need the cache contract; local-overlay download additionally uses Source when a new remote requirement needs resolution.

The Git adapter installs independent entries of a validated lock with at most eight workers. Normal resolution can also prepare independent known revisions concurrently through an optional source capability, then consume their metadata in the original request order. Weak versionless requests wait for stronger constraints; graph selection, root validation and BSR metadata callbacks remain serial. Generic sources and local replacement overlays retain serial fetch semantics. Snapshot and object-store locks still protect shared cache publication. Definite missing-repository or authentication failures skip the redundant full-history fetch of the same remote; other candidate repository URLs and valid historical-commit fallback remain supported.

## Frozen graph validation

Metadata-free module resolution may record canonical repository-snapshot-relative `roots` in
its lock entry. Native/Buf/legacy root metadata has priority, including an
authoritative default `.`. Missing roots can be inferred from uniquely consistent
import/source constraints inside that same declared module. External consumer or other-module imports never select its roots; they validate the resulting namespace. Explicit repeated
`get --import-root` hints are validated before acquisition and recorded after
pinned verification. Normal resolution uses a bounded provisional proto index
before strict selected-alias validation, then installs the final exact-commit
snapshot. Both serial and parallel inspections retain the Git objects locally
so finalizing the selected roots can reuse the commit without another network fetch.
Only marked provisional inspections can defer content-hash checks;
immutable commit/tag checks remain immediate and the final hash is checked before
installation/writes. Cache identity includes the canonical root selection so
warm verification in one namespace cannot authorize another. A module with no intrinsic evidence retains default `.` or uses an explicit checked hint.

An update introducing authoritative roots checks whether the prior fallback namespace changes, including a metadata-free default `.` omitted from the old lock. The old pinned metadata distinguishes that fallback from previously authoritative roots. Directory changes preserving protobuf filenames are valid; implicit get/update namespace shifts fail with old/new revisions, roots and renamed-import guidance before writes. After a manifest version change, tidy repairs uniquely verified consumer import bindings and commits source/manifest/lock together after proposed-byte validation. It never chooses roots from consumer code or upgrades versions itself. Ambiguous or missing imported bindings fail unchanged. An explicit matching `get --import-root <new-root> <source>@<new-version>` can adopt authority when imports are already adapted; the prior version can also remain pinned. See the [tidy import-renames design](../plans/2026-10-07-tidy-import-renames-design.md).

Frozen replays recorded fallback roots and never chooses a new namespace.
Generation module selectors and path/package filters remain separate from roots.
Ambiguous layouts, unsafe selected sources and metadata conflicts are errors
before consumer files are changed.

Explicit <code>--frozen</code> requires <code>protobuf.mod</code> and <code>protobuf.lock</code> for each selected native dependency graph, even for a module with no dependencies. An empty graph must have an empty lock. A plain source tree without a manifest fails with a missing-manifest diagnostic. Frozen mode is never inferred from CI environment variables. See [CLI flag placement](../CLI.md#frozen-dependency-mode).

All root replacement directives are forbidden, even when unused. Validation rejects them before opening replacement directories or accessing dependency caches/remotes. Dependency manifests still supply transitive requirements; dependency-local replacements remain ignored. The locked closure must satisfy direct and transitive requirements with no missing or stale entries. Malformed locks, incompatible versions/commits and unexpected graph entries fail instead of triggering resolution.

The frozen path does not call the version resolver, query HEAD or tags, or create/rewrite manifests and locks. Exact locked commits may be downloaded when absent from cache. First use by the command verifies the snapshot against the lock, using the Darwin/Linux metadata stamp where available and falling back to a full <code>h1:</code> check after a detected filesystem change. Later targets reuse that verified immutable snapshot within the same command. This permits reproducible dependency selection with a cold cache and does not imply offline execution. Existing Git credentials, transport configuration, and plugin network requirements still apply.

- <code>mod download</code> validates and installs the locked graph; <code>mod vendor</code> validates it before replacing vendor output.
- <code>mod tidy</code>, <code>get</code>, <code>mod update</code>, and <code>init</code> refuse frozen operation. <code>migrate</code>, including preview and interactive mode, is also rejected.
- Generation preflights every selected graph before any plugin runs. Explicit workspace-relative module paths use the selected module's manifest and lock; a generator-only directory needs no separate pair. Dependency identity selectors require the consumer manifest and lock, without requiring lock files inside downloaded dependencies. Unrelated projects are ignored and existing explicit/recursive selection rules remain unchanged.
- Lint retains effective policy/module grouping. Breaking uses the historical manifest and lock for its baseline, independently from the current module. Local-only <code>ls-files</code> output still requires frozen graph validation.

Run normal <code>mod tidy</code> after removing local replacements to prepare the shared lock, then commit the manifest and lock. Frozen success never certifies unpublished local overlays, and normal replacement/vendor semantics above remain unchanged.

## Metadata and imports

<code>module_config</code> handles dependency metadata in these forms:

- V1 <code>protobuf.mod</code>, including named nested manifests.
- Legacy EasyP <code>protobuf.mod</code> requirements and <code>easyp.yaml</code> inputs.
- Buf v1 workspace/module configs and Buf v2 module roots.
- No config: the repository directory is the default root.

Root config detection checks existence; parsing belongs to format-specific readers. Missing optional files are normal. Invalid files and filesystem errors are returned. Buf roots take precedence over legacy EasyP roots when both formats occur; legacy requirements are still extracted. Buf v2 <code>modules[].includes/excludes</code> and v1/v1beta1 <code>build.excludes</code> filter proto files without changing their import paths. In Buf v2 workspaces that declare at least one named module (<code>modules[].name</code>), only named (published) modules are exported as dependency roots so local-only examples or test directories do not collide with consumer imports; workspaces with only unnamed modules retain every declared module root. All paths are relative to the declaring <code>buf.yaml</code>; nested v1 workspace configs are rebased to the repository. A file selected by any of the selected Buf modules remains available.

Buf <code>deps</code> in Git dependencies are passed to <code>modules.BSRResolver</code>. The current <code>bsr.StaticResolver</code> uses an explicit table of fixed Git compatibility snapshots. Its output is the existing <code>v1.Requirement</code>; the dependency graph, Git acquisition, import checks and indirect requirement editing keep their existing paths. Native <code>protobuf.mod</code> takes precedence over Buf metadata. Direct BSR requirements in a consumer's <code>protobuf.mod</code> are not supported.

### BSR compatibility snapshots

The Buf adapter reads v1/v1beta1/v2 <code>buf.yaml</code> and optional <code>buf.lock</code>, including configs in v1 workspaces. It preserves the BSR identity, requested reference, locked BSR commit/digest and declaring config path. All locked transitive BSR dependencies participate. Self-dependencies and intra-workspace sibling references matching the repository's own declared BSR module names (<code>name</code> in v1/v1beta1, <code>modules[].name</code> in v2, or member configs in <code>buf.work.yaml</code>) are omitted after metadata validation. Identical declarations are deduplicated; conflicting references, invalid pins and external declarations missing from an existing Buf lock fail before manifest/lock updates. Unknown BSR modules without a mapping in the resolver emit a warning and are recorded in <code>protobuf.lock</code> with <code>resolution: unresolved</code> (and no <code>git</code> target) instead of failing fetch; no repository is guessed. If any consumer-reachable import actually requires a file from an unresolved BSR module and no explicit Git <code>require</code> supplies it, import validation fails and lists the skipped BSR modules.

| BSR module | Git module | Fixed Git revision |
|---|---|---|
| <code>buf.build/googleapis/googleapis</code> | <code>github.com/googleapis/googleapis</code> | <code>03a91044136a014466d4293eb1fe91f2b02075d2</code> |
| <code>buf.build/grpc-ecosystem/grpc-gateway</code> | <code>github.com/grpc-ecosystem/grpc-gateway</code> | <code>v2.31.0+incompatible</code> |
| <code>buf.build/mercari/grpc-federation</code> | <code>github.com/mercari/grpc-federation</code> | <code>v1.27.0</code> |
| <code>buf.build/envoyproxy/protoc-gen-validate</code> | <code>github.com/envoyproxy/protoc-gen-validate</code> | <code>v1.3.3</code> |
| <code>buf.build/bufbuild/protovalidate</code> | <code>github.com/bufbuild/protovalidate</code> | <code>v1.3.0</code> |
| <code>buf.build/temporalio/nexus-annotations</code> | <code>github.com/nexus-rpc/nexus-proto-annotations</code> | <code>v0.1.0</code> |

grpc-gateway v2.26.1/v2.31.0 and grpc-federation v1.24.0/v1.27.0 declare only the Googleapis BSR dependency. Their BSR commits differ, and this backend deliberately selects the same tested Googleapis snapshot. It does **not** prove equivalence with a BSR reference or verify the BSR digest. The CLI reports this limitation when resolving; the parent Git entry records it as <code>resolution: compatibility_snapshot</code>:

~~~yaml
# Inside the requiring Git module's protobuf.lock entry:
bsr:
  - dependency:
      module: buf.build/googleapis/googleapis
      commit: 62f35d8aed1149c291d606d958a7ce32
      config: buf.yaml
    git:
      module: github.com/googleapis/googleapis
      version: 03a91044136a014466d4293eb1fe91f2b02075d2
    resolution: compatibility_snapshot
~~~

The usual Git lock entry and verified <code>h1:</code> hash still pin the installed source. Frozen and cached operations verify the original Buf metadata against the recorded bindings and reuse their Git targets without calling the BSR backend. Locks created before this feature must be regenerated with <code>easyp mod tidy</code> if a dependency contains BSR declarations. Git tags remain subject to the existing immutable-version guard.

The backend is wired in [internal/api/mod_v1_cache.go](../../internal/api/mod_v1_cache.go) through <code>gitmodules.NewWithBSRResolver</code>. A future EasyP Service implementation replaces <code>bsr.StaticResolver</code> there and implements the same <code>modules.BSRResolver</code>; it need not change the dependency graph. The temporary backend has no BSR API requests, Buf executable dependency, HTTP client, implicit latest or universal BSR-to-Git inference. Other BSR revisions can require features absent from the compatibility snapshot. When separate manifests require different untagged Git commits for the same module, EasyP orders them by UTC committer date (breaking same-second ties only via cached commit parent headers); incomparable same-second commits or tag/commit disagreement retain the existing conflict diagnostic.

A nested module root <code>proto</code> becomes <code>&lt;checkout&gt;/&lt;module-directory&gt;/proto</code>. A file below that root is imported without either physical prefix. <code>modules.SourceRoots</code> preserves module identity for managed selectors. Common import paths in different physical roots follow the strict collision check, except for tidy's reachable comparison above.

Generation, lint, breaking and module operations share source ownership and root rules. Tidy has its own reachable collision check; generation, lint, breaking, download, get/update, vendor and frozen checks retain strict namespace validation. Source traversal excludes hidden directories, vendored output and nested-module boundaries via <code>internal/core/path_helpers/v1_source.go</code>. Config discovery and policy inheritance use their own traversal rules.

## Persistence guarantees

Manifest/lock updates are coordinated by <code>writeV1ResolvedFiles</code>. If lock replacement fails after a manifest change, the original manifest is restored; any restoration failure is returned with the original error. Each individual file uses a temporary file and rename. There is no atomic transaction or crash-recovery guarantee for the pair.

Vendor output is built in a temporary directory before replacing the current output; replacement failure attempts to restore the previous vendor directory. Temporary checkout and staging directories are cleaned up by their owners.

## Tests

Pure resolver tests cover semver selection, commits, versionless pins, repeated visits, cancellation and source errors. Filesystem tests cover manifest preservation, stale-lock rejection before installation, and vendor staging. Local-Git integration tests retain nested-module, hash, tag/HEAD and command coverage. Generation tests use explicit directories/cache values instead of process-wide cwd/env changes.

## Producer-policy dependencies

Shared policies use the same declared identities and exact locked snapshots. <code>extends</code> never infers a Git repository or duplicates a dependency version. See [policy-extends](policy-extends.md). Validation only inspects already cached, verified contents; execution can install an existing locked commit.


## Selective snapshot transition during nightly development

The unreleased v1 snapshot contains proto files and canonical dependency/policy/
generation metadata. Git directory/mode discovery does not read unrelated file
bodies. Referenced policy fragments are loaded on demand from the exact locked
commit and remain inside the actual module's policy boundary. Local replacements
retain their existing filesystem and policy behavior.

Locks made by an earlier nightly that hashed unrelated files must be regenerated
with the updated CLI: move the old <code>protobuf.lock</code> to a backup first,
then run <code>easyp mod tidy</code>. Tidy retains immutable-hash checks and does
not silently rewrite a mismatching old lock. There is no legacy v1 hash namespace
or fallback. An actual
v0 lock digest is independently verified against the original pinned tree/archive
during migration; absent v0 digests do not trigger whole-repository hashes.
