# Third-party test provenance

## tests/esctest2 — esctest2 (GPL-2.0)

- Upstream: <https://github.com/ThomasDickey/esctest2>
- Pinned commit: `2798f12149a19c3295e9b4853ab2da4b2eff1b2b`
  (2026-09-13, "define SGR_xxx symbols in esccmd.py ...")
- License: GNU General Public License v2.0 (`tests/esctest2/LICENSE`).
- Acquisition: registered as a git submodule in `.gitmodules` at the commit
  above. A fresh clone reproduces the checkout with:

  ```sh
  git submodule update --init tests/esctest2
  ```

The checkout is third-party Python code and is not part of the Go module. It is
executed by `tests/esctest2run` on a real PTY; see `docs/TESTING.md`.

## tests/tuitest — tuitest (MIT)

- Upstream: <https://github.com/Gaurav-Gosain/tuitest>
- Pinned commit: `5eaf2bcaac7e20f8bb605cbfd3dd14f92c5a1b28`
  (2026-10-15), the current upstream commit when it was vendored.
- License: MIT (`tests/tuitest/LICENSE`).
- Local changes on top of upstream:
  - `term_vtdiff_test.go` — this repository's differential harness, not
    upstream.
  - `testdata/vtcorpus/*` — curated comparison corpus added for the
    differential tests.
  - `go.mod` / `go.sum` — a `replace github.com/kiltum/term => ../../` line so
    the module tests the working tree.

`tests/tuitest` is a separate Go module with its own dependency graph. It is
not built, vetted or linted by the root module's `go test ./...`, `make lint` or
`make fmt-check`.

## tests/osc7501.sh — Rex program-status examples

- Upstream: Rex Docs, “Program Status Protocol (OSC 7501)”, revision 0.4
  (2026-10-10), <https://www.superlogical.com/rex/docs/build/program-status>.
- Local changes: script form only; the sequence examples are the upstream
  ones. The protocol reference lives in
  `docs/reference/osc-7501-program-status.md`.
