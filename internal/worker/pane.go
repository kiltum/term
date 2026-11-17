// Package worker runs one pane's PTY and terminal screen. It is the headless
// material behind a core pane process: it owns the vt.Screen, produces full
// snapshots and damage state, and forwards terminal events. Wire encoding lives
// in internal/protocol; this package stays transport-neutral.
package worker

import (
	"errors"

	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

// Config starts one pane worker.
type Config struct {
	// PaneID is the core's stable pane identifier. Zero is allowed in tests.
	PaneID uint64
	// CellW/CellH are the controller's cell metrics in device pixels. They
	// seed XTWINOPS pixel reports; zero uses the session defaults.
	CellW, CellH int
	// Session configures the PTY and initial screen. Init may apply session
	// color/scrollback defaults before output is read.
	Session session.Config
}

// Pane is one PTY-backed terminal pane. It is not safe for concurrent calls;
// the worker process or test loop drives it.
type Pane struct {
	id           uint64
	sess         *session.Session
	cellW, cellH int
}

// Start starts the pane's PTY and reader loop.
func Start(cfg Config) (*Pane, error) {
	sess, err := session.Start(cfg.Session)
	if err != nil {
		return nil, err
	}
	p := &Pane{id: cfg.PaneID, sess: sess, cellW: cfg.CellW, cellH: cfg.CellH}
	if p.cellW > 0 && p.cellH > 0 {
		sess.WithScreen(func(sc *vt.Screen) { sc.SetCellSize(p.cellW, p.cellH) })
	}
	return p, nil
}

// ID returns the core pane identifier.
func (p *Pane) ID() uint64 { return p.id }

// Write sends input bytes to the PTY.
func (p *Pane) Write(b []byte) error { return p.sess.Write(b) }

// Resize changes the VT grid and the PTY window size.
func (p *Pane) Resize(cols, rows int) error { return p.sess.Resize(cols, rows) }

// ResizePixels updates the TIOCSWINSZ pixel dimensions.
func (p *Pane) ResizePixels(cols, rows, pxW, pxH int) error {
	if cols > 0 && rows > 0 {
		p.cellW, p.cellH = pxW/cols, pxH/rows
	}
	return p.sess.ResizePixels(cols, rows, pxW, pxH)
}

// CellSize returns the last known cell metrics in device pixels.
func (p *Pane) CellSize() (w, h int) { return p.cellW, p.cellH }

// Size returns the current PTY grid.
func (p *Pane) Size() (cols, rows int) { return p.sess.Size() }

// Modes returns the current terminal modes.
func (p *Pane) Modes() vt.Modes { return p.sess.Modes() }

// ScrollbackLen returns retained scrollback rows.
func (p *Pane) ScrollbackLen() int { return p.sess.ScrollbackLen() }

// Dir returns the initial working directory.
func (p *Pane) Dir() string { return p.sess.Dir() }

// PID returns the child process id.
func (p *Pane) PID() int { return p.sess.PID() }

// Damage reports output activity for wakeups.
func (p *Pane) Damage() <-chan struct{} { return p.sess.Damage() }

// Done closes when the child exits.
func (p *Pane) Done() <-chan struct{} { return p.sess.Done() }

// Err returns the child exit error, if any.
func (p *Pane) Err() error { return p.sess.Err() }

// Close closes the PTY and child process group.
func (p *Pane) Close() { p.sess.Close() }

// Row is one changed visible row. Y is the visible row index, not a document
// coordinate.
type Row struct {
	Y       int
	Cells   []vt.Cell
	Wrapped bool
}

// Frame is a transport-neutral pane update. A full frame contains every visible
// row; a damage frame contains the rows named by Damage and the always-current
// state. Clusters and Links cover only the rows in this frame.
type Frame struct {
	PaneID          uint64
	Cols, Rows      int
	CellW, CellH    int
	Scrollback      int
	ScrollbackTotal uint64
	Damage          vt.Damage
	UpdateRows      []Row
	Clusters        map[uint32]string
	Links           map[uint32]vt.Hyperlink

	Cursor          vt.Cursor
	CursorOverrides vt.CursorOverrides
	Modes           vt.Modes
	Colors          vt.ColorOverrides
	Reverse         bool
	Title           string
	CWD             string
	Events          []vt.Event
}

// TakeFrame gathers a full or damaged update and drains pending events. A full
// frame is used on attach; damaged frames follow output. If the screen reports a
// full damage, rows is forced full even when full was false.
func (p *Pane) TakeFrame(full bool) *Frame {
	f := &Frame{PaneID: p.id, Clusters: make(map[uint32]string), Links: make(map[uint32]vt.Hyperlink)}
	p.sess.WithScreen(func(sc *vt.Screen) {
		cols, rows := sc.Size()
		d := sc.TakeDamage()
		if full || d.Full {
			full = true
		}
		f.Cols, f.Rows = cols, rows
		f.CellW, f.CellH = p.cellW, p.cellH
		f.Scrollback = sc.ScrollbackLen()
		f.ScrollbackTotal = uint64(max(0, sc.ScrollbackTotal()))
		f.Damage = d
		if full {
			f.Damage = vt.Damage{Full: true}
		}
		f.Cursor = sc.Cursor()
		f.CursorOverrides = sc.CursorOverrides()
		f.Modes = sc.Modes()
		f.Colors = sc.ColorOverrides()
		f.Reverse = sc.ReverseVideo()
		f.Title = sc.Title()
		f.CWD = sc.CWD()
		f.Events = sc.DrainEvents()

		indices := damagedRows(d, full, rows)
		if len(indices) == 0 {
			return
		}
		f.UpdateRows = make([]Row, len(indices))
		for i, y := range indices {
			cells := sc.Row(y)
			f.UpdateRows[i] = Row{Y: y, Cells: append([]vt.Cell(nil), cells...), Wrapped: sc.RowWrapped(y)}
			for _, c := range cells {
				if c.Cluster != 0 {
					if _, ok := f.Clusters[c.Cluster]; !ok {
						f.Clusters[c.Cluster] = sc.CellText(c)
					}
				}
				if c.Link != 0 {
					if _, ok := f.Links[c.Link]; !ok {
						if link, ok := sc.Hyperlink(c.Link); ok {
							f.Links[c.Link] = link
						}
					}
				}
			}
		}
	})
	return f
}

// damagedRows returns the visible row indices present in a frame. A full frame
// contains every row; a damage frame contains only the damaged rows.
func damagedRows(d vt.Damage, full bool, rows int) []int {
	if full {
		out := make([]int, rows)
		for i := range out {
			out[i] = i
		}
		return out
	}
	out := make([]int, 0, len(d.Rows))
	for _, y := range d.Rows {
		if y >= 0 && y < rows {
			out = append(out, y)
		}
	}
	return out
}

// History is a copied scrollback page. First is the absolute row of Rows[0]
// (0 = oldest retained scrollback line).
type History struct {
	First    int
	Rows     [][]vt.Cell
	Wrapped  []bool
	Clusters map[uint32]string
	Links    map[uint32]vt.Hyperlink
}

// TakeHistory returns a copied scrollback page, clamped to retained lines.
func (p *Pane) TakeHistory(first, count int) (*History, error) {
	if count < 1 {
		return nil, errors.New("worker: history count must be positive")
	}
	if first < 0 {
		first = 0
	}
	h := &History{First: first, Clusters: make(map[uint32]string), Links: make(map[uint32]vt.Hyperlink)}
	p.sess.WithScreen(func(sc *vt.Screen) {
		sb := sc.ScrollbackLen()
		if first >= sb {
			return
		}
		if first+count > sb {
			count = sb - first
		}
		h.Rows = make([][]vt.Cell, count)
		h.Wrapped = make([]bool, count)
		for i := 0; i < count; i++ {
			doc := first + i
			cells := sc.ScrollbackRow(doc)
			h.Rows[i] = append([]vt.Cell(nil), cells...)
			h.Wrapped[i] = sc.ScrollbackWrapped(doc)
			for _, c := range cells {
				if c.Cluster != 0 {
					if _, ok := h.Clusters[c.Cluster]; !ok {
						h.Clusters[c.Cluster] = sc.CellText(c)
					}
				}
				if c.Link != 0 {
					if _, ok := h.Links[c.Link]; !ok {
						if link, ok := sc.Hyperlink(c.Link); ok {
							h.Links[c.Link] = link
						}
					}
				}
			}
		}
	})
	return h, nil
}
