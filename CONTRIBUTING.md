# Contributing to EasyP

Thank you for contributing to EasyP! This guide covers local setup, developer tasks, Go linting standards, and how to add new protobuf lint rules.

## Prerequisites

- **Go** matching `go.mod` (`go 1.26.6`)
- **Task** (`task` v3) — https://taskfile.dev
- **Git** — required for module cache and breaking-change tests
- **Docker** *(optional)* — only needed for `task lint:docker` and local image builds

## Quick Start

```sh
task init              # install pinned golangci-lint, gotestsum, and mockery into ./bin and run go mod download
task build             # build ./easyp
task test              # run full race-enabled Go test suite with coverage
task lint:go           # run pinned golangci-lint (14 enabled linters + gofmt check)
task schema:check      # verify committed schemas/*.json match internal/config/v1
task proto:check       # validate native v1 example end-to-end
task dev-tools:check   # verify Taskfile targets offline
```

`easyp format` is checked against the pinned buf (`internal/format/reference`):

```sh
task format:check              # corpus expected outputs equal what the pinned buf prints
task format:reference          # regenerate the corpus expected outputs with the pinned buf
task format:corpus BASE=main   # corpus inputs are append-only: fail if one changed since BASE
task format:googleapis         # compare the pinned googleapis commit with the stored hashes
task format:googleapis:update  # regenerate those hashes with the pinned buf
task format:oracle             # compare with the protocompile oracle (nested module)
task format:oracle:coverage    # protocompile coverage of the corpus against the baseline
task format:fuzz               # fuzz against the oracle (FUZZTIME=30s by default)
```

You can also run `task quality` (`test` + `lint`) or invoke `go test -race -count=1 ./...` directly.

## Go Linting & Style

EasyP uses `golangci-lint` v2 (pinned in `Taskfile.yml`) configured in [`.golangci.yml`](.golangci.yml):

- **Enabled linters:** `errcheck`, `govet`, `ineffassign`, `staticcheck`, `unused`, `bodyclose`, `durationcheck`, `errorlint`, `exptostd`, `fatcontext`, `gocritic`, `misspell`, `noctx`, and `unconvert`.
- **Formatting:** format Go code with `gofmt` (`golangci-lint fmt --diff ./...`). Group imports as stdlib, third-party, then `github.com/easyp-tech/easyp/...`.
- **Error wrapping:** wrap errors with the called function/method name and `%w` (e.g. `fmt.Errorf("ReadManifest: %w", err)`), and check sentinels with `errors.Is` / `errors.As`.
- **Closing resources:** handle or explicitly discard errors inside deferred close callbacks rather than bare `defer f.Close()`.
- **Tests:** use `testify` (`require` for preconditions, `assert` for checks), name table-driven cases, and mark isolated tests with `t.Parallel()`.

## Adding a Lint Rule

All protobuf lint rules live in `internal/rules/` and operate on `internal/protoast` (backed by `github.com/easyp-tech/easyprotoc`).

1. **Choose the interface in [`internal/core/dom.go`](internal/core/dom.go):**
   - Implement `core.Rule` (`Message() string`, `Validate(core.ProtoInfo) ([]core.Issue, error)`) for single-file rules.
   - Additionally implement `core.ModuleRule` (`Collect(core.ProtoInfo) error`, `Finish() []core.IssueInfo`) for cross-file/package rules (e.g. `PACKAGE_NO_IMPORT_CYCLE`).
2. **Create the rule and colocated tests:**
   - Add `internal/rules/<rule_name>.go` and `internal/rules/<rule_name>_test.go`.
   - Rule identifiers are derived from the Go struct name via `core.GetRuleName` (`EnumPascalCase` -> `ENUM_PASCAL_CASE`).
   - Use `core.AppendIssue` with `protoast.Position` coordinates (1-based line and rune column).
   - Inspect `protoInfo.File` (`*protoast.File`), `protoInfo.ImportedFiles`, and `protoInfo.Resolved` (`*core.Resolution`, which may be `nil` when linking failed).
3. **Register the rule:**
   - Register the struct in `internal/rules/builder.go` and assign it to the appropriate group (`MINIMAL`, `BASIC`, `DEFAULT`, `COMMENTS`, or `UNARY_RPC`).
4. **Update schemas and MCP metadata:**
   - Run `task schema:generate` so `schemas/*.json` stay in sync with `rules.AllRuleNames()` (never hand-edit `schemas/*.json`).
   - Verify with `task schema:check` and `go test -race -count=1 ./internal/rules/... ./internal/config/v1/... ./mcp/easypconfig/...`.

## Pull Request Checklist

- [ ] `gofmt` clean and `task lint:go` passes with 0 issues
- [ ] `go test -race -count=1 ./...` passes
- [ ] `task schema:check`, `task proto:check`, and `task dev-tools:check` pass
- [ ] Cross-compilation succeeds: `GOOS=linux GOARCH=arm GOARM=7 go build ./cmd/easyp ./cmd/easyp-mcp` and `GOOS=windows GOARCH=amd64 go vet ./...`
- [ ] No untracked build artifacts (`easyp`, `coverage.out`, `bin/`) committed
