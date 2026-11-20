#!/bin/sh
# term-hang-report.sh collects everything needed to debug a hung term into one
# archive, from another terminal. It never kills or restarts term.
#
# Usage: term-hang-report.sh [pid ...]
#
# Without arguments it finds every running term/term-gl/term-headless process.
# SIGUSR1 (Go goroutine stacks) is sent only to diagnostic builds, which print
# "diag" in `term -version`; a release package is left untouched.

set -eu

usage() {
	cat <<'EOF'
Usage: term-hang-report.sh [PID ...]

Collects process state, Go stacks (diagnostic builds only), native samples,
versions and recent macOS hang reports into one archive.

Without a PID it finds every running term/term-gl/term-headless process.
The archive path is printed last; send that file to the term developer.
EOF
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
esac

uname_s=$(uname -s)
host=$(hostname -s 2>/dev/null || hostname 2>/dev/null || echo host)
stamp=$(date -u '+%Y%m%d-%H%M%S')
work=$(mktemp -d "${TMPDIR:-/tmp}/term-hang.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM
report="$work/term-hang-report"
mkdir -p "$report"

pids=""
if [ "$#" -gt 0 ]; then
	pids="$*"
else
	pids=$(
		{
			pgrep -x term 2>/dev/null || true
			pgrep -x term-gl 2>/dev/null || true
			pgrep -x term-headless 2>/dev/null || true
		} | sort -n -u
	)
fi
if [ -z "$pids" ]; then
	echo "term-hang-report: no running term/term-gl/term-headless process found" >&2
	echo "Start term, or pass the PID of the hung process." >&2
	exit 1
fi

proc_args() { ps -p "$1" -ww -o args= 2>/dev/null | sed 's/^ *//'; }
proc_cwd() {
	if [ -e "/proc/$1/cwd" ]; then
		readlink "/proc/$1/cwd" 2>/dev/null || true
	else
		lsof -a -p "$1" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p' | head -1
	fi
}

# binary returns the executable the process was started from, resolving a
# relative argv[0] against the process's working directory.
binary() {
	args=$(proc_args "$1")
	[ -n "$args" ] || return 0
	exe=$(printf '%s\n' "$args" | awk '{print $1}')
	case "$exe" in
	/*) ;;
	*)
		cwd=$(proc_cwd "$1")
		[ -n "$cwd" ] && exe="$cwd/$exe"
		;;
	esac
	printf '%s\n' "$exe"
}

is_term_binary() {
	case "$(basename "$1")" in
	term | term-gl | term-headless) return 0 ;;
	*) return 1 ;;
	esac
}

version_of() {
	if [ -n "$1" ] && [ -x "$1" ] && is_term_binary "$1"; then
		"$1" -version 2>/dev/null | head -1 || true
	fi
}

is_diag() {
	version=$(version_of "$(binary "$1")")
	case "$version" in
	*diag*) return 0 ;;
	*) return 1 ;;
	esac
}

is_gui() {
	args=$(proc_args "$1")
	[ -n "$args" ] || return 1
	second=$(printf '%s\n' "$args" | awk '{print $2}')
	case "${second:-}" in
	__core | __worker | __remote-proxy | tui | ctl | mcp | ls | attach | rename | icat | install-cli | uninstall-cli | input-source | help | version | -version)
		return 1
		;;
	esac
	return 0
}

# --- system and process state ---------------------------------------------

{
	echo "term hang report"
	echo "generated: $(date -u '+%Y-%m-%dT%H:%M:%SZ')"
	echo "host: $host"
	echo
	uname -a
	echo
	if [ "$uname_s" = Darwin ]; then
		sw_vers 2>/dev/null || true
		echo "cpu: $(sysctl -n machdep.cpu.brand_string 2>/dev/null || true)"
		echo "memory bytes: $(sysctl -n hw.memsize 2>/dev/null || true)"
	else
		cat /etc/os-release 2>/dev/null || true
		echo "cpus: $(nproc 2>/dev/null || true)"
		free -h 2>/dev/null || true
	fi
} >"$report/system.txt"

{
	echo "PID PPID %CPU %MEM RSS ELAPSED STAT COMMAND"
	for pid in $pids; do
		ps -p "$pid" -ww -o pid=,ppid=,pcpu=,pmem=,rss=,etime=,stat=,args= 2>/dev/null || echo "$pid (gone)"
	done
} >"$report/processes.txt"

# One version line per distinct binary.
: >"$report/versions.txt"
for pid in $pids; do
	exe=$(binary "$pid")
	[ -n "$exe" ] || continue
	is_term_binary "$exe" || continue
	if ! grep -qxF "$exe" "$report/binaries.txt" 2>/dev/null; then
		printf '%s\n' "$exe" >>"$report/binaries.txt"
		echo "== $exe" >>"$report/versions.txt"
		"$exe" -version >>"$report/versions.txt" 2>&1 || true
	fi
done
rm -f "$report/binaries.txt"

# --- Go stacks from diagnostic builds -------------------------------------

stampfile="$work/before-signal"
: >"$stampfile"
signalled=""
skipped=""
for pid in $pids; do
	if is_diag "$pid"; then
		if kill -USR1 "$pid" 2>/dev/null; then
			signalled="$signalled $pid"
		fi
	else
		skipped="$skipped $pid"
	fi
done
[ -n "$signalled" ] && sleep 1

tmp_candidates() {
	# The app writes to its os.TempDir(). Prefer the process's own TMPDIR,
	# then the shell's, then the per-user macOS directory.
	env_tmp=$(ps -Eww -p "$1" -o command= 2>/dev/null | tr ' ' '\n' | sed -n 's/^TMPDIR=//p' | head -1)
	for dir in "$env_tmp" "${TMPDIR:-}" "$(getconf DARWIN_USER_TEMP_DIR 2>/dev/null || true)" /tmp /private/tmp; do
		[ -n "$dir" ] && printf '%s\n' "$dir"
	done | awk '!seen[$0]++'
}

for pid in $signalled; do
	found=""
	for dir in $(tmp_candidates "$pid"); do
		file="$dir/term-stack-$pid.txt"
		if [ -f "$file" ]; then
			cp "$file" "$report/stack-$pid.txt"
			found="$file"
			break
		fi
	done
	if [ -z "$found" ]; then
		echo "pid $pid: SIGUSR1 handled but no term-stack-$pid.txt was found" >>"$report/notes.txt"
	fi
done
for pid in $skipped; do
	echo "pid $pid: not a diagnostic build (no 'diag' in -version); no Go stack dump" >>"$report/notes.txt"
done

# --- native samples and system reports ------------------------------------

if command -v sample >/dev/null 2>&1; then
	sampled=""
	for pid in $pids; do
		if is_gui "$pid"; then
			if sample "$pid" 3 -file "$report/sample-$pid.txt" >/dev/null 2>&1; then
				sampled="$sampled $pid"
			else
				echo "pid $pid: sample failed" >>"$report/notes.txt"
			fi
		fi
	done
	[ -n "$sampled" ] || echo "no GUI process found to sample" >>"$report/notes.txt"
else
	echo "sample(1) is not available; no native stacks collected" >>"$report/notes.txt"
fi

reports="$HOME/Library/Logs/DiagnosticReports"
if [ -d "$reports" ]; then
	mkdir -p "$report/diagnostic-reports"
	find "$reports" -maxdepth 1 -type f -mtime -2 -iname '*term*' -print 2>/dev/null |
		head -10 |
		while IFS= read -r f; do cp "$f" "$report/diagnostic-reports/" 2>/dev/null || true; done
fi

# --- explanation -----------------------------------------------------------

cat >"$report/README.txt" <<'EOF'
This archive was produced by term-hang-report.sh.

It contains:
  system.txt              OS, CPU, memory, date
  versions.txt            term -version for each running binary
  processes.txt           every collected process with CPU, RSS and command
  stack-<pid>.txt         all Go goroutine stacks (diagnostic builds only)
  sample-<pid>.txt        native macOS thread sample of the GUI
  diagnostic-reports/     recent macOS hang/crash reports mentioning term
  notes.txt               what could not be collected, if anything

Send the whole archive to the term developer. It can contain file paths and
terminal text in goroutine arguments; the files are private (0600) but treat
the archive as diagnostic data.
EOF

# --- archive ---------------------------------------------------------------

dest=${TERM_REPORT_DIR:-"$HOME/Desktop"}
if [ ! -d "$dest" ] || [ ! -w "$dest" ]; then
	dest=$PWD
fi
name="term-hang-$host-$stamp"
if [ "$uname_s" = Darwin ] && command -v ditto >/dev/null 2>&1; then
	archive="$dest/$name.zip"
	if ! ditto -c -k --keepParent --norsrc --noextattr "$report" "$archive"; then
		echo "term-hang-report: could not create $archive; files are in $report" >&2
		trap - EXIT
		exit 1
	fi
else
	archive="$dest/$name.tar.gz"
	if ! tar -czf "$archive" -C "$work" "$(basename "$report")"; then
		echo "term-hang-report: could not create $archive; files are in $report" >&2
		trap - EXIT
		exit 1
	fi
fi

printf '\nReport: %s\n' "$archive"
printf 'Send this file to the term developer.\n'
