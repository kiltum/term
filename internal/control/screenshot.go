package control

import (
	"fmt"
	"image"
	"image/draw"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/vt"
)

// Screenshot caps keep an MCP response bounded on very large grids.
const (
	maxScreenshotPixels = 16 << 20
	maxScreenshotDim    = 8192
)

// Screenshot renders the pane's visible screen to an RGBA image with the
// software renderer and the embedded Go Mono font. It reads the client-side
// mirror, so it needs no display server, window, or macOS screen-recording
// permission. The image is the terminal grid only: no tab bar, padding,
// selection or scrollback.
func (s *Session) Screenshot(id protocol.PaneID, fontPx int) (*image.RGBA, error) {
	if fontPx <= 0 {
		fontPx = 14
	}
	r, err := render.New(fontPx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.panes[id]
	if p == nil {
		return nil, ErrNoPane
	}
	cols, rows := p.mirror.Size()
	cellW, cellH := r.CellSize()
	width, height := cols*cellW, rows*cellH
	if width > maxScreenshotDim || height > maxScreenshotDim || int64(width)*int64(height) > maxScreenshotPixels {
		return nil, fmt.Errorf("control: screenshot %dx%d px is too large (cap %d px per side, %d px total)", width, height, maxScreenshotDim, maxScreenshotPixels)
	}
	r.Resize(width, height)
	r.Draw(p.mirror, vt.Damage{Full: true}, render.View{CursorOn: true})
	src := r.Image()
	out := image.NewRGBA(src.Bounds())
	draw.Draw(out, out.Bounds(), src, image.Point{}, draw.Src)
	return out, nil
}
