<!-- generated: 2026-09-30, template: cli.md -->

# EasyP CLI

## Overview

EasyP is a Protocol Buffers CLI for linting, compatibility checks, code generation, and Git-based dependency management. The entry point is [cmd/easyp/main.go](../cmd/easyp/main.go); handlers use <code>urfave/cli/v2</code> and implement [api.Handler](../internal/api/interface.go).

Build a local binary and run the usual checks from a configured project:

~~~bash
go build -o easyp ./cmd/easyp
easyp lint --path .
easyp generate
~~~

The native v1 files have separate roles: <code>protobuf.mod</code> declares module identity, roots, and dependencies; <code>protobuf.lock</code> records resolved Git dependencies; <code>easyp.yaml</code> defines producer lint/breaking policy; <code>easyp.gen.yaml</code> defines consumer generation. Legacy configuration requires explicit migration.

## Command Tree

These handlers and aliases are registered by the application:

~~~text
easyp
├── build                            Compile proto files and optionally export a FileDescriptorSet
├── lint (l)                         Lint Protocol Buffer files
├── generate (g)                     Generate selected consumer projects
├── breaking                         Check API compatibility against Git
├── format                           Format .proto files like buf format
├── get                              Add or promote a direct Git module requirement
├── mod (m)                          Manage protobuf.mod / protobuf.lock
│   ├── download                     Install the exact locked dependencies
│   ├── update                       Update compatible versions / versionless HEAD
│   ├── tidy                         Resolve requirements and repair verified imports
│   └── vendor                       Copy locked sources into easyp_vendor
├── init (i)                         Initialize the three v1 project files
├── migrate                          Preview or apply v0-to-v1 migration
├── ls-files (ls)                    List module sources and reachable imports
├── validate-config (validate)       Validate one file or a directory tree
├── schema-gen                       Generate six v1 JSON Schema artifacts
└── completion
    ├── bash                         Print Bash completion script
    └── zsh                          Print Zsh completion script
~~~

The framework also provides help and <code>--version</code>; there is no registered standalone <code>version</code> command.

## Global Flags

| Flag | Type | Default | Environment variable | Meaning |
|---|---|---|---|---|
| <code>--debug</code>, <code>-d</code> | bool | <code>false</code> | <code>EASYP_DEBUG</code> | Enable debug logs. |
| <code>--format</code>, <code>-f</code> | enum | <code>text</code> in flag definition | <code>EASYP_FORMAT</code> | Select <code>text</code> or <code>json</code> for commands supporting structured output. |
| <code>--frozen</code> | bool | <code>false</code> | — | Require the selected native manifest and locked graph without dependency re-resolution or manifest/lock writes. |
| <code>--version</code> | bool | <code>false</code> | — | Framework version output from <code>internal/version</code>. |
| <code>--help</code> | bool | <code>false</code> | — | Framework help. |

The application registers debug, format, and frozen; their definitions are in [internal/flags/flags.go](../internal/flags/flags.go) and [frozen.go](../internal/flags/frozen.go). Put global flags before the command; <code>ls-files</code> and <code>validate-config</code> also register format locally. There is no global configuration selector: <code>lint</code>, <code>breaking</code>, <code>generate</code> and <code>validate-config</code> each register a command-local <code>--config</code>, described in [Configuration and Command Context](#configuration-and-command-context). <code>flags.GetFormat</code> in [internal/flags/format.go](../internal/flags/format.go) selects the nearest explicitly set format, including an explicit global or environment value. Without an explicit selection, lint/breaking use text and ls-files/validate-config use JSON.

## Frozen dependency mode

<code>--frozen</code> is explicit and defaults to false; <code>CI=true</code> never enables it. Put it before the command, or directly on <code>build</code>, <code>generate</code>, <code>lint</code>, <code>breaking</code>, <code>ls-files</code>, <code>get</code>, <code>init</code>, or <code>migrate</code>. Module commands accept it on <code>mod</code> or its <code>download</code>, <code>tidy</code>, <code>vendor</code>, and <code>update</code> subcommands. A true value anywhere in the command lineage enables frozen mode; a child <code>--frozen=false</code> cannot disable a parent's true value.

~~~bash
easyp --frozen build
easyp build --frozen -o api.pb
easyp --frozen generate
easyp generate --frozen --project services/backend
easyp mod --frozen download
easyp mod download --frozen
easyp lint --frozen --path proto
easyp breaking --frozen --against main
easyp ls-files --frozen
~~~

Every selected native module whose dependency graph is used must have both <code>protobuf.mod</code> and <code>protobuf.lock</code>, including an empty lock for a module with no dependencies. Plain source directories without a manifest are rejected. All root <code>replace</code> directives, including unused entries, are rejected before accessing their targets or fetching dependencies. The shared validation checks direct and transitive requirements against the lock and rejects missing, invalid, incomplete, or stale graphs.

Frozen operations preserve manifest and lock bytes and do not resolve dependency versions, query HEAD/tags, or update requirements. They may fill the cache using exact locked commits and verify content hashes on both cold and warm caches. Frozen mode is not offline; cache fills and configured remote plugins can require network access.

<code>mod download</code> validates and installs the locked graph. <code>mod vendor</code> validates it before copying sources into <code>easyp_vendor</code>. <code>mod tidy</code>, <code>get</code>, <code>mod update</code>, and <code>init</code> refuse frozen execution; <code>migrate</code> also refuses it, including preview and interactive mode. Prepare or refresh the manifest/lock explicitly outside frozen mode.

Generation validates every selected graph before any plugin executes, including descriptor-only runs. An explicit workspace-relative module path uses that module's manifest and lock; a directory containing only <code>easyp.gen.yaml</code> does not need a separate pair. For example, <code>backend/easyp.gen.yaml</code> selecting <code>proto/user</code> validates <code>proto/user/protobuf.mod</code> and <code>proto/user/protobuf.lock</code>. A dependency selected by identity still requires its consumer's manifest and lock, and does not need its own lock inside the downloaded directory. Unselected projects are ignored; frozen does not broaden <code>--project</code> or <code>--all</code> selection or change their plugin authorization. Lint keeps effective policy scoping. Breaking validates current and historical graphs with their own manifests and locks; the baseline never borrows the current lock. <code>ls-files --include-imports=false</code> still enforces frozen graph validation even though it lists only local files.

## Commands Reference

### <code>easyp build [flags]</code>

Compiles a producer protobuf module (or plain directory) via the embedded compiler without requiring <code>easyp.gen.yaml</code>, running generation plugins, or applying consumer managed-mode rewrites. Positional arguments are rejected; use flags to select directories or source filters. Handler: [internal/api/build.go](../internal/api/build.go); core logic: [internal/build/build.go](../internal/build/build.go).

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--dir</code> | string | nearest ancestor <code>protobuf.mod</code> or cwd | Module or plain source directory to build; when explicit, does not climb to ancestor manifests. |
| <code>--output</code>, <code>-o</code> | string | empty (compile-only) | Destination path for the serialized <code>FileDescriptorSet</code>, or <code>-</code> for stdout. |
| <code>--output-format</code> | string | inferred from <code>--output</code> extension (<code>binpb</code> default) | Output format: <code>binpb</code>, <code>json</code>, or <code>txtpb</code>. Requires <code>--output</code>. |
| <code>--compression</code> | string | inferred from <code>.gz</code> suffix (<code>none</code> default) | Output compression: <code>none</code> or <code>gzip</code>. Requires <code>--output</code>. |
| <code>--exclude-imports</code> | bool | <code>false</code> | Exclude transitive dependencies and well-known types from the emitted descriptor set (included by default for self-contained artifacts). |
| <code>--exclude-source-info</code> | bool | <code>false</code> | Omit <code>SourceCodeInfo</code> (comments and source locations) from the compiled descriptors. |
| <code>--path</code>, <code>-p</code> | repeatable string | all module sources | Restrict targets to canonical module-relative file or directory paths. |
| <code>--package</code> | repeatable string | all module packages | Restrict targets to exact protobuf package names. |
| <code>--frozen</code> | bool | <code>false</code> | Require native <code>protobuf.mod</code> and <code>protobuf.lock</code> without <code>replace</code> directives or resolution. |

~~~bash
easyp build
easyp build --frozen -o dist/api.pb
easyp build --exclude-source-info -o dist/api.min.pb.gz
easyp build --output-format json -o - | jq '.file[].name'
easyp build --path proto/public --package acme.public.v1 -o dist/public.pb
~~~

Unlike <code>easyp generate --descriptor_set_out</code> (which exports consumer-transformed descriptors alongside configured plugins), <code>easyp build</code> exports the producer's canonical contract descriptors and includes transitive imports by default. Binary (<code>binpb</code>), compact JSON (<code>json</code>), and gzip outputs are byte-deterministic; <code>json</code> and <code>txtpb</code> decode custom option extensions from the full compiled graph so custom options are preserved even with <code>--exclude-imports</code>. Compilation errors, missing imports, unmatched filters, and frozen violations exit with status <code>2</code>.

### <code>easyp lint [flags]</code>

Lints sources with the effective v1 policy. Flags come from [internal/api/lint.go](../internal/api/lint.go).

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--config</code> | string file path | policy discovery | Select a policy file instead of discovering <code>easyp.yaml</code>. |
| <code>--path</code>, <code>-p</code> | string | <code>.</code> | Source path relative to the operation root. The definition is marked required but its default is already marked set, so an explicit argument is optional. |
| <code>--root</code>, <code>-r</code> | string | selected policy's directory | Override the operation root; a relative value is resolved from the working directory. |

~~~bash
easyp lint --config strict.easyp.yaml
easyp lint --path proto
easyp --format json lint --path api
~~~

Policy discovery starts at the working directory or the explicit root; see Configuration below. Descendant policies apply to their sources. Module roots and native module dependencies provide imports. Findings go to stdout: text uses <code>path:line:column:source message (rule)</code>; JSON emits one issue object per line, rather than one array.

### <code>easyp generate [flags]</code>

Generates according to the selected <code>easyp.gen.yaml</code> files. [internal/api/generate.go](../internal/api/generate.go) registers these generation flags, plus the shared <code>--frozen</code> flag:

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--config</code> | string file path | automatic discovery | Select one native generation file with any name; relative paths start at the working directory. Exclusive with <code>--project</code> and <code>--all</code>. |
| <code>--project</code> | repeatable string | nearest ancestor generator | Select a consumer project directory containing <code>easyp.gen.yaml</code>; relative paths start at the working directory. |
| <code>--all</code> | bool | <code>false</code> | Recursively select generation projects below the working directory; exclusive with <code>--project</code>. |
| <code>--workspace</code> | string | discovered workspace boundary | Set the root for repository-relative module selectors and bounded ancestor lookup; it must contain the working directory. |
| <code>--descriptor_set_out</code> | string | empty | Write one combined binary <code>FileDescriptorSet</code>. |
| <code>--descriptor_set_out_dir</code> | string | empty | Write one binary descriptor set per selected project/module; exclusive with <code>--descriptor_set_out</code>. |
| <code>--include_imports</code> | bool | <code>false</code> | Include transitive dependencies in exported descriptor sets. |

~~~bash
easyp generate
easyp generate --config private.easyp.gen.yaml
easyp generate --config public.easyp.gen.yaml
easyp generate --project services/backend --project services/frontend
easyp generate --all --descriptor_set_out_dir descriptors --include_imports
easyp generate --project services/backend --descriptor_set_out descriptors.pb
~~~

Automatic selection finds the nearest ancestor generator within the workspace boundary. It does not recursively execute all generators; use <code>--all</code> for that. Recursive discovery skips hidden directories, <code>easyp_vendor</code>, <code>node_modules</code>, and nested Git repositories. This command has no <code>--path</code>, <code>--root</code>, or <code>EASYP_ROOT_GENERATE_PATH</code> input.

<code>--config</code> selects exactly one file within the workspace, including
an absolute path. Missing or invalid files fail without falling back to
<code>easyp.gen.yaml</code>. Logical config paths are retained for output/module
coordinates; metadata aliases cannot escape the selected workspace boundary.
Selecting a named file leaves source and output rules unchanged: colocated
profiles need no path adjustments, output directories are relative to the
selected file, and module paths keep their module/workspace coordinates.
Options still inherit only from canonical <code>easyp.gen.yaml</code> files in
ancestor directories; a canonical sibling is an independent profile.

Generation targets come from <code>inputs.modules</code>, or from the local module enclosing the selected generator when the list is empty. Native <code>protobuf.mod</code> supplies roots and dependencies; <code>generate.inputs</code> is removed. Plugin output directories are relative to the generator file. Relative descriptor destinations are relative to the working directory. Export still runs configured plugins; an empty plugin list permits descriptor-only export.

All selected descriptor graphs are prepared before plugin execution. A single combined export rejects conflicting definitions with the same import path; separate per-project/module exports retain independent graphs. See [descriptor exports](config/descriptor-export.md) for stable filenames and output guarantees, and the implementations in [internal/generation/discovery.go](../internal/generation/discovery.go), [selection.go](../internal/generation/selection.go), and [descriptor_set.go](../internal/generation/descriptor_set.go).

### <code>easyp breaking [flags]</code>

Checks compatibility against a Git revision. Flags and exit handling are in [internal/api/breaking_check.go](../internal/api/breaking_check.go).

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--config</code> | string file path | policy discovery | Select a policy file instead of discovering <code>easyp.yaml</code>. |
| <code>--path</code>, <code>-p</code> | string | <code>.</code> | Source path relative to the operation root; shares lint's already-set default. |
| <code>--against</code> | string | <code>master</code> fallback | Explicit Git ref overrides <code>breaking.baseline</code>; an explicitly empty value is an error. |
| <code>--root</code>, <code>-r</code> | string | selected policy's directory | Override the operation root. |

~~~bash
easyp breaking --path proto --against main
easyp --format json breaking --against HEAD~1
~~~

Without an explicit <code>--against</code>, the effective policy's <code>breaking.baseline</code> wins, with an optional <code>git:</code> prefix removed; only an empty baseline falls back to <code>master</code>. Nonempty policy baselines accept a raw Git ref or <code>git:&lt;ref&gt;</code>, matching the CLI flag. The v0 <code>breaking_check.against_git_ref</code> YAML key is obsolete. Findings use lint's text/JSON formats.

Current and baseline sources use their own module manifests and locks. Descendant policies and <code>breaking.ignore</code> are evaluated with policy ownership; ignore paths are relative to the policy file. Explicit FILE/PACKAGE/WIRE_JSON/WIRE profiles compare linked descriptors; omitted or empty categories default to FILE for v1 policies. See [breaking-profiles.md](config/breaking-profiles.md). <code>breaking.ignore_unstable</code> is supported. Section-scoped <code>extends</code> uses bounded local policies or verified consumer dependencies. See [internal/api/breaking_v1.go](../internal/api/breaking_v1.go), [breaking_scope.go](../internal/api/breaking_scope.go), and [breaking_ignore.go](../internal/api/breaking_ignore.go).

### <code>easyp format [flags] [path]</code>

Formats <code>.proto</code> files byte for byte like <code>buf format</code> of the reference version, except for the deviations below. The reference is buf v1.75.0 with protocompile commit <code>56248e8</code>, pinned with per-platform checksums in [internal/format/reference/reference.json](../internal/format/reference/reference.json); changing it is a dedicated change that regenerates the compatibility corpus (<code>task format:reference</code>). No configuration, <code>protobuf.mod</code>, <code>protobuf.lock</code> or network access is used; imports are not resolved. Flags come from [internal/api/format.go](../internal/api/format.go); the formatter is [internal/format](../internal/format).

The path is a directory or a <code>.proto</code> file; without one, the working directory is formatted. Results go to stdout, concatenated in path order. Every selected file is formatted before anything is written, so a formatting error (a syntax error or a source loss) leaves all files untouched and prints nothing to stdout. Writes are not transactional: a write error or an interrupt keeps the files written before it.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--diff</code>, <code>-d</code> | bool | <code>false</code> | Print a unified diff of the changed files instead of the formatted files; with <code>--write</code> or <code>--output</code> the files are written as well. Runs the system <code>diff -u</code>, like buf. |
| <code>--write</code>, <code>-w</code> | bool | <code>false</code> | Rewrite changed files in place, keeping their mode; already formatted files are not touched. Cannot be combined with <code>--output</code> other than <code>-</code>. |
| <code>--output</code>, <code>-o</code> | string | <code>-</code> | <code>-</code> is stdout; a path ending in <code>.proto</code> receives all files concatenated; any other path is a directory that receives the files at their paths relative to the input. |
| <code>--exit-code</code> | bool | <code>false</code> | Exit with 1 if any file was not already formatted; output is still produced. |
| <code>--path</code> | string list | none | Limit a directory input to these files or directories, relative to the working directory; repeatable or comma-separated. |
| <code>--exclude-path</code> | string list | none | Exclude these files or directories from a directory input; repeatable or comma-separated. |
| <code>--disable-symlinks</code> | bool | <code>false</code> | Do not follow symlinks, neither when selecting files nor when writing them (deviation 10). |
| <code>--stdin-filepath</code> | string | none | Format one file read from stdin; the path is used only in messages and diff headers and must end in <code>.proto</code>. Cannot be combined with a path argument, <code>--write</code>, <code>--output</code>, <code>--path</code> or <code>--exclude-path</code>. |

~~~bash
easyp format                      # print the formatted files of the current directory
easyp format -w                   # rewrite unformatted files in place
easyp format -d --exit-code api   # CI check: print a diff and exit 1 if anything changes
easyp format --stdin-filepath a.proto < a.proto
~~~

Deviations from buf, all intentional:

1. **File selection.** Without an explicit path, it skips <code>easyp_vendor</code>, <code>node_modules</code>, hidden directories and nested Git repositories, as other EasyP commands do. Hidden <code>.proto</code> files (e.g. <code>.foo.proto</code>) outside skipped directories are formatted, as in buf. A symlink to a file or directory that lies in a skipped directory is skipped too, also outside the working directory: every directory of the resolved target below the deepest directory it shares with the working directory is checked. <code>--path</code> can still name a skipped directory, and an explicit path argument is walked exactly like buf walks it.
2. **No source loss.** It never loses source: if formatting a file with syntax errors would drop an identifier, keyword, number or string, it fails with exit 2 and leaves the file untouched. buf ≥ v1.71.0 drops such code and exits 0, for example the body of <code>mesage Bad { ... }</code>. EasyP prints <code>Failure: path:line:col:formatting would drop "x" after a syntax error; fix the syntax error first</code> at the first lost token.
3. **Parse error text.** For files buf rejects, it matches the <code>Failure:</code> prefix and the file:line:column of the first error; the message text is EasyP's own. EasyP prints one line (byte columns); buf prints every diagnostic. As in buf, if any file fails, nothing is printed or written for the other files.
4. **Exit codes.** Exit codes follow EasyP's contract shared by all commands since v1.0: 0 success, 1 when <code>--exit-code</code> finds unformatted files (buf: 100), 2 for parse and other errors (buf: 1), 130 on interrupt. An interrupt wins over any other error and stops before the next file is written; files written before it stay, as writes are not transactional.
5. **Diff program.** It runs the system <code>diff</code> only for <code>-d</code> and only when a file changes. buf runs <code>diff</code> in every mode, so without <code>diff</code> in PATH plain <code>buf format</code>, <code>-w</code> and <code>--exit-code</code> fail on unformatted files. Without it, <code>-d</code> fails with <code>Failure: exec: "diff": executable file not found in $PATH</code> (<code>%PATH%</code> on Windows; buf's message) and exit 2. On Windows <code>-d</code> also needs a <code>diff</code> in <code>PATH</code>, for example from Git for Windows.
6. **Option names with spaces or comments.** Option names written with spaces or comments (<code>option ( foo . baz ) = 2</code>) are sorted by their canonical printed name. buf sorts by a key that drops the parenthesised part and then prints the name without spaces, so formatting buf's output reorders the header again; EasyP's output is idempotent. The sort key is the printed name without its comments (<code>(foo.baz)</code>). Whether a name sorts this way depends only on the name itself, also in files with syntax errors elsewhere: a well-formed name sorts by its printed form, and a name that is itself malformed (for example with unclosed parentheses) sorts as in buf.
7. **Comments next to a separator.** Comments next to a separator in a message literal are kept: a comment on its own line before an omitted <code>,</code>, or an inline comment before an explicit <code>,</code>/<code>;</code> (<code>{ a: 1 /*c*/; b: 2 }</code>). buf drops them. EasyP prints the separator's comments, each on its own line, before the next field (also for <code>;</code> and for comments on the value's line).
8. **<code>=</code> in message literals.** A message-literal field written with <code>=</code> keeps a space on both sides: <code>{a = 1}</code>. buf prints <code>{a= 1}</code>.
9. **Compound import paths.** A compound import path (<code>import "b" ".proto";</code>) stays on one line. buf breaks it across lines. The strings are one space apart, the flat form of the line breaks buf puts between adjacent strings elsewhere; comments between them stay inline, <code>//</code> ones rewritten to <code>/* */</code>.
10. **Symlinks with <code>--disable-symlinks</code>.** With <code>--disable-symlinks</code>, an explicit path is refused when any directory on the way to the file is a symlink, not only its direct parent; buf formats <code>alias/sub/f.proto</code> through a symlinked <code>alias</code> and can rewrite a file outside the chosen tree. The directories on the way are those below the working directory for a path inside it, and every directory of the absolute path, from the filesystem root, for a path outside it (each checked without following it), so on macOS <code>/tmp/a.proto</code> is refused because <code>/tmp</code> is a symlink. EasyP prints <code>Failure: Module "path: "&lt;dir&gt;"" had no .proto files</code>, exits 2 and writes nothing, as buf does for a symlinked direct parent. Output paths are checked too: before anything is written, every file that <code>-w</code>, <code>-o &lt;file&gt;.proto</code> or <code>-o &lt;dir&gt;</code> would write is refused when it or a directory on the way to it, determined the same way, is a symlink. EasyP then prints <code>Failure: cannot write "&lt;path&gt;" through a symlink with --disable-symlinks</code>, exits 2 and writes nothing; buf writes through the link, so <code>-o out src</code> with <code>out/a.proto -&gt; ../other/x.proto</code> rewrites <code>other/x.proto</code>. Without <code>--disable-symlinks</code> output paths are written through symlinks, as in buf.

Deviations 6–9 are buf defects: EasyP does not reproduce them, so on those inputs its output differs from buf's. The corpus keeps buf's output for each such case next to EasyP's hand-reviewed expected output in [internal/format/testdata/deviations](../internal/format/testdata/deviations); a test fails when buf stops showing the defect, so the deviation can be dropped.

Formatting is idempotent for files without syntax errors: formatting the output again changes nothing. A file with syntax errors that still formats is printed exactly like buf except for deviations 6–9, even where buf itself is not idempotent (for <code>A A=/**/&lt;</code> buf adds another <code>/**/</code> on every run). The option order of deviation 6 is idempotent in every file.

Known differences that are not part of the output contract:

- Usage errors (unknown or malformed flags, more than one path, bad flag combinations, <code>--path</code> outside the input, unreadable paths) print one <code>Failure: &lt;message&gt;</code> line in EasyP's wording and nothing on stdout, with exit 2; buf's usage text and exact messages are not reproduced.
- Control characters in a failure message, such as a line break in a path, are escaped (<code>\n</code>) so that the failure stays on one line.
- Flags must come before the path argument (<code>easyp format -w dir</code>), like every EasyP command.
- An explicitly given symlinked <code>.proto</code> file is always formatted; buf may skip it when another symlink already reached the same target.

Not supported: buf configuration files (<code>buf.yaml</code>, <code>buf.work.yaml</code>) are ignored; BSR modules, Git and archive inputs, <code>--config</code>, <code>--deprecate</code> and <code>--error-format</code> are not supported. <code>-d</code> headers carry the timestamps of temporary files in the platform <code>diff</code> format, as in buf.

Compatibility is enforced by tests against the pinned buf binary (corpus in [internal/format/testdata/compat](../internal/format/testdata/compat), CLI comparisons in [cmd/easyp](../cmd/easyp)). Performance is measured by [scripts/bench-format.sh](../scripts/bench-format.sh), not in CI; results are in [docs/benchmarks/format.md](../docs/benchmarks/format.md).

### <code>easyp get &lt;module&gt;[@version|@tag|@commit]</code>

Adds a new direct requirement or promotes an existing indirect requirement, then resolves its transitive dependencies and writes <code>protobuf.mod</code> and <code>protobuf.lock</code>. Exactly one positional module argument is required; the shared <code>--frozen</code> flag is registered in [internal/api/get_v1.go](../internal/api/get_v1.go).

An explicit query accepts a semantic version, named Git tag or full Git commit. Named tags are resolved into full commit pins in the manifest and lock; a branch name is not a tag. Module identities use Go major suffixes: v0/v1 are unsuffixed, v2+ uses matching <code>/vN</code>. For unsuffixed legacy repositories, get automatically marks verified pre-native v2+ releases with <code>+incompatible</code>; it cannot bypass a native manifest. See [major versions and Git mapping](config/dependency.md#major-versions-and-git-mapping). A new requirement without a suffix resolves Git HEAD. Repeating an existing requirement without a suffix preserves its specified version. Module lookup starts at the working directory and searches upward within the workspace.

~~~bash
easyp get github.com/googleapis/googleapis
easyp get github.com/googleapis/googleapis@common-protos-1_3_1
easyp get github.com/acme/contracts@v1.2.3
~~~

Repeatable <code>--import-root</code> provides checked dependency-source directory
hints for this dependency's import-root resolution. Validate canonical roots
before cache access or named-tag lookup. Authoritative dependency metadata keeps
priority; otherwise verified fallback roots become <code>modules[].roots</code>
in <code>protobuf.lock</code>. For example:

~~~bash
easyp get --import-root api/svc/v1 gitlab/products/svc
~~~

For fetched Git modules, hint coordinates start at the pinned repository
snapshot. A nested <code>repo/sub/protobuf.mod</code> with <code>roots proto</code>
is checked with <code>--import-root sub/proto</code>. Local replacement hints
start at the replacement directory. Producer manifests retain their own
manifest-relative roots; the Git adapter rebases those paths into its snapshot.

Generation selects the required module separately through
<code>inputs.modules</code>; path/package filters do not change import roots.

### <code>easyp mod &lt;subcommand&gt;</code>

The <code>mod</code> parent and all four subcommands accept <code>--frozen</code>. They use the nearest ancestor <code>protobuf.mod</code> found within the workspace, not a YAML dependency list or an unconditional current-directory root. Registration is in [internal/api/mod.go](../internal/api/mod.go); lookup is in [module_root.go](../internal/api/module_root.go).

| Subcommand | Behavior |
|---|---|
| <code>download</code> | Read the existing lock, validate remote requirements against it, and install/verify its exact pinned dependencies in the cache. A missing lock reports that tidy is required. |
| <code>update</code> | Advance tagged requirements within their current major version, refresh versionless requirements to HEAD, retain explicit commit pins, and rewrite manifest/lock resolution. Stable versions skip prerelease upgrades. |
| <code>tidy</code> | Resolve declared and transitive requirements, repair uniquely verified consumer import bindings after namespace changes, check the proposed source, update direct/indirect requirements, and commit source/manifest/lock together. Existing versionless pins are preserved; tidy does not upgrade versions by itself. |
| <code>vendor</code> | Copy verified locked dependency proto files into <code>easyp_vendor</code>, replacing that directory through staging/backup handling. |

~~~bash
easyp mod tidy
easyp mod download
easyp mod update
easyp mod vendor
~~~

After changing a requirement's revision in <code>protobuf.mod</code>, tidy can
repair import literals using verified old/new pinned source bindings. It preserves
comments, line endings, unrelated strings and internal aliases, validates the
proposed bytes before writes, then reports committed renames. Ambiguous or
deleted imported sources fail with guidance. Dependency and cached sources are
never edited. Review generation selectors and SDK output paths separately. See
[checked tidy import renames](plans/2026-10-07-tidy-import-renames-design.md).

Outside frozen mode, with local replacements, <code>tidy</code> validates the ephemeral effective graph without writing manifest or lock. <code>get</code>/<code>update</code> may edit explicit requirements, but all operations preserve an existing lock byte-for-byte and do not create a local-graph lock. <code>vendor</code> copies the effective graph without changing the lock. Unknown imports are reported; automatic import-to-Git discovery is intentionally excluded. See [Dependency Management](config/dependency.md).

### <code>easyp init [flags]</code>

Initializes <code>protobuf.mod</code>, <code>easyp.yaml</code>, and <code>easyp.gen.yaml</code>, then prints the selected module identity and per-file status (`created`, `updated`, `unchanged`, or `skipped`). The policy starts with <code>linters.default: STANDARD</code> and <code>breaking.baseline</code> inferred from the local Git repository's default branch (falling back to <code>main</code>); generation starts with <code>plugins: []</code>. It does not create a lock or prompt for lint rule groups.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--dir</code>, <code>-d</code> | string | <code>.</code> | Directory to initialize; also set by <code>EASYP_INIT_DIR</code>. |
| <code>--module</code> | string | inferred or prompted | Canonical module identity. |
| <code>--root</code>, <code>-r</code> | string (repeatable) | omitted (default root <code>.</code>) | Module-relative protobuf import root written into <code>protobuf.mod</code>. |

Identity precedence is explicit <code>--module</code>, an existing native manifest, workspace Git identity, then an interactive prompt. Git inference applies when the target is the repository root and derives the identity from the literal <code>remote.origin.url</code>, before any transport URL rewrite. The result is validated as one module identity before preparing the manifest. Different existing file contents require individual overwrite confirmation; all choices are collected before writing. Identical files remain unchanged. Existing <code>buf.yaml</code> or <code>buf.yml</code> is rejected because Buf-to-Git dependency mapping is not implemented, and legacy EasyP v0 configurations (v0 <code>easyp.yaml</code> or orphaned <code>easyp.lock</code>) are rejected with guidance to run <code>easyp migrate</code>.

Prompts require both input and output to be terminals. Noninteractive initialization works with an explicit or inferred valid identity and no required overwrite confirmations; missing identity or a conflicting existing file returns an error instead of opening a controlling terminal.

~~~bash
easyp init --dir . --module github.com/acme/contracts --root api
~~~

See [internal/api/init.go](../internal/api/init.go), [init_v1.go](../internal/api/init_v1.go), [init_prompt.go](../internal/api/init_prompt.go), and [gitmodules/identity.go](../internal/adapters/gitmodules/identity.go).

### <code>easyp migrate [flags]</code>

Prepares actual v1 candidates from legacy configuration without executing plugins. Positional arguments are rejected. The command and wizard are in [internal/api/migrate.go](../internal/api/migrate.go), [migrate_interactive.go](../internal/api/migrate_interactive.go), and [migrate_prompt.go](../internal/api/migrate_prompt.go).

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--dir</code> | string | <code>.</code> | Directory containing legacy <code>easyp.yaml</code>. |
| <code>--module</code> | string | unset | Canonical local module identity; required in flag-only mode. |
| <code>--interactive</code> | bool | automatic on a terminal without explicit module | Request the terminal wizard; <code>--interactive=false</code> disables automatic prompting. |
| <code>--resolve-lock</code> | bool | <code>false</code> | In flag-only mode, authorize dependency integrity verification, latest-version resolution for unpinned remote plugins, and cache writes, including during preview. |
| <code>--write</code> | bool | <code>false</code> | In flag-only mode, apply validated candidates with historical backups. |

The wizard requires both input and output to be terminals. It collects missing directory/identity values, displays an initial local preview, separately asks for network/cache access when dependencies or unpinned remote plugins require resolution, displays the verified preview, and asks before applying files. Enter means no for both confirmations; prefilled flags never bypass them. EOF is cancellation, not consent. Explicit <code>--module</code> preserves flag-only preview unless interactive mode is explicitly requested.

~~~bash
easyp migrate
easyp migrate --dir . --module github.com/acme/contracts
easyp migrate --dir . --module github.com/acme/contracts --resolve-lock --write
~~~

Flag-only invocation previews without file writes unless <code>--write</code> is supplied. If dependency integrity checks or unpinned remote plugin resolution are required, application remains blocked until <code>--resolve-lock</code> authorizes them. Legacy <code>plugins.beta.easyp.tech</code> plugin hosts are rewritten to <code>plugins.easyp.tech</code> with a warning, and unpinned <code>&lt;host&gt;/&lt;group&gt;/&lt;name&gt;</code> (or <code>:latest</code>) remote plugins are pinned to their highest published semantic version when <code>--resolve-lock</code> is active. Equivalent legacy lint rule sets are folded into canonical v1 presets (<code>STANDARD</code>, <code>BASIC</code>, <code>MINIMAL</code>, or <code>NONE</code>) with minimal <code>enable</code>/<code>disable</code> adjustments preserving exact rule parity. Existing native outputs are not overwritten with conflicting candidates; legacy replaced files receive <code>.v0.bak</code> backups and <code>easyp.lock</code> is retained unchanged. Legacy <code>version</code> metadata such as <code>v1alpha</code> is accepted and omitted with a warning; <code>deps: null</code> means an empty dependency list. Keys that the v0 parser ignored are also omitted with source-path warnings instead of being assigned invented v1 semantics, while the byte-identical v0 backup preserves them. Known fields with invalid or ambiguous values still block migration. The plan rechecks observed files before applying and rolls back ordinary write failures, but multiple replacements are not process-crash atomic. See [internal/migration/migration.go](../internal/migration/migration.go), [apply.go](../internal/migration/apply.go), and [migration review context](config/review-migration-and-polish.md).

Local directory selection may become literal <code>inputs.paths</code> selectors
without moving sources. The plan compares whole roots, then the original
module-directory-relative paths, then complete protobuf packages for cases
that cannot be represented by literal paths.
Each candidate must preserve the exact import-name-to-physical-source map.
Omitted or empty legacy roots keep <code>.</code>; native manifests with no
<code>roots</code> use that same default. Same-package files outside selected
paths do not become generation targets, including ignored Gradle build copies.
Unrepresentable import names and hidden/vendor/nested-module boundary changes
stay blocked. Mixed local/Git inputs receive module-scoped selectors. The plan rechecks
sources, paths and packages before applying. See [source selection](config/package-selection.md).

Git input URL/version values become native requirements and generation module
selections. Custom <code>root</code> is a resolution hint, accepted in the initial
preview and verified at the historical pinned revision before apply. Resolved
fallback roots are recorded in the native lock. <code>sub_directory</code>
becomes module-directory-relative selection after comparing the legacy archive
mapping with the v1 logical source map. Corrections are shown in the verified
preview. Plugins remain disabled and failures preserve manifest/lock bytes.

Historical <code>easyp.lock</code> entries may use a full SemVer tag followed by
Git's peeled-ref suffix <code>^{}</code>. Migration verifies the corresponding
tag and legacy content hash before writing the native lock; it never rewrites
the historical lock or switches to HEAD. Peeled branches, abbreviated refs,
repeated suffixes and pseudo-version-shaped peeled tags are rejected.
Released v0 lock hashes cover the installed <code>git archive '*.proto'</code>
contents after legacy root rewrites, while the new lock covers the materialized v1
snapshot. Migration verifies either the historical archive hash or the existing
whole-tree hash at the pinned revision. Omitted selected/reachable proto sources
and changed verified archive bytes block migration. An unused export-ignored
source outside a verified filtered Git selection is permitted; whole-input
target widening remains an error.
Internal file, directory, import-root and metadata symlinks are supported.
Logical paths keep their protobuf import names. Git targets resolve only from
the pinned tree; installed snapshots contain regular resolved bytes and work
with <code>core.symlinks=false</code>. Selected inputs cannot escape their owner,
cross undeclared nested repositories/submodules or form cycles. Invalid unused
auxiliary links are omitted. Migration verifies historical archive contents
separately; it never substitutes the new snapshot hash for a v0 input hash.

### <code>easyp ls-files [flags]</code>

Lists sources from the working directory's native manifest, or a default local <code>.</code> root if that directory has no manifest. Unlike <code>mod</code>/<code>get</code>, this handler does not search upward for a module.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--include-imports</code>, <code>-I</code> | bool | <code>true</code> | Include reachable imports from dependency roots and embedded well-known protos. |
| <code>--format</code>, <code>-f</code> | enum | <code>json</code> when unset | Command-local registration of the shared format flag. |

~~~bash
easyp ls-files
easyp ls-files --include-imports=false --format text
~~~

JSON is one indented object with <code>files</code>, <code>roots</code>, and optional <code>errors</code>. Each file contains <code>abs_path</code>, <code>import_path</code>, <code>source</code>, and <code>root</code>. Text prints tab-separated <code>import_path</code>, <code>source</code>, and <code>abs_path</code> to stdout, plus collected errors to stderr; it does not print the roots table. Sources are <code>workspace</code>, <code>dependency</code>, or <code>wellknown</code>. Embedded well-known paths use the synthetic <code>/wellknownimports</code> prefix, not a host directory.

After printing the report, collected parse/import errors return a silent <code>*api.ExitError</code> wrapping <code>ErrHasLsFilesIssue</code> with status <code>1</code>. Both JSON and text reports therefore exit with status <code>1</code> without appending an extra stderr summary line when their error collection is nonempty. Setup, cache, indexing, and output-write failures return ordinary errors and exit with status <code>2</code>. Source: [internal/api/ls_files_v1.go](../internal/api/ls_files_v1.go).

### <code>easyp validate-config [flags]</code>

Recursively validates <code>easyp.yaml</code>, <code>easyp.gen.yaml</code>, <code>protobuf.mod</code>, <code>protobuf.lock</code>, and named profiles matching <code>*.easyp.yaml</code> or <code>*.easyp.gen.yaml</code> below the current directory. An explicit <code>--config</code> chooses one file or a directory instead. A file's format comes from its name; other names are validated as policy files. Directory scanning reports an error if no recognized configuration files are found.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--config</code> | string | current directory when unset | File or directory to validate. |
| <code>--format</code>, <code>-f</code> | enum | <code>json</code> when unset | Command-local registration of the shared format selector. |

~~~bash
easyp validate-config --config easyp.yaml
easyp validate-config --format text
easyp --format text validate-config --config ./services
~~~

The default JSON object contains <code>valid</code> and optional <code>errors</code>/<code>warnings</code>. Text begins with <code>VALID: true</code> or <code>VALID: false</code>, followed by issue tables when present. Invalid reports return a silent <code>*api.ExitError</code> wrapping <code>ErrHasValidateIssue</code> after printing, exiting with status <code>1</code> and no extra stderr line; operational failures (missing path, unreadable file, unsupported format, write failure) return ordinary errors and exit with status <code>2</code>. Validation checks configuration structure and supported semantics; it does not install dependencies or execute generators. Read [internal/api/validate.go](../internal/api/validate.go), [internal/config/v1/validate.go](../internal/config/v1/validate.go), and [validate_path.go](../internal/config/v1/validate_path.go) for the current checks.

### <code>easyp schema-gen [flags]</code>

Generates the versioned schemas and latest aliases for policy YAML, generator YAML, and lock YAML.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| <code>--out-dir</code> | string | <code>schemas</code> | Output directory for all six artifacts. |

~~~bash
easyp schema-gen
easyp schema-gen --out-dir /tmp/easyp-schemas
~~~

[internal/schemagen/schemagen.go](../internal/schemagen/schemagen.go) writes exactly:

- [schemas/easyp-v1.schema.json](../schemas/easyp-v1.schema.json) and [schemas/easyp.schema.json](../schemas/easyp.schema.json).
- [schemas/easyp.gen-v1.schema.json](../schemas/easyp.gen-v1.schema.json) and [schemas/easyp.gen.schema.json](../schemas/easyp.gen.schema.json).
- [schemas/protobuf.lock-v1.schema.json](../schemas/protobuf.lock-v1.schema.json) and [schemas/protobuf.lock.schema.json](../schemas/protobuf.lock.schema.json).

<code>protobuf.mod</code> uses its native parser, not a generated JSON Schema. Edit types/schema construction under [internal/config/v1](../internal/config/v1), then regenerate artifacts; do not hand-edit the generated files.

### <code>easyp completion &lt;shell&gt;</code>

Only Bash and Zsh subcommands are registered. They take no command-specific flags and print a script to stdout. Dynamic suggestions use the framework's <code>--generate-bash-completion</code> support.

~~~bash
easyp completion bash > "$(brew --prefix)/etc/bash_completion.d/easyp"
easyp completion zsh > "${fpath[1]}/_easyp"
~~~

These shell-specific examples assume an existing completion installation and writable destination. Source: [internal/api/completion.go](../internal/api/completion.go).

## Configuration and Command Context

Configuration selection is command-local: <code>lint</code>, <code>breaking</code>, <code>generate</code> and <code>validate-config</code> accept <code>--config</code> after the command name; relative values resolve from the working directory. There is no global selector or environment variable. File kinds come from names: <code>easyp.yaml</code> and <code>*.easyp.yaml</code> are policy files, <code>easyp.gen.yaml</code> and <code>*.easyp.gen.yaml</code> are generation files. A command rejects a recognized file of another kind, for example <code>lint --config easyp.gen.yaml</code>; other names are read as the format the command expects.

| Command | Context resolution |
|---|---|
| build | Explicit <code>--dir</code> stays local to that directory; otherwise searches upward for <code>protobuf.mod</code> within workspace, falling back to cwd as a plain directory outside <code>--frozen</code>. |
| lint / breaking | Explicit <code>--config</code> policy file wins. Otherwise search for an ancestor policy from cwd or <code>--root</code>, then accept one unambiguous outermost descendant policy. Multiple independent policies require selection. The policy directory becomes project root; <code>--root</code> overrides the operation root. |
| generate | Explicit <code>--config</code> generation file, or discover the nearest generator, or explicitly select projects; <code>--all</code> opts into recursive discovery. <code>--workspace</code> sets its boundary. |
| mod / get | Find the nearest ancestor native module within the workspace. |
| ls-files | Read the working directory's manifest or use its default local root. |
| validate-config | Scan cwd unless <code>--config</code> chooses a file/directory. |
| init / migrate | Use <code>--dir</code>. |

[internal/workspace/discovery.go](../internal/workspace/discovery.go) bounds searches at the nearest Git repository. Without Git metadata, it uses the outermost EasyP ancestor below the home directory. Policy root handling is in [internal/api/roots.go](../internal/api/roots.go).

| Environment variable | Meaning | Default |
|---|---|---|
| <code>EASYP_DEBUG</code> | Debug logging | <code>false</code> |
| <code>EASYP_FORMAT</code> | Shared explicit output format | command-specific default |
| <code>EASYP_GIT_TIMEOUT</code> | Per-operation timeout for Git subprocesses and cache-lock acquisition | <code>5m</code> |
| <code>EASYP_INIT_DIR</code> | Init directory | <code>.</code> |
| <code>EASYP_PROXY</code> | Host substituted when fetching Git dependencies. Module identities in <code>protobuf.mod</code> and <code>protobuf.lock</code> stay unchanged. | unset |
| <code>EASYP_REMOTE_TIMEOUT</code> | Per-request timeout for remote plugin gRPC generation calls | <code>30s</code> |
| <code>EASYPPATH</code> | Module cache root | <code>$HOME/.easyp</code> |

The cache path is resolved to an absolute path by [internal/api/runtime.go](../internal/api/runtime.go). Import consumers may install missing locked sources in that cache. Native dependency declarations belong in <code>protobuf.mod</code>, not the removed generation input configuration.

Current feature boundaries remain explicit: <code>inputs.packages</code> selects exact protobuf names; FILE/PACKAGE/WIRE_JSON/WIRE are selectable breaking profiles. Unknown-import-to-Git-module discovery is intentionally excluded. Local replacement overlays apply in normal mode; explicit <code>--frozen</code> rejects them. Current parsing, execution, and schemas must all be consulted before documenting further support; see [policy.go](../internal/config/v1/policy.go), [generate.go](../internal/config/v1/generate.go), and [schema.go](../internal/config/v1/schema.go).

## Exit Codes and Error Flow

| Code | Current executable behavior |
|---:|---|
| 0 | Handler success, including clean check reports and a wizard confirmation declined without an input error. |
| 1 | Check or inspection command succeeded operationally and reported findings or diagnostics: <code>lint</code> findings (including <code>COMPILE</code> remarks), <code>breaking</code> findings, unformatted files under <code>format --exit-code</code>, invalid <code>validate-config</code> reports, or nonempty <code>ls-files</code> error collections. Output is already written to stdout (and text-mode <code>ls-files</code> diagnostics to stderr), so <code>main</code> exits silently without appending another stderr error line. |
| 2 | Any operational, configuration, usage, input, or runtime error across all CLI commands: unknown/invalid flags, invalid or missing configuration, <code>--frozen</code> violations, missing imports (<code>*core.OpenImportFileError</code>), missing Git refs/repositories (<code>*core.GitRefNotFoundError</code>, <code>core.ErrRepositoryDoesNotExist</code>), proto syntax errors that abort parsing, module/cache/network/plugin failures, and I/O errors. |
| 130 | Process interrupted by <code>SIGINT</code> or <code>SIGTERM</code> (context cancellation in <code>runCLI</code>). |

Process termination is centralized in [cmd/easyp/main.go](../cmd/easyp/main.go): command handlers in <code>internal/api</code> never call <code>os.Exit</code> directly, and <code>newApp</code> installs a no-op <code>ExitErrHandler</code> so <code>urfave/cli/v2</code> returns every error to <code>runCLI</code>. Handlers signal explicit status codes via <code>*api.ExitError</code> ([internal/api/exit.go](../internal/api/exit.go)); ordinary errors returned from <code>app.RunContext</code> are logged to stderr and mapped to status <code>2</code>.

## I/O Contracts

- **stdin/terminal:** init may ask for module identity and overwrite choices through its interactive prompter, only when input and output are terminals. The migration wizard reads line-based input from the application reader (normally stdin) and also requires terminal input/output; flag-only migration accepts no stdin document.
- **stdout:** lint/breaking findings; ls-files and validation reports; migration previews/prompts; shell completion; framework help/version. Schema generation primarily writes files.
- **stderr:** structured text logger output (including debug records when enabled and typed <code>lint</code>/<code>breaking</code> errors logged via <code>logAndExit</code>), operational/runtime errors logged by <code>runCLI</code>, and <code>ls-files</code> text-mode collected diagnostics. Check findings exiting with status <code>1</code> do not append extra wrapper messages to stderr.
- **files:** init writes the three native project files; migration writes validated candidates/backups when authorized; generation writes configured plugin outputs and optional descriptors; get/update write manifest/lock results; tidy can also rewrite verified consumer imports and commits them with manifest/lock; download populates the cache; vendor writes <code>easyp_vendor</code>; schema-gen writes six schemas. Commands resolving imports may also populate the cache.

~~~bash
easyp --format json lint --path proto > lint-issues.json
easyp ls-files --format json | jq '.files[]'
easyp validate-config --format json > validation.json
~~~

## Troubleshooting

| Message / condition | Interpretation and next step |
|---|---|
| <code>no selected easyp.gen.yaml</code> | Select a consumer directory with <code>--project</code>, or intentionally opt into recursive generation with <code>--all</code>. |
| <code>multiple independent policies found</code> | Select the intended policy with <code>lint --config</code> or <code>breaking --config</code>. |
| <code>X is a generation config; this command expects a policy config</code> | The selected file's name marks another format. Pass a policy file, or rename the profile. |
| Missing <code>protobuf.lock</code> during download | Resolve the manifest explicitly with <code>mod tidy</code> before downloading its pinned graph. |
| Frozen rejects missing/stale locks or local replacements | Remove replacements and prepare the manifest/lock with <code>mod tidy</code> outside frozen mode; commit both files before retrying. |
| Legacy configuration rejection | Use <code>migrate</code> to inspect a concrete v1 conversion; generation does not silently convert v0 inputs. |
| <code>--interactive requires terminal input and output</code> | Run the wizard in a terminal or use explicit module/write/resolve flags for scripted migration. |
| Conflicting descriptor in a combined export | Select a compatible project set or use <code>--descriptor_set_out_dir</code> to retain separate graphs. |

## Development

~~~bash
go run ./cmd/easyp lint --path .
go build -o easyp ./cmd/easyp
~~~

To add a command, implement <code>api.Handler.Command() *cli.Command</code>, define only its actual command flags, and register the handler in <code>buildCommand</code> in [cmd/easyp/main.go](../cmd/easyp/main.go). Shared flags and output precedence live in [internal/flags](../internal/flags). Keep command help, discovery, error behavior, and this reference aligned with the implementation.

For additional reviewed behavior, see [context and generation](config/review-context-and-generation.md), [generation and baselines](config/review-generation-and-baselines.md), and [migration and reserved contracts](config/review-migration-and-polish.md). Those are retained review records; current source remains authoritative.

### Shared policy references

<code>linters.extends</code> and <code>breaking.extends</code> resolve independently after nearest-section cascading. See [policy-extends](config/policy-extends.md) for the file/module grammar, precedence, consumer-relative baseline/ignore behavior and non-networked validation.

## MCP configuration reference

<code>easyp_config_describe</code> covers all four v1 formats. <code>protobuf.mod</code> returns text grammar and examples; YAML files, including <code>protobuf.lock</code>, return their actual JSON Schemas. The reference never reads project files or resolves dependencies. See [MCP reference contract](config/mcp-module-reference.md).
