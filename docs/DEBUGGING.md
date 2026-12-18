# Debugging a hang

## One command

If the window stops responding (spinning beachball, keys do nothing), run this
from another terminal:

```sh
# from a source checkout
./scripts/term-hang-report.sh

# from the app bundle (no checkout needed)
/Applications/term.app/Contents/Resources/term-hang-report.sh
```

It prints the path of one archive and does not kill or restart `term`. Send
that archive with the bug report. It contains the system/version, the process
list with CPU and memory, per-thread snapshots, Go goroutine stacks, a native
sample of the GUI when `sample(1)` works, recent macOS hang reports and a short
README. Sampling or archive failures do not discard the report: it falls back
to other writable locations (Downloads, the current directory, home, temp) and
always prints the path it wrote.

The script finds every `term`/`term-gl`/`term-headless` process (GUI, core,
workers). Pass a PID if you want to target one: `term-hang-report.sh 1234`.

**Go stacks need a diagnostic build.** `make local` installs one and
`make package DIAG=1` builds one for a tester; `term -version` then ends with
`diag`. The release package from plain `make package` is a clean build: the
script still collects everything else but skips the signal, because SIGUSR1
there has its normal (terminating) action.

The rest of this page is what the script does and how to do it by hand.

## 1. Find the process

```sh
# packaged app
pgrep -fl 'term.app/Contents/MacOS/term'
# source build
pgrep -fl 'bin/term'
```

The GUI line has no `__core` or `__worker` suffix. `term-gl` means the OpenGL
fallback is in use. Note the PID and the build identity:

```sh
/Applications/term.app/Contents/MacOS/term -version   # or ./bin/term -version
sw_vers
uname -m
```

## 2. Ask the hung process for all Go stacks (does not kill it)

Diagnostic builds only. Send `SIGUSR1` to the GUI process:

```sh
kill -USR1 <pid>
```

`term` installs the handler before any UI or protocol loop starts, so this
works even when the window is stuck. It writes:

```
$TMPDIR/term-stack-<pid>.txt        # 0600; version, args and every goroutine stack
```

On macOS `getconf DARWIN_USER_TEMP_DIR` prints that directory if `$TMPDIR`
differs. The process also logs `diagnostic dump written` at warn level when
stderr is visible. The same signal works on the core and worker PIDs.

If the file does not appear, the Go runtime itself could not run the handler.
Use the native sample in the next step.

## 3. Native stacks and CPU

```sh
sample <pid> 3 -file /tmp/term-sample.txt
ps -o pid,ppid,pcpu,rss,command -p <pid>
```

`sample` is part of macOS and needs no developer tools or permissions. In
Activity Monitor, select the process and use the gear menu → “Sample Process”.
The sample shows which OS thread is spinning or blocked (for example in a
syscall or cgo) even when Go cannot answer.

Also check the other `term` processes (`__core`, `__worker`): if one of them is
at 100% CPU, say so; the hang may be waiting on it.

## 4. Optional: logs and system reports

```sh
# launch once from a terminal so stderr is visible
TERM_DEBUG=1 /Applications/term.app/Contents/MacOS/term

# macOS may have written an automatic hang report
ls -t ~/Library/Logs/DiagnosticReports | grep -i -E 'term|hang' | head
```

## 5. Isolate the bell path

Holding Delete on an empty prompt makes the shell emit BEL. To rule the audible
bell and its `osascript` child out, run once with bells muted:

```sh
mkdir -p /tmp/term-nobell
printf '[bell]\nsound = false\nvisual = false\n' > /tmp/term-nobell/config.toml
/Applications/term.app/Contents/MacOS/term -config /tmp/term-nobell/config.toml
```

If it no longer hangs, the bug is in the bell effect; if it still hangs, it is
in input/render. Either way, send the archive from the one-command section.

## What to send

The archive printed by `term-hang-report.sh`. If you collected by hand:

- `term -version`, `sw_vers`, `uname -m`
- `term-stack-<pid>.txt`
- `/tmp/term-sample.txt`
- the `ps` line for the GUI and for the `__core`/`__worker` processes
- whether the muted-bell run hangs

The stack dump can contain paths and terminal text from goroutine arguments;
it is written `0600`, so share it deliberately.

## Linux

`term-hang-report.sh` works the same way: `kill -USR1` writes the dump, there
is no `sample`, and recent system reports are not collected. For native stacks
use `gdb -p <pid> -batch -ex 'thread apply all bt'` when gdb is installed, or
send `SIGQUIT` to get Go's stack dump on stderr (this one exits the process).
