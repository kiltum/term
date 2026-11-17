// Package policy holds the pure, testable decisions that govern untrusted
// terminal side effects: OSC 52 clipboard writes, bell and notification rate
// limiting, unsafe paste detection, display text sanitization and clipboard
// payload decoding.
//
// The package performs no I/O and touches no OS or UI API; the caller in
// internal/clientui executes the effects. Time is injected as a function so the
// rate limiters are deterministic in tests.
package policy

import "fmt"

// Action is the outcome of a clipboard policy decision.
type Action uint8

const (
	// ActionDeny rejects the write. It is the zero value so an unset policy
	// fails closed.
	ActionDeny Action = iota
	// ActionAsk requires explicit user confirmation before the write.
	ActionAsk
	// ActionAllow performs the write without prompting.
	ActionAllow
)

// String returns the configuration spelling of the action.
func (a Action) String() string {
	switch a {
	case ActionAllow:
		return "allow"
	case ActionAsk:
		return "ask"
	case ActionDeny:
		return "deny"
	default:
		return fmt.Sprintf("Action(%d)", uint8(a))
	}
}

// Clipboard policy values accepted by Decide. They are the same strings as the
// [clipboard] osc52 config key (internal/config), so the UI can pass the
// resolved config value directly.
const (
	PolicyAsk   = "ask"
	PolicyAllow = "allow"
	PolicyDeny  = "deny"
)

// MaxClipboardEncodedBytes matches the vt core's oscMaxClipboard cap on the
// encoded OSC 52 payload (100 KiB). The core drops larger payloads before it
// emits an event, so policy never sees one; the constant is kept here to make
// the relationship explicit and to let direct callers enforce the same bound.
const MaxClipboardEncodedBytes = 100 << 10 // 100 KiB of base64 text

// MaxClipboardBytes bounds the decoded size of an OSC 52 clipboard write. It
// is the largest text that a payload within MaxClipboardEncodedBytes can carry
// once base64 expands it by 4/3.
const MaxClipboardBytes = MaxClipboardEncodedBytes / 4 * 3

// Decide maps the configured OSC 52 write policy and the decoded payload size
// to an Action.
//
// payloadBytes is the number of decoded bytes that would be placed on the
// clipboard; use the length of the text returned by DecodeClipboard when
// starting from the raw event. Oversized (or negative) payloads are always
// denied, regardless of policy. Because the core already enforces the encoded
// cap, the oversize branch is defense in depth for callers that build events
// directly. An unknown policy string is denied so a malformed config never
// silently widens access.
func Decide(clipboardPolicy string, payloadBytes int) Action {
	if payloadBytes < 0 || payloadBytes > MaxClipboardBytes {
		return ActionDeny
	}
	switch clipboardPolicy {
	case PolicyAllow:
		return ActionAllow
	case PolicyAsk:
		return ActionAsk
	case PolicyDeny:
		return ActionDeny
	default:
		return ActionDeny
	}
}
