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
	EventImage
	// EventPointerShape requests a mouse-pointer shape. Text is the sanitized
	// xterm shape name, or empty for the default pointer.
	EventPointerShape
	// EventFont requests a font change from OSC 50. Text is the sanitized font
	// name; the application decides whether the policy allows the change.
	EventFont
	// EventProgramStatus reports an OSC 7501 record change. Program is never
	// nil.
	EventProgramStatus
)

// ImageAction tells the application what to do with an image event.
type ImageAction uint8

const (
	// ImagePut places an image at DocumentRow and Column.
	ImagePut ImageAction = iota + 1
	// ImageDelete removes one image id or placement. Zero fields widen it.
	ImageDelete
	// ImageDeleteAll removes every image placement in the session.
	ImageDeleteAll
	// ImageMove updates an existing placement after reflow. Only Key,
	// DocumentRow and Column are meaningful.
	ImageMove
	// ImageFrame carries animation frame data for a kitty image. Frame is
	// 1-based; frame 1 is the root image. Data/Format/Width/Height describe the
	// frame rectangle (full-frame only in this implementation).
	ImageFrame
	// ImageAnimate updates playback state, current frame, loop count or a
	// frame gap. Unspecified numeric fields are -1.
	ImageAnimate
	// ImageVirtual supplies the decoded source for a virtual placement created
	// with U=1. The UI displays it through U+10EEEE placeholder cells.
	ImageVirtual
)

// ImageEvent carries one inline-image request. The core parses and validates
// the protocol and computes the cell span; decoding to pixels is the
// application's job.
type ImageEvent struct {
	Action ImageAction

	// Key identifies this placement for later moves and deletes. Every image
	// gets one, including iTerm2 images whose protocol id is zero.
	Key uint32

	// ID and PlacementID identify a kitty image and placement. Both are zero
	// for iTerm2 images.
	ID          uint32
	PlacementID uint32

	// Data is the encoded image file (PNG/JPEG/GIF) or raw pixel data. Format
	// is "auto" (detect), "png", "rgb" or "rgba". The slice is owned by the
	// core and must not be modified; it may be shared with earlier events, so
	// readers must treat it as immutable.
	Data   []byte
	Format string

	// Width and Height are the source pixel dimensions.
	Width, Height int
	// DisplayWidth and DisplayHeight are the requested display size in pixels.
	DisplayWidth, DisplayHeight int

	// Cols and Rows are the cell span used for cursor movement and clipping.
	Cols, Rows int
	// Column is the starting cell column.
	Column int
	// DocumentRow is a monotonic document row: scrollback pushes plus the
	// cursor row. Subtract the current evicted count to map it to the retained
	// document used by selection and rendering. Reflow can grow the retained
	// scrollback beyond the push count, so after a resize this value may be
	// negative even though the placement is valid.
	DocumentRow int
	// XOffset and YOffset are pixel offsets inside the first cell.
	XOffset, YOffset int
	// Z is the kitty z-index.
	Z int

	// Animation fields (ImageFrame, ImageAnimate, and ImagePut for an animated
	// image). Frame and CurrentFrame are 1-based. FrameGap is milliseconds;
	// -1 means gapless and -2 means unspecified.
	Frame        int
	CurrentFrame int
	FrameGap     int
	// ImageWidth and ImageHeight are the full animation canvas dimensions.
	ImageWidth, ImageHeight int
	// FrameX/FrameY/FrameW/FrameH describe where frame data belongs in the
	// canvas. Full-frame animation uses 0,0,ImageWidth,ImageHeight.
	FrameX, FrameY, FrameW, FrameH int
	// Play is 0 for unchanged/stopped, 1 stop, 2 loading and 3 running.
	Play int
	// Loop is the kitty loop count: 0 unchanged, 1 infinite, n plays n-1
	// loops.
	Loop int
}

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

	// Image is set for EventImage.
	Image *ImageEvent

	// Program is set for EventProgramStatus. A report sets one record; a
	// Cleared status removes that id and every record below it, or every
	// record when the id is empty.
	Program *ProgramStatus
}

// PromptMark is stored on a scrollback/screen line for shell integration.
type PromptMark uint8

// Shell-integration prompt markers stored on lines.
const (
	PromptStart PromptMark = 1 << iota
	CommandStart
	OutputStart
)
