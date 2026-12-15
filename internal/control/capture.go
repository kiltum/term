package control

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// CaptureOptions controls how much text Capture reads and how it is joined.
type CaptureOptions struct {
	// Scrollback includes up to this many retained rows above the visible
	// screen. Zero captures only the visible grid.
	Scrollback int
	// JoinWrapped joins soft-wrapped rows without inserting a newline.
	JoinWrapped bool
	// MaxBytes truncates the result to the most recent bytes. Zero uses
	// DefaultCaptureBytes.
	MaxBytes int
}

// DefaultCaptureBytes bounds one captured screen.
const DefaultCaptureBytes = 256 << 10

// maxHistoryPage is the row block requested from the core.
const maxHistoryPage = 64

// CursorInfo is the captured cursor position.
type CursorInfo struct {
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Visible bool   `json:"visible"`
	Style   string `json:"style,omitempty"`
	Blink   bool   `json:"blink"`
}

// Capture is one pane's text and metadata.
type Capture struct {
	PaneID    protocol.PaneID `json:"pane_id"`
	Cols      int             `json:"cols"`
	Rows      int             `json:"rows"`
	Title     string          `json:"title,omitempty"`
	CWD       string          `json:"cwd,omitempty"`
	Cursor    CursorInfo      `json:"cursor"`
	Modes     vt.Modes        `json:"modes"`
	Text      string          `json:"text"`
	Truncated bool            `json:"truncated,omitempty"`
}

// Capture reads a pane's visible grid and optionally its scrollback tail.
func (s *Session) Capture(ctx context.Context, id protocol.PaneID, opts CaptureOptions) (Capture, error) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultCaptureBytes
	}
	if opts.Scrollback > 0 {
		if err := s.fetchHistory(ctx, id, opts.Scrollback); err != nil {
			return Capture{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.panes[id]
	if p == nil {
		return Capture{}, ErrNoPane
	}
	return capturePane(p, opts), nil
}

func capturePane(p *pane, opts CaptureOptions) Capture {
	cols, rows := p.mirror.Size()
	sb := p.mirror.ScrollbackLen()
	start := sb
	if opts.Scrollback > 0 {
		start = sb - opts.Scrollback
		if start < 0 {
			start = 0
		}
	}
	lines := visibleLines(p.mirror, start, sb+rows, opts.JoinWrapped)
	lines = trimBlankEdges(lines)
	text := strings.Join(lines, "\n")
	truncated := false
	if len(text) > opts.MaxBytes {
		text = truncateTail(text, opts.MaxBytes)
		truncated = true
	}
	cur := p.mirror.Cursor()
	return Capture{
		PaneID:    p.id,
		Cols:      cols,
		Rows:      rows,
		Title:     p.mirror.Title(),
		CWD:       p.mirror.CWD(),
		Cursor:    CursorInfo{X: cur.X, Y: cur.Y, Visible: cur.Visible, Style: cursorStyleName(cur.Style), Blink: cur.Blink},
		Modes:     p.mirror.Modes(),
		Text:      text,
		Truncated: truncated,
	}
}

func cursorStyleName(style vt.CursorStyle) string {
	switch style {
	case vt.CursorBlock:
		return "block"
	case vt.CursorBar:
		return "bar"
	case vt.CursorUnderline:
		return "underline"
	default:
		return "block"
	}
}

// visibleLines renders document rows [start,end) as text.
func visibleLines(m interface {
	DocumentRow(int) []vt.Cell
	Wrapped(int) bool
	CellText(vt.Cell) string
}, start, end int, joinWrapped bool,
) []string {
	var (
		lines   []string
		wrapped strings.Builder
	)
	for doc := start; doc < end; doc++ {
		cells := m.DocumentRow(doc)
		if cells == nil {
			if joinWrapped && wrapped.Len() > 0 {
				continue
			}
		}
		wrapped.WriteString(strings.TrimRight(cellsText(m.CellText, cells), " "))
		if joinWrapped && m.Wrapped(doc) {
			continue
		}
		lines = append(lines, wrapped.String())
		wrapped.Reset()
	}
	if wrapped.Len() > 0 {
		lines = append(lines, wrapped.String())
	}
	return lines
}

func cellsText(cellText func(vt.Cell) string, cells []vt.Cell) string {
	var b strings.Builder
	for _, c := range cells {
		b.WriteString(cellText(c))
	}
	return b.String()
}

// trimBlankEdges removes empty rows above and below the used screen area.
func trimBlankEdges(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

// truncateTail keeps the most recent bytes, starting at a rune boundary.
func truncateTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := len(s) - limit
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}

// fetchHistory requests missing scrollback pages until the last want rows
// above the visible screen are present. Requests from one session are
// serialized so replies cannot cross.
func (s *Session) fetchHistory(ctx context.Context, id protocol.PaneID, want int) error {
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		p := s.panes[id]
		if p == nil {
			s.mu.Unlock()
			return ErrNoPane
		}
		sb := p.mirror.ScrollbackLen()
		start := sb - want
		if start < 0 {
			start = 0
		}
		missing := -1
		for doc := start; doc < sb; doc++ {
			if !p.history[doc] {
				missing = doc
				break
			}
		}
		ch := s.waitChanLocked()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return ErrClosed
		}
		if missing < 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("control: timed out fetching scrollback")
		}
		rows := maxHistoryPage
		if remaining := sb - missing; remaining < rows {
			rows = remaining
		}
		if err := s.conn.Send(&protocol.PaneScrollRequest{
			PaneID:      id,
			FirstDocRow: uint64(missing),
			MaxRows:     uint32(rows),
		}); err != nil {
			return fmt.Errorf("control: scrollback request: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
			return errors.New("control: timed out waiting for scrollback")
		case <-ch:
		}
	}
}
