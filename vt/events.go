package vt

// EventKind identifies a side effect the terminal core wants the application
// to perform. The core never performs these itself.
type EventKind uint8

// Event kinds.
const (
	EventTitle EventKind = iota + 1
	EventIconTitle
	EventBell
	EventCWD
	EventNotification
	EventClipboard
	EventPrompt
)

// Event is emitted by the core when a sequence requests an application-level
// action. Drain them with Screen.DrainEvents.
type Event struct {
	Kind EventKind

	// Text carries the title (title events), URI (CWD), or notification body
	// depending on Kind.
	Text string

	// Title and Body are used by EventNotification.
	Title string
	Body  string

	// Clipboard fields (EventClipboard). Data is the raw base64 payload.
	// Query is true for OSC 52 reads, which the core does not answer.
	Selection string
	Data      string
	Query     bool

	// Prompt fields (EventPrompt): Kind is 'A', 'B', 'C' or 'D'; ExitCode is
	// -1 when the sequence did not include one.
	PromptKind byte
	ExitCode   int
}

// PromptMark is stored on a scrollback/screen line for shell integration.
type PromptMark uint8

// Shell-integration prompt markers stored on lines.
const (
	PromptStart PromptMark = 1 << iota
	CommandStart
	OutputStart
)
