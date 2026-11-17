package core

import "errors"

var (
	// ErrSessionNotFound reports that no session has the requested ID.
	ErrSessionNotFound = errors.New("core: session not found")
	// ErrTabNotFound reports that no tab has the requested ID.
	ErrTabNotFound = errors.New("core: tab not found")
	// ErrPaneNotFound reports that no pane has the requested ID.
	ErrPaneNotFound = errors.New("core: pane not found")
	// ErrClientNotFound reports that no client has the requested ID.
	ErrClientNotFound = errors.New("core: client not found")
	// ErrNodeNotFound reports that no internal split node has the requested ID.
	ErrNodeNotFound = errors.New("core: split node not found")
	// ErrInvalidRatio reports a non-finite split ratio.
	ErrInvalidRatio = errors.New("core: invalid split ratio")
	// ErrInvalidSplitDirection reports a split direction outside SplitRight and
	// SplitDown.
	ErrInvalidSplitDirection = errors.New("core: invalid split direction")
	// ErrInvalidAttachMode reports an attach mode outside AttachController and
	// AttachObserver.
	ErrInvalidAttachMode = errors.New("core: invalid attach mode")
	// ErrControllerExists reports an attempt to attach a second controller to a
	// session. Use SetController to promote an attached observer explicitly.
	ErrControllerExists = errors.New("core: session already has a controller")
	// ErrClientNotAttached reports that a client is not attached to the named
	// session.
	ErrClientNotAttached = errors.New("core: client is not attached to session")
	// ErrPaneNotLive reports a liveness transition from an exited or crashed
	// pane.
	ErrPaneNotLive = errors.New("core: pane is not live")
	// ErrIDExhausted reports that a monotonic ID counter has reached its limit.
	ErrIDExhausted = errors.New("core: ID space exhausted")
)
