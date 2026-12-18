#!/bin/bash
# Keep a saved Go build cache to the entries one run used.
#
#   go-cache-prune.sh age   [dir]   right after the cache is restored
#   go-cache-prune.sh prune [dir]   right before it is saved
#
# Go drops a cache entry only after five days without use, so saving the
# restored cache plus newly written entries grows without bound until it
# crowds the repository's cache budget. `age` sets every restored entry's
# mtime to two hours ago (so any use updates it) and leaves a marker dated
# one hour ago; `prune` removes entries still older than the marker.
#
# dir defaults to $(go env GOCACHE) when go is on PATH, else ~/.cache/go-build.
set -euo pipefail

mode=${1:-}
if [ -n "${2:-}" ]; then
	dir=$2
elif command -v go >/dev/null 2>&1; then
	dir=$(go env GOCACHE)
else
	dir=$HOME/.cache/go-build
fi
marker=${GO_CACHE_PRUNE_MARKER:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}/go-cache-prune.marker}

entries() {
	find "$dir" -mindepth 2 -maxdepth 2 \( -name '*-a' -o -name '*-d' \) "$@"
}

size_mb() {
	du -sm "$dir" | cut -f1
}

ago() {
	local epoch=$(($1 - $2))
	if date -v-1m +%s >/dev/null 2>&1; then
		date -r "$epoch" +%Y%m%d%H%M.%S
	else
		date -d "@$epoch" +%Y%m%d%H%M.%S
	fi
}

case "$mode" in
age)
	export TZ=UTC0
	now=$(date +%s)
	touch -t "$(ago "$now" 3600)" "$marker"
	if [ ! -d "$dir" ]; then
		echo "go-cache-prune: no cache at $dir, nothing to age"
		exit 0
	fi
	entries -exec touch -c -t "$(ago "$now" 7200)" {} +
	echo "go-cache-prune: aged $(entries | wc -l) entries, $(size_mb) MB"
	;;
prune)
	if [ ! -f "$marker" ]; then
		echo "go-cache-prune: no marker at $marker; run 'age' before the build, or every entry counts as used" >&2
		exit 1
	fi
	if [ ! -d "$dir" ]; then
		echo "go-cache-prune: no cache at $dir, nothing to prune"
		exit 0
	fi
	before=$(size_mb)
	entries ! -newer "$marker" -exec rm -rf {} +
	echo "go-cache-prune: kept $(size_mb) MB of $before MB"
	;;
*)
	echo "usage: go-cache-prune.sh age|prune [dir]" >&2
	exit 2
	;;
esac
