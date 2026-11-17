// Package core implements the pure, headless workspace model of the M6 core:
// sessions, tabs, split trees, panes, liveness and client attachments.
//
// The package owns logical topology only. It never touches a PTY, a
// vt.Screen, a renderer, an IPC socket or a process. Pixel layout, fonts and
// terminal content belong to clients and pane workers; the core exposes
// session/tab/pane IDs, split orientation, ratios and liveness so protocol
// handlers can turn them into messages.
//
// # Model
//
// A Workspace contains Sessions. A Session is a named workspace with an
// ordered list of Tabs and one active tab. A Tab is a binary split tree with
// one active pane. A Pane has a stable ID, a title, a liveness state and an
// exit code. Clients attach to a session; at most one is the controller and
// any number of observers may attach. Detaching a client never changes pane or
// session liveness.
//
// # Liveness
//
// A pane is live while it is starting or running. Exited and crashed panes are
// unhealthy but remain in the topology so clients can observe the failure;
// they are removed by ClosePane, by closing their tab/session, or by
// ReapDeadPanes. A session ends when its last live pane is removed. Closing
// the final pane of a tab removes the tab, and an empty last tab removes the
// session. Whether a workspace still has sessions is reported by
// HasSessions/Empty.
//
// # Assumptions and open decisions
//
// The M6 documents leave a few policies to the protocol layer. This package
// chooses the simplest defensible model:
//
//   - A Workspace is one core epoch. IDs are allocated monotonically per kind
//     and are never reused inside a workspace; a restarted core creates a new
//     Workspace and therefore a new epoch.
//   - Marking a pane exited or crashed only records liveness. It does not
//     remove the pane or end the session; the close policy decides when to
//     call ClosePane or ReapDeadPanes. This keeps a crash visible to clients.
//   - Closing the last live pane ends the session even if unhealthy panes are
//     still attached; those panes are dropped with the session.
//   - New tabs become active. A new split becomes the active pane of its tab
//     and its tab becomes active. Closing the active pane promotes the first
//     live pane in that tab, falling back to its first pane. Closing a tab that
//     was active promotes the tab that shifts into its position (or the last
//     remaining tab).
//   - A client has at most one session attachment. Attaching a second
//     controller is rejected instead of silently demoting; SetController is
//     the explicit promotion path. Detaching the controller leaves the session
//     without a controller and does not promote an observer.
//   - Ratios are fractions assigned to the first child in [MinRatio,
//     MaxRatio]. Out-of-range finite values are clamped; NaN and infinities
//     are rejected. The core stores no pixel sizes.
//
// # Concurrency
//
// A Workspace is safe for concurrent use by protocol handlers. It is guarded
// by one mutex, starts no goroutines, performs no I/O and uses no clocks or
// randomness, so it is deterministic and testable. Create a workspace with
// NewWorkspace; the zero value is not usable.
package core
