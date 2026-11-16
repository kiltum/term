#!/bin/sh
# Record a benchstat-compatible baseline for this host.
#
# Usage: benchmarks/record.sh [count] [output]
# Defaults: count=6, output=benchmarks/<goos>-<goarch>.txt
#
# The header records the host, Go toolchain and exact command so a later
# baseline can be reproduced and compared. The benchmark body is ordinary
# `go test -bench` output; feed it to benchstat as one file.

set -eu

count=${1:-${BENCH_COUNT:-6}}
out=${2:-${BENCH_FILE:-}}
if [ -z "$out" ]; then
	goos=$(go env GOOS)
	goarch=$(go env GOARCH)
	out="benchmarks/$goos-$goarch.txt"
fi
mkdir -p "$(dirname "$out")"
tmp="$out.tmp"
trap 'rm -f "$tmp"' EXIT

host=$(uname -srm 2>/dev/null || uname -s)
cpu=''
if command -v sysctl >/dev/null 2>&1; then
	cpu=$(sysctl -n machdep.cpu.brand_string 2>/dev/null || true)
fi
if [ -z "$cpu" ] && command -v lscpu >/dev/null 2>&1; then
	cpu=$(lscpu 2>/dev/null | sed -n 's/^Model name:[[:space:]]*//p' | head -n 1)
fi

{
	printf '# term benchmark baseline\n'
	printf '# recorded: %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
	printf '# host: %s\n' "$host"
	if [ -n "$cpu" ]; then
		printf '# cpu: %s\n' "$cpu"
	fi
	printf '# go: %s\n' "$(go version)"
	printf '# count: %s\n' "$count"
	printf '# command: go test -run "^$" -bench . -benchmem -count=%s ./...\n' "$count"
	printf '# compare: benchstat %s <new.txt>\n' "$out"
	printf '\n'
	go test -run '^$' -bench . -benchmem -count="$count" ./...
} >"$tmp"
mv "$tmp" "$out"
trap - EXIT

printf 'wrote %s\n' "$out" >&2
