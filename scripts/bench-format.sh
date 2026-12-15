#!/usr/bin/env bash
# Benchmarks `easyp format` against the pinned reference `buf format`.
#
# Not run in CI: timings depend on the machine. Results go to
# docs/benchmarks/format.md by hand.
#
# Datasets:
#   http.proto  google/api/http.proto from googleapis
#   testdata    EasyP's own testdata/ directory
#   googleapis  the whole googleapis checkout
#
# Each dataset runs in two scenarios: "unformatted", the files as they are,
# and "formatted", a copy of the same files rewritten by `buf format -w`, so
# that no file changes. On unformatted input buf runs the system diff once
# per changed file, which dominates its time; the formatted scenario compares
# the formatters alone.
#
# Environment:
#   BUF        path to the buf binary (default: buf in PATH); its version must
#              equal the pin in internal/format/reference/reference.json
#   GOOGLEAPIS googleapis checkout at GOOGLEAPIS_COMMIT (default: cloned into
#              ${XDG_CACHE_HOME:-~/.cache}/easyp-bench/googleapis)
#   RUNS       hyperfine runs per dataset (default 10)
#   WARMUP     hyperfine warmup runs (default 3)
#   RESULTS    directory of an earlier run: print its report without measuring,
#              with the environment, run counts and file counts stored in its
#              metadata.json; only bash and jq are needed then
#
# Needs bash, git, go, hyperfine and jq. Prints a Markdown report to stdout;
# the raw hyperfine JSON and metadata.json stay in a temporary directory whose
# path is printed to stderr.
set -euo pipefail

GOOGLEAPIS_COMMIT=886464f687986b8b38392d83957a5a2ead4dcf71
RUNS=${RUNS:-10}
WARMUP=${WARMUP:-3}
DATASET_NAMES=(http.proto testdata googleapis)
SCENARIOS=(unformatted formatted)

die() {
  printf 'bench-format: %s\n' "$*" >&2
  exit 1
}

os_name() {
  case "$(uname -s)" in
    Darwin) echo "macOS $(sw_vers -productVersion) ($(uname -m))" ;;
    *) echo "$(uname -sr) ($(uname -m))" ;;
  esac
}

cpu_name() {
  case "$(uname -s)" in
    Darwin) sysctl -n machdep.cpu.brand_string ;;
    *) sed -n 's/^model name[[:space:]]*: //p' /proc/cpuinfo | head -n 1 ;;
  esac
}

files() {
  if [ -f "$1/$2" ]; then echo 1; else find "$1/$2" -name '*.proto' | wc -l | tr -d ' '; fi
}

# measure runs the benchmark into $WORK and stores the environment of the run
# in $WORK/metadata.json.
measure() {
  local tool
  for tool in git go hyperfine; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
  done

  local repo pin buf want_buf have_buf googleapis
  repo=$(git -C "$(dirname -- "$0")" rev-parse --show-toplevel)
  pin="$repo/internal/format/reference/reference.json"

  buf=${BUF:-$(command -v buf || true)}
  [ -n "$buf" ] && [ -x "$buf" ] || die "set BUF to the pinned buf binary"
  want_buf=$(jq -r .buf.version "$pin")
  have_buf=$("$buf" --version 2>&1)
  [ "$have_buf" = "$want_buf" ] || die "$buf is buf $have_buf, the reference is $want_buf"

  googleapis=${GOOGLEAPIS:-${XDG_CACHE_HOME:-$HOME/.cache}/easyp-bench/googleapis}
  if [ ! -d "$googleapis/.git" ]; then
    printf 'bench-format: fetching googleapis %s into %s\n' "$GOOGLEAPIS_COMMIT" "$googleapis" >&2
    git init -q "$googleapis"
    git -C "$googleapis" fetch -q --depth 1 https://github.com/googleapis/googleapis.git "$GOOGLEAPIS_COMMIT"
    git -C "$googleapis" checkout -q FETCH_HEAD
  fi
  [ "$(git -C "$googleapis" rev-parse HEAD)" = "$GOOGLEAPIS_COMMIT" ] ||
    die "$googleapis is not at $GOOGLEAPIS_COMMIT"

  # name|working directory|path argument, in the order of DATASET_NAMES.
  local datasets=(
    "http.proto|$googleapis|google/api/http.proto"
    "testdata|$repo|testdata"
    "googleapis|$googleapis|."
  )

  local easyp="$WORK/easyp"
  (cd "$repo" && go build -o "$easyp" ./cmd/easyp)

  # The formatted scenario runs on a copy of each dataset, without Git
  # metadata, rewritten by the reference buf.
  local ds name dir arg scenario run_dir out
  for ds in "${datasets[@]}"; do
    IFS='|' read -r name dir arg <<<"$ds"
    local copy="$WORK/formatted/$name"
    mkdir -p "$copy"
    (cd "$dir" && tar -cf - --exclude .git "$arg") | (cd "$copy" && tar -xf -)
    (cd "$copy" && "$buf" format -w "$arg") || die "buf format -w failed on $name"
  done

  # scenario_dir prints the working directory of a dataset in a scenario:
  # the dataset itself, or its formatted copy under $WORK.
  scenario_dir() {
    case "$1" in
      unformatted) echo "$3" ;;
      formatted) echo "$WORK/formatted/$2" ;;
    esac
  }

  # The benchmark is only meaningful if both tools succeed with the same
  # output, and if the formatted copies need no change.
  for scenario in "${SCENARIOS[@]}"; do
    for ds in "${datasets[@]}"; do
      IFS='|' read -r name dir arg <<<"$ds"
      run_dir=$(scenario_dir "$scenario" "$name" "$dir")
      out="$WORK/$name.$scenario"
      (cd "$run_dir" && "$easyp" format "$arg" >"$out.easyp") || die "easyp format failed on $name ($scenario)"
      (cd "$run_dir" && "$buf" format "$arg" >"$out.buf") || die "buf format failed on $name ($scenario)"
      cmp -s "$out.easyp" "$out.buf" || die "outputs differ on $name ($scenario)"
      if [ "$scenario" = formatted ]; then
        (cd "$run_dir" && "$easyp" format --exit-code "$arg" >/dev/null) || die "$name ($scenario) is not formatted"
      fi
    done
  done

  for scenario in "${SCENARIOS[@]}"; do
    for ds in "${datasets[@]}"; do
      IFS='|' read -r name dir arg <<<"$ds"
      (cd "$(scenario_dir "$scenario" "$name" "$dir")" &&
        hyperfine --style basic --shell=none --warmup "$WARMUP" --runs "$RUNS" \
          --export-json "$WORK/$name.$scenario.json" \
          -n buf "$buf format $arg" \
          -n easyp "$easyp format $arg") >&2
    done
  done

  local counts='{}'
  for ds in "${datasets[@]}"; do
    IFS='|' read -r name dir arg <<<"$ds"
    counts=$(jq -c --arg name "$name" --argjson n "$(files "$dir" "$arg")" '. + {($name): $n}' <<<"$counts")
  done
  jq -n \
    --arg easyp "$(git -C "$repo" describe --always --dirty) ($("$easyp" --version 2>/dev/null | head -n 1 || true))" \
    --arg buf "$have_buf" \
    --arg go "$(go env GOVERSION)" \
    --arg hyperfine "$(hyperfine --version | cut -d' ' -f2)" \
    --arg googleapis "$GOOGLEAPIS_COMMIT" \
    --arg os "$(os_name)" \
    --arg cpu "$(cpu_name)" \
    --arg cores "$(getconf _NPROCESSORS_ONLN)" \
    --argjson warmup "$WARMUP" \
    --argjson runs "$RUNS" \
    --argjson files "$counts" \
    '{easyp: $easyp, buf: $buf, go: $go, hyperfine: $hyperfine, googleapis: $googleapis,
      os: $os, cpu: $cpu, cores: $cores, warmup: $warmup, runs: $runs, files: $files}' \
    >"$WORK/metadata.json"
}

# stats NAME FILE prints "median mean stddev min max" of NAME's wall-clock
# times in ms. hyperfine 2 stores per-run measurements, hyperfine 1 .times.
stats() {
  jq -r --arg name "$1" '
    .results[] | select((.name // .command) == $name)
    | (if .measurements then [.measurements[].time_wall_clock.value] else .times end)
    | map(. * 1000) | sort | length as $n
    | (add / $n) as $mean
    | [ (if $n % 2 == 1 then .[($n - 1) / 2] else (.[$n / 2 - 1] + .[$n / 2]) / 2 end),
        $mean,
        ((map((. - $mean) * (. - $mean)) | add) / ([$n - 1, 1] | max) | sqrt),
        .[0], .[-1] ]
    | map(. * 10 | round / 10) | @tsv' "$2"
}

command -v jq >/dev/null 2>&1 || die "jq is required"
if [ -n "${RESULTS:-}" ]; then
  # Re-render the report of an earlier run without measuring again.
  WORK=$RESULTS
  [ -f "$WORK/metadata.json" ] || die "$WORK/metadata.json is missing; rerun the benchmark to store the environment of its results"
else
  WORK=$(mktemp -d)
  printf 'bench-format: results in %s\n' "$WORK" >&2
  measure
fi

META="$WORK/metadata.json"
meta() {
  jq -r "$1" "$META"
}

cat <<EOF
| | |
|---|---|
| easyp | $(meta .easyp) |
| buf | $(meta .buf) |
| Go | $(meta .go) |
| hyperfine | $(meta .hyperfine) |
| googleapis | $(meta .googleapis) |
| OS | $(meta .os) |
| CPU | $(meta .cpu) |
| Cores | $(meta .cores) |
| Runs | warmup $(meta .warmup), $(meta .runs) runs |

| Dataset | Scenario | Files | buf median, ms | easyp median, ms | easyp / buf | buf mean ± σ, ms | easyp mean ± σ, ms | buf min–max, ms | easyp min–max, ms |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
EOF

for name in "${DATASET_NAMES[@]}"; do
  for scenario in "${SCENARIOS[@]}"; do
    json="$WORK/$name.$scenario.json"
    IFS=$'\t' read -r bmed bmean bsd bmin bmax < <(stats buf "$json")
    IFS=$'\t' read -r emed emean esd emin emax < <(stats easyp "$json")
    ratio=$(jq -n "$emed / $bmed * 1000 | round / 1000")
    printf '| %s | %s | %s | %s | %s | %s | %s ± %s | %s ± %s | %s–%s | %s–%s |\n' \
      "$name" "$scenario" "$(jq -r --arg name "$name" '.files[$name]' "$META")" "$bmed" "$emed" "$ratio" \
      "$bmean" "$bsd" "$emean" "$esd" "$bmin" "$bmax" "$emin" "$emax"
  done
done
