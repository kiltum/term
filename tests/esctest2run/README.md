# esctest2 runner

`tests/esctest2run` executes iTerm2's esctest2 suite against the headless VT
core. It starts `esctest.py` on a real PTY; the core parses the suite's escape
sequences and writes query replies back, so the same protocol path as the GUI is
exercised without a window.

The third-party checkout lives at `tests/esctest2` (not tracked by this module).

```sh
# from the repository root
go run ./tests/esctest2run -include CUPTests
make esctest2                 # per-class, fresh session per class
```

Useful flags:

- `-include <regex>` — esctest `--include`
- `-per-class` — one fresh terminal session per test class (recommended for
  baselines; avoids cross-class desync after a timeout)
- `-class-deadline 45s` — per-class wall-clock limit
- `-timeout 1.0` — esctest response timeout
- `-max-vt-level 4`
- `-logfile /tmp/esctest2-term.log`

The runner uses xterm as the expected terminal and `--xterm-checksum=334`, with
xterm-like default foreground/background colors.
