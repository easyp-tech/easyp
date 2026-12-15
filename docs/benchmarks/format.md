# `easyp format` benchmarks

`easyp format` must not be slower than the reference `buf format`: its median
wall-clock time must not exceed buf's on each of three datasets, both on
unformatted input and on already formatted input
(spec [easyp-tech/easyp#259](https://github.com/easyp-tech/easyp/issues/259)):

| Dataset | Input |
|---|---|
| http.proto | `google/api/http.proto` from googleapis, one file |
| testdata | EasyP's own `testdata/` directory |
| googleapis | the whole googleapis checkout at `886464f` |

Each dataset runs in two scenarios: **unformatted**, the files as they are,
and **formatted**, a copy of the same files rewritten by `buf format -w`, so
that no file changes. Both tools print the formatted files to stdout, which
hyperfine discards. The script first checks that both tools succeed and print
identical bytes on every dataset in both scenarios, and that the formatted
copies need no change.

## How to run

```sh
BUF=/path/to/buf-1.75.0 scripts/bench-format.sh > report.md
```

[scripts/bench-format.sh](../../scripts/bench-format.sh) builds EasyP from the
working tree, verifies that `BUF` is the pinned version from
[reference.json](../../internal/format/reference/reference.json), fetches
googleapis at the pinned commit unless `GOOGLEAPIS` points to a checkout,
prepares the formatted copies in a temporary directory, and runs hyperfine
(warmup 3, 10 runs; `RUNS` and `WARMUP` override) without a shell. It prints
the environment and a Markdown table of median, mean ± σ and min–max per tool
and scenario. It needs bash, git, Go, hyperfine and jq. CI does not run it,
because timings depend on the machine.

## Results

Run on 2026-12-09 from a clean tree at `09e7e11`.

| | |
|---|---|
| easyp | v1.0.1-82-g09e7e11 (easyp version v1.0.2-0.20261209060344-09e7e11a8e42) |
| buf | 1.75.0 |
| Go | go1.27.4 |
| hyperfine | 2.0.0 |
| googleapis | 886464f687986b8b38392d83957a5a2ead4dcf71 |
| OS | macOS 27.2.1 (arm64) |
| CPU | Apple M2 Pro |
| Cores | 12 |
| Runs | warmup 3, 10 runs |

| Dataset | Scenario | Files | buf median, ms | easyp median, ms | easyp / buf | buf mean ± σ, ms | easyp mean ± σ, ms | buf min–max, ms | easyp min–max, ms |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| http.proto | unformatted | 1 | 36.7 | 23.7 | 0.646 | 36.9 ± 4.5 | 26.8 ± 8.1 | 30.5–45.5 | 23–49.5 |
| http.proto | formatted | 1 | 32.9 | 24.5 | 0.745 | 35.3 ± 6.3 | 26 ± 3.8 | 29.2–47.3 | 23.3–33.8 |
| testdata | unformatted | 33 | 331.4 | 26.8 | 0.081 | 346.1 ± 37 | 29 ± 4.9 | 313.3–431.1 | 25.5–38.1 |
| testdata | formatted | 33 | 34.2 | 28.7 | 0.839 | 38.9 ± 9.4 | 31.4 ± 7 | 32.5–59 | 24.9–43.2 |
| googleapis | unformatted | 7450 | 81483 | 771.9 | 0.009 | 82001 ± 1683 | 776.6 ± 74.2 | 80485.8–85531.2 | 668.1–900.1 |
| googleapis | formatted | 7450 | 2773.1 | 668.2 | 0.241 | 2766.9 ± 141.5 | 679.1 ± 51.2 | 2576.8–3009.1 | 619.6–788.8 |

EasyP meets the contract on all three datasets in both scenarios.

## Why buf is slower on unformatted files

buf runs the system `diff -u` for every file whose formatting changes, one
file after another, in every mode, not only with `-d`; EasyP runs it only for
`-d`. On macOS one `diff` process costs about 10 ms, so buf's time grows with
the number of unformatted files: 3,803 of the 7,363 files under `google/`
change. The same behaviour makes buf fail without a `diff` in `PATH`
(deviation 5 in [.spec/CLI.md](../../.spec/CLI.md#easyp-format-flags-path)).
The formatted scenario has no such cost and compares the formatters alone.
