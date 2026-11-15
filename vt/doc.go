// Package vt implements the headless terminal core: an ANSI/VT parser and a
// screen model with no UI, OS, clock or I/O dependencies.
//
// Everything in this package is deterministic and testable from bytes alone:
// feed input to the parser, inspect the resulting screen, and collect the
// response bytes that the session must write back to the PTY. See
// docs/ARCHITECTURE.md for the invariants this package must preserve.
package vt
