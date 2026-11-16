# Recorded benchmarks

One file per reference host, named `<goos>-<goarch>.txt`. Each file starts with
the recording date, host and toolchain, then six `go test -bench` runs per
benchmark so `benchstat` can report medians and variance. Baselines live in git
so a performance change can be reviewed as a diff instead of a claim.

## Record

```sh
make bench-record
# or choose a location/count:
make bench-record BENCH_COUNT=10 BENCH_FILE=/tmp/term-baseline.txt
```

The script runs the full module benchmark set:

```sh
go test -run '^$' -bench . -benchmem -count=6 ./...
```

Record on an idle machine. Commit a new file for a new architecture; update an
existing file only when the change is deliberate, and review the statistical
diff.

## Compare

`benchstat` is installed by `make tools` (pinned in the Makefile).

```sh
make bench-record BENCH_FILE=/tmp/term-new.txt
make bench-compare BENCH_NEW=/tmp/term-new.txt
# equivalent to: benchstat benchmarks/darwin-arm64.txt /tmp/term-new.txt
```

A change below benchstat's noise threshold is not evidence of a regression or an
improvement. Look at the `p` value and the confidence interval before acting.

## Release budgets

| Budget | Benchmark | Field |
|---|---|---|
| Parser ≥ 20 MB/s | `BenchmarkParserASCII`, `SGR`, `OSC`, `UTF8` | `MB/s` |
| Full software repaint < 15 ms | `BenchmarkDrawFull` | `ns/op` |
| Damaged-row repaint < 3 ms | `BenchmarkDrawDamage` | `ns/op` |
| Resize with reflow < 50 ms | `BenchmarkReflow` | `ns/op` |
| No per-cell allocation in hot paths | parser/input benchmarks | `allocs/op` |

`BenchmarkParserControlHeavy` deliberately clears the screen and moves the
cursor 4096 times per iteration, so its MB/s is not a parser throughput number;
use the text, SGR, OSC and UTF-8 cases for the budget. Cold start,
input-to-present latency and RSS are measured interactively (see
`docs/SMOKE.md`) because they need the window, event loop and a real frame.

## Reference baseline

`darwin-arm64.txt` was recorded on an Apple M4 (macOS 26.6.2, Go 1.27.4).
Medians from `benchstat`:

| Benchmark | Median |
|---|---|
| Parser ASCII | 56.6 MB/s |
| Parser SGR | 100 MB/s |
| Parser OSC | 58.9 MB/s |
| Parser UTF-8 (clusters) | 29.6 MB/s |
| Draw full 120x40 @28px | 10.32 ms |
| Draw 5 damaged rows | 1.66 ms |
| Reflow 120↔80 (200-line paragraph) | 70.2 µs |
| Scrollback search (2,000 lines) | 5.78 ms |
| Image protocol event | 32.4 µs |

Re-record rather than editing these numbers by hand.

## Benchmarks in the suite

- `vt`: parser inputs, reflow, scrollback search, image protocol and
  compositing, key/paste encoding.
- `internal/render`: full-frame and damaged-row software rendering.

Other packages have no benchmarks; `tests/tuitest` is a separate module and is
not part of this baseline.
