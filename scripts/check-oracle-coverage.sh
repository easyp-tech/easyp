#!/bin/sh
# Usage: check-oracle-coverage.sh [-update]
# Reports how much of the protocompile lexer, parser and printer the format
# compatibility corpus exercises through the oracle, and fails when the
# total is below the baseline in internal/format/oracle/coverage.txt. With
# -update, records the current total as the new baseline.
set -eu

cd "$(dirname "$0")/../internal/format/oracle"

pkg=github.com/bufbuild/protocompile/experimental
profile=$(mktemp)
trap 'rm -f "$profile"' EXIT

go test -count=1 -run '^TestOracleReproducesReference$' \
	-coverpkg="$pkg/internal/lexer,$pkg/parser,$pkg/ast/printer" \
	-coverprofile="$profile" . >/dev/null

# Statement coverage per package and in total, from the profile lines
# "path/file.go:start,end statements count".
report=$(awk -F'[: ]' 'NR > 1 {
	pkg = $1; sub(/\/[^\/]*$/, "", pkg)
	total[pkg] += $3; all += $3
	if ($4 > 0) { covered[pkg] += $3; hit += $3 }
}
END {
	for (p in total) printf "%s %.1f\n", p, 100 * covered[p] / total[p]
	printf "total %.1f\n", 100 * hit / all
}' "$profile" | sort)
total=$(echo "$report" | awk '$1 == "total" { print $2 }')
baseline=$(cat coverage.txt)

echo "Oracle coverage of the compatibility corpus (baseline $baseline%):"
echo "$report" | awk '{ printf "  %-60s %5.1f%%\n", $1, $2 }'

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{
		echo "### Oracle coverage of the compatibility corpus"
		echo
		echo "| Package | Statements |"
		echo "|---|---|"
		echo "$report" | awk '{ printf "| %s | %.1f%% |\n", $1, $2 }'
		echo
		echo "Baseline: $baseline%"
	} >>"$GITHUB_STEP_SUMMARY"
fi

if [ "${1:-}" = "-update" ]; then
	echo "$total" >coverage.txt
	echo "baseline updated to $total%"
	exit 0
fi
if awk -v t="$total" -v b="$baseline" 'BEGIN { exit !(t < b) }'; then
	echo "oracle coverage decreased from $baseline% to $total%: corpus cases are append-only" >&2
	exit 1
fi
if awk -v t="$total" -v b="$baseline" 'BEGIN { exit !(t > b) }'; then
	echo "oracle coverage grew to $total%; record it with task format:oracle:coverage -- -update"
fi
