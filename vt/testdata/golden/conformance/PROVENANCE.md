# Conformance golden provenance

These `.golden` files are generated from the byte scripts in
`vt/conformance_test.go`, which are written for this project from the DEC ANSI
specification, xterm's `ctlseqs` documentation and the esctest2 expectations.
No third-party fixture corpus is vendored here yet.

Regenerate them with:

```sh
go test ./vt -run TestConformance -update
```

Always review the diff before committing it: the golden files are the protocol's
recorded source of truth. When an external corpus (WezTerm, Ghostty or xterm) is
imported, add its upstream URL, commit and license here before committing the
fixtures.
