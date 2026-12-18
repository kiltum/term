#!/bin/sh
# term-hang-report.sh collects everything needed to debug a hung term into one
# archive, from another terminal. It never kills or restarts term.
#
# Usage: term-hang-report.sh [pid ...]
#
# Without arguments it finds every running term/term-gl/term-headless process.
# SIGUSR1 (Go goroutine stacks) is sent only to diagnostic builds, which print
# "diag" in `term -version`; a release package is left untouched. Native samples
# are collected for the GUI, core and worker processes.

set -u

usage() {
	cat <<'EOF'
Usage: term-hang-report.sh [PID ...]

Collects process state, Go stacks (diagnostic builds only), native samples of
the GUI/core/workers, versions and recent macOS hang reports into one archive.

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
home=${HOME:-}
stamp=$(date -u '+%Y%m%d-%H%M%S')
work=$(mktemp -d "${TMPDIR:-/tmp}/term-hang.XXXXXX") || {
	echo "term-hang-report: could not create a temporary directory" >&2
	exit 1
}
trap 'rm -rf "$work"' EXIT HUP INT TERM
report="$work/term-hang-report"
mkdir -p "$report" || {
	echo "term-hang-report: could not create $report" >&2
	exit 1
}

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

# Per-thread CPU/state snapshot. Useful when native sampling is unavailable.
if [ "$uname_s" = Darwin ]; then
	for pid in $pids; do
		ps -M -p "$pid" -ww >"$report/threads-$pid.txt" 2>/dev/null || rm -f "$report/threads-$pid.txt" 2>/dev/null || true
	done
fi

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

tmp_candidates() {
	# The app writes to its os.TempDir(). Prefer the process's own TMPDIR,
	# then the shell's, then the per-user macOS directory.
	env_tmp=$(ps -Eww -p "$1" -o command= 2>/dev/null | tr ' ' '\n' | sed -n 's/^TMPDIR=//p' | head -1)
	for dir in "$env_tmp" "${TMPDIR:-}" "$(getconf DARWIN_USER_TEMP_DIR 2>/dev/null || true)" /tmp /private/tmp; do
		[ -n "$dir" ] && printf '%s\n' "$dir"
	done | awk '!seen[$0]++'
}

if [ -n "$signalled" ]; then
	echo "term-hang-report: waiting for Go stack dumps (up to 30s)..." >&2
	remaining="$signalled"
	waited=0
	while [ "$waited" -lt 30 ]; do
		still=""
		for pid in $remaining; do
			found=""
			for dir in $(tmp_candidates "$pid"); do
				file="$dir/term-stack-$pid.txt"
				if [ -f "$file" ]; then
					if ! cp "$file" "$report/stack-$pid.txt" 2>/dev/null; then
						echo "pid $pid: could not copy $file" >>"$report/notes.txt"
					fi
					found=1
					break
				fi
			done
			[ -n "$found" ] || still="$still $pid"
		done
		remaining="$still"
		[ -n "$remaining" ] || break
		sleep 1
		waited=$((waited + 1))
	done
	for pid in $remaining; do
		echo "pid $pid: SIGUSR1 sent but no term-stack-$pid.txt was found after ${waited}s" >>"$report/notes.txt"
	done
fi
for pid in $skipped; do
	echo "pid $pid: not a diagnostic build (no 'diag' in -version); no Go stack dump" >>"$report/notes.txt"
done

# --- native samples and system reports ------------------------------------

# Run sample in a subshell so a crashed sample(1) cannot abort collection and
# its shell diagnostic is recorded in the log instead of scaring the tester.
try_sample() {
	ts_pid=$1
	ts_file=$2
	ts_log=$3
	shift 3
	rm -f "$ts_file" "$ts_log" 2>/dev/null || true
	if (if sample "$ts_pid" 3 "$@" -file "$ts_file" >"$ts_log" 2>&1; then ts_rc=0; else ts_rc=$?; fi
		printf 'sample exit status: %s\n' "$ts_rc" >>"$ts_log"
		exit "$ts_rc") 2>>"$ts_log" && [ -s "$ts_file" ]; then
		return 0
	fi
	rm -f "$ts_file" 2>/dev/null || true
	return 1
}

if command -v sample >/dev/null 2>&1; then
	sampled=""
	for pid in $pids; do
		log="$report/sample-$pid.log"
		if try_sample "$pid" "$report/sample-$pid.txt" "$log"; then
			sampled="$sampled $pid"
			rm -f "$log" 2>/dev/null || true
		elif try_sample "$pid" "$report/sample-$pid.txt" "$log" -mayDie; then
			sampled="$sampled $pid"
			rm -f "$log" 2>/dev/null || true
		else
			echo "pid $pid: sample failed; see sample-$pid.log" >>"$report/notes.txt"
			[ -s "$log" ] || rm -f "$log" 2>/dev/null || true
		fi
	done
	[ -n "$sampled" ] || echo "no process could be sampled" >>"$report/notes.txt"
else
	echo "sample(1) is not available; no native stacks collected" >>"$report/notes.txt"
fi

reports="$home/Library/Logs/DiagnosticReports"
if [ -n "$home" ] && [ -d "$reports" ]; then
	mkdir -p "$report/diagnostic-reports" 2>/dev/null || true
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
  threads-<pid>.txt       per-thread snapshot (macOS ps -M)
  stack-<pid>.txt         all Go goroutine stacks (diagnostic builds only)
  sample-<pid>.txt        native macOS thread sample
  sample-<pid>.log        sample error output, when sampling failed
  diagnostic-reports/     recent macOS hang/crash reports mentioning term
  notes.txt               what could not be collected, if anything

Send the whole archive to the term developer. It can contain file paths and
terminal text in goroutine arguments; the files are private (0600) but treat
the archive as diagnostic data.
EOF

# --- archive ---------------------------------------------------------------

print_destinations() {
	if [ -n "${TERM_REPORT_DIR:-}" ]; then
		printf '%s\n' "$TERM_REPORT_DIR"
	fi
	if [ -n "$home" ]; then
		printf '%s\n' "$home/Desktop" "$home/Downloads"
	fi
	printf '%s\n' "${PWD:-}"
	if [ -n "$home" ]; then
		printf '%s\n' "$home"
	fi
	if [ "$uname_s" = Darwin ]; then
		dir=$(getconf DARWIN_USER_TEMP_DIR 2>/dev/null || true)
		[ -n "$dir" ] && printf '%s\n' "$dir"
	fi
	printf '%s\n' "${TMPDIR:-/tmp}" /tmp /private/tmp
}

# can_write_dir proves the directory is writable now; -w alone does not catch
# macOS privacy restrictions (Desktop/Documents/Downloads).
can_write_dir() {
	[ -d "$1" ] || return 1
	probe="$1/.term-hang-probe.$$"
	if ( : >"$probe" ) 2>/dev/null; then
		rm -f "$probe" 2>/dev/null || true
		return 0
	fi
	return 1
}

run_quiet() {
	if (if "$@" >/dev/null 2>&1; then exit 0; else exit 1; fi) 2>/dev/null; then
		return 0
	fi
	return 1
}

write_archive_to() {
	wa_dir=$1
	if [ "$uname_s" = Darwin ] && command -v ditto >/dev/null 2>&1; then
		tmp="$wa_dir/$name.zip.tmp.$$"
		rm -f "$tmp" 2>/dev/null || true
		if run_quiet ditto -c -k --keepParent --norsrc --noextattr "$report" "$tmp" &&
			[ -s "$tmp" ] && mv -f "$tmp" "$wa_dir/$name.zip" 2>/dev/null; then
			printf '%s\n' "$wa_dir/$name.zip"
			return 0
		fi
		rm -f "$tmp" 2>/dev/null || true
	fi
	if command -v tar >/dev/null 2>&1; then
		tmp="$wa_dir/$name.tar.gz.tmp.$$"
		rm -f "$tmp" 2>/dev/null || true
		if run_quiet tar -czf "$tmp" -C "$work" "$report_name" &&
			[ -s "$tmp" ] && mv -f "$tmp" "$wa_dir/$name.tar.gz" 2>/dev/null; then
			printf '%s\n' "$wa_dir/$name.tar.gz"
			return 0
		fi
		rm -f "$tmp" 2>/dev/null || true
	fi
	# Last resort: copy the report directory itself so it is visible.
	cp_dest="$wa_dir/$name"
	if [ ! -e "$cp_dest" ] && run_quiet cp -R "$report" "$cp_dest"; then
		printf '%s\n' "$cp_dest"
		return 0
	fi
	return 1
}

name="term-hang-$host-$stamp"
report_name=$(basename "$report")
destinations="$work/destinations.txt"
print_destinations | awk 'NF && !seen[$0]++' >"$destinations"

archive=""
while IFS= read -r dest; do
	can_write_dir "$dest" || continue
	archive=$(write_archive_to "$dest") || archive=""
	[ -n "$archive" ] && break
done <"$destinations"

if [ -z "$archive" ]; then
	echo "term-hang-report: could not create an archive in any writable destination" >&2
	echo "term-hang-report: raw report files are in $report" >&2
	trap - EXIT
	exit 1
fi

printf '\nReport: %s\n' "$archive"
printf 'Send this file to the term developer.\n'
