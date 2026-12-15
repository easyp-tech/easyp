#!/bin/sh
# Usage: check-format-corpus.sh [base-ref]
# Fails when a format corpus input (internal/format/testdata/compat/**/*.proto)
# was modified, deleted or renamed since the merge-base of HEAD with
# base-ref: corpus cases are append-only, and expected outputs (.golden,
# .stderr, deviations) may be regenerated. base-ref defaults to
# origin/$GITHUB_BASE_REF, set by GitHub Actions on pull requests; without
# either the check is skipped, as on pushes to main.
set -eu

base=${1:-}
if [ -z "$base" ] && [ -n "${GITHUB_BASE_REF:-}" ]; then
	base=origin/$GITHUB_BASE_REF
fi
if [ -z "$base" ]; then
	echo "format corpus append-only check skipped: no base branch"
	exit 0
fi

fork=$(git merge-base "$base" HEAD)
changed=$(git diff --no-renames --name-status "$fork" HEAD -- ':(top)internal/format/testdata/compat' |
	awk -F '\t' '$1 != "A" && $2 ~ /\.proto$/ { print "  " $1 " " $2 }')
if [ -n "$changed" ]; then
	echo "format corpus inputs are append-only; add a new case instead of changing these (since $base):" >&2
	echo "$changed" >&2
	exit 1
fi
echo "format corpus inputs unchanged since $base"
