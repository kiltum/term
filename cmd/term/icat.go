package main

// term icat: a small built-in image viewer using the kitty graphics protocol.
//
// It is intentionally dependency-free and streams PNG frames. Animated GIFs
// use kitty animation frames (a=f/a=a); --unicode-placeholder uses U=1 and
// U+10EEEE cells so the image participates in the terminal grid.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	"image/png"
	_ "image/png"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/kiltum/term/vt"
)

type imageFrame struct {
	png   []byte
	delay int // milliseconds
}

func runICat(args []string) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, _ = fmt.Fprint(os.Stdout, "Usage: term icat [flags] <image>...\n\n")
		_, _ = fmt.Fprint(os.Stdout, "Display PNG/JPEG/GIF images inline through the kitty graphics protocol.\n\nFlags:\n")
		fs := flag.NewFlagSet("icat", flag.ContinueOnError)
		fs.SetOutput(os.Stdout)
		_ = fs.Int("cols", 0, "fit width in terminal cells (0 = natural, capped to the terminal)")
		_ = fs.Int("rows", 0, "fit height in terminal cells (0 = natural, capped to the terminal)")
		_ = fs.Bool("unicode-placeholder", false, "draw with U+10EEEE placeholder cells instead of a cursor placement")
		_ = fs.Bool("no-animation", false, "show only the first GIF frame")
		fs.PrintDefaults()
		return nil
	}
	fs := flag.NewFlagSet("icat", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cols := fs.Int("cols", 0, "fit width in terminal cells (0 = natural, capped to the terminal)")
	rows := fs.Int("rows", 0, "fit height in terminal cells (0 = natural, capped to the terminal)")
	unicodePlaceholder := fs.Bool("unicode-placeholder", false, "draw with U+10EEEE placeholder cells instead of a cursor placement")
	noAnimation := fs.Bool("no-animation", false, "show only the first GIF frame")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("icat: no image files (run \"term help icat\")")
	}
	termCols, termRows, cellW, cellH := terminalMetrics()
	out := bufio.NewWriter(os.Stdout)
	defer func() { _ = out.Flush() }()
	for i, path := range fs.Args() {
		data, err := readImageInput(path)
		if err != nil {
			return err
		}
		frames, err := imageFramesFor(data)
		if err != nil {
			return fmt.Errorf("icat: %s: %w", path, err)
		}
		id := imageID(i)
		displayCols, displayRows := fitCells(frames[0], termCols, termRows, cellW, cellH, *cols, *rows)
		if *unicodePlaceholder {
			if len(frames) > 1 {
				fmt.Fprintf(os.Stderr, "icat: %s: placeholders show only the first animation frame\n", path)
			}
			if displayCols > vt.KittyPlaceholderDiacriticCount() || displayRows > vt.KittyPlaceholderDiacriticCount() {
				fmt.Fprintf(os.Stderr, "icat: %s: image is too large for Unicode placeholders; using a direct placement\n", path)
				if err := writeDirectImage(out, id, frames, displayCols, displayRows, *noAnimation); err != nil {
					return err
				}
				continue
			}
			if err := writePlaceholderImage(out, id, frames[0], displayCols, displayRows); err != nil {
				return err
			}
			continue
		}
		if err := writeDirectImage(out, id, frames, displayCols, displayRows, *noAnimation); err != nil {
			return err
		}
	}
	return nil
}

func readImageInput(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path)
}

// imageFramesFor decodes a static image or composites every GIF frame onto a
// full RGBA canvas. All frames are re-encoded as PNG because kitty's direct
// stream accepts PNG for f=100.
func imageFramesFor(data []byte) ([]imageFrame, error) {
	if g, err := gif.DecodeAll(bytes.NewReader(data)); err == nil {
		if len(g.Image) == 0 {
			return nil, fmt.Errorf("empty GIF")
		}
		return composeGIF(g)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	pngData, err := encodePNG(img)
	if err != nil {
		return nil, err
	}
	return []imageFrame{{png: pngData}}, nil
}

func composeGIF(g *gif.GIF) ([]imageFrame, error) {
	if g.Config.Width < 1 || g.Config.Height < 1 {
		return nil, fmt.Errorf("GIF has no canvas dimensions")
	}
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	canvas := image.NewRGBA(bounds)
	var previous *image.RGBA
	frames := make([]imageFrame, 0, len(g.Image))
	for i, src := range g.Image {
		if i > 0 {
			switch g.Disposal[i-1] {
			case gif.DisposalBackground:
				draw.Draw(canvas, g.Image[i-1].Bounds(), image.NewUniform(color.Transparent), image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				if previous != nil {
					copy(canvas.Pix, previous.Pix)
				}
			}
		}
		if g.Disposal[i] == gif.DisposalPrevious {
			previous = cloneRGBA(canvas)
		}
		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)
		pngData, err := encodePNG(canvas)
		if err != nil {
			return nil, err
		}
		delay := 40
		if i < len(g.Delay) {
			delay = g.Delay[i] * 10
			if delay <= 0 {
				delay = 40
			}
		}
		frames = append(frames, imageFrame{png: pngData, delay: delay})
	}
	return frames, nil
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func terminalMetrics() (cols, rows, cellW, cellH int) {
	cols, rows, cellW, cellH = 80, 24, 8, 16
	if ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ); err == nil {
		if ws.Col > 0 {
			cols = int(ws.Col)
		}
		if ws.Row > 0 {
			rows = int(ws.Row)
		}
		if ws.Xpixel > 0 && ws.Col > 0 {
			cellW = max(int(ws.Xpixel)/int(ws.Col), 1)
		}
		if ws.Ypixel > 0 && ws.Row > 0 {
			cellH = max(int(ws.Ypixel)/int(ws.Row), 1)
		}
	}
	return cols, rows, cellW, cellH
}

func fitCells(frame imageFrame, termCols, termRows, cellW, cellH, wantCols, wantRows int) (cols, rows int) {
	img, _, err := image.Decode(bytes.NewReader(frame.png))
	if err != nil {
		return 1, 1
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW < 1 || srcH < 1 {
		return 1, 1
	}
	maxCols, maxRows := max(termCols-1, 1), max(termRows-1, 1)
	switch {
	case wantCols > 0 && wantRows > 0:
		cols, rows = wantCols, wantRows
	case wantCols > 0:
		cols = wantCols
		rows = ceilDiv(cols*cellW*srcH, srcW*cellH)
	case wantRows > 0:
		rows = wantRows
		cols = ceilDiv(rows*cellH*srcW, srcH*cellW)
	default:
		scale := 1.0
		if f := float64(maxCols*cellW) / float64(srcW); f < scale {
			scale = f
		}
		if f := float64(maxRows*cellH) / float64(srcH); f < scale {
			scale = f
		}
		if scale <= 0 {
			scale = 1 / float64(max(srcW, srcH))
		}
		cols = ceilDiv(int(float64(srcW)*scale), cellW)
		rows = ceilDiv(int(float64(srcH)*scale), cellH)
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols > maxCols && wantCols == 0 {
		cols = maxCols
	}
	if rows > maxRows && wantRows == 0 {
		rows = maxRows
	}
	return min(cols, 1000), min(rows, 500)
}

func ceilDiv(a, b int) int {
	if b <= 0 {
		return a
	}
	return (a + b - 1) / b
}

func imageID(index int) uint32 {
	var seed [4]byte
	id := uint32(os.Getpid())<<8 + uint32(index+1)
	if _, err := rand.Read(seed[:]); err == nil {
		id ^= uint32(seed[0])<<16 | uint32(seed[1])<<8 | uint32(seed[2])
	}
	id &= 0xffffff
	if id == 0 {
		id = 1
	}
	return id
}

func writeDirectImage(w io.Writer, id uint32, frames []imageFrame, cols, rows int, noAnimation bool) error {
	controls := fmt.Sprintf("a=T,f=100,i=%d,q=2,c=%d,r=%d", id, cols, rows)
	cont := ""
	if err := writeKitty(w, controls, frames[0].png, cont); err != nil {
		return err
	}
	if len(frames) < 2 || noAnimation {
		return nil
	}
	if err := writeKittyControl(w, fmt.Sprintf("a=a,i=%d,r=1,z=%d,q=2", id, frames[0].delay)); err != nil {
		return err
	}
	for _, frame := range frames[1:] {
		controls := fmt.Sprintf("a=f,f=100,i=%d,q=2,z=%d", id, frame.delay)
		cont := fmt.Sprintf("a=f,i=%d", id)
		if err := writeKitty(w, controls, frame.png, cont); err != nil {
			return err
		}
	}
	return writeKittyControl(w, fmt.Sprintf("a=a,i=%d,s=3,v=1,q=2", id))
}

func writePlaceholderImage(w io.Writer, id uint32, frame imageFrame, cols, rows int) error {
	if err := writeKitty(w, fmt.Sprintf("a=t,f=100,i=%d,q=2", id), frame.png, ""); err != nil {
		return err
	}
	if err := writeKittyControl(w, fmt.Sprintf("a=p,U=1,i=%d,c=%d,r=%d,q=2", id, cols, rows)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "\x1b[38;2;%d;%d;%dm", id>>16&0xff, id>>8&0xff, id&0xff); err != nil {
		return err
	}
	for y := 0; y < rows; y++ {
		rowDiacritic, ok := vt.KittyPlaceholderDiacritic(y)
		if !ok {
			break
		}
		for x := 0; x < cols; x++ {
			colDiacritic, ok := vt.KittyPlaceholderDiacritic(x)
			if !ok {
				break
			}
			if _, err := fmt.Fprintf(w, "%c%c%c", vt.KittyPlaceholderRune, rowDiacritic, colDiacritic); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprint(w, "\r\n"); err != nil {
			return err
		}
	}
	_, err := fmt.Fprint(w, "\x1b[39m")
	return err
}

const kittyChunk = 4096

// writeKitty sends base64 image data in bounded chunks. continuation is
// repeated in follow-on chunk controls (a=f must be repeated for animation).
func writeKitty(w io.Writer, controls string, data []byte, continuation string) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	if encoded == "" {
		return fmt.Errorf("empty image data")
	}
	if len(encoded) <= kittyChunk {
		_, err := fmt.Fprintf(w, "\x1b_G%s;%s\x1b\\", controls, encoded)
		return err
	}
	first := true
	for len(encoded) > 0 {
		n := min(kittyChunk, len(encoded))
		part := encoded[:n]
		encoded = encoded[n:]
		more := 0
		if len(encoded) > 0 {
			more = 1
		}
		switch {
		case first:
			_, err := fmt.Fprintf(w, "\x1b_G%s,m=%d;%s\x1b\\", controls, more, part)
			if err != nil {
				return err
			}
			first = false
		default:
			prefix := continuation
			if prefix != "" {
				prefix += ","
			}
			_, err := fmt.Fprintf(w, "\x1b_G%sm=%d;%s\x1b\\", prefix, more, part)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func writeKittyControl(w io.Writer, controls string) error {
	_, err := fmt.Fprintf(w, "\x1b_G%s\x1b\\", controls)
	return err
}
