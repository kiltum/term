package vt

import (
	"math"
	"strconv"
	"strings"
)

type itermTransfer struct {
	active bool
	params map[string]string
	// data holds the raw base64 text accumulated across FilePart chunks. It is
	// decoded once at FileEnd so chunk boundaries need not align to 4 bytes.
	data []byte
}

// --- iTerm2 OSC 1337 ------------------------------------------------------

func (s *Screen) oscITerm(parts []string) {
	body := oscJoin(parts, 1)
	if body == "" {
		return
	}
	switch {
	case strings.HasPrefix(body, "FilePart="):
		s.appendITermPart(body[len("FilePart="):])
		return
	case body == "FileEnd" || strings.HasPrefix(body, "FileEnd;"):
		s.finishITerm()
		return
	}

	if !strings.HasPrefix(body, "File=") && !strings.HasPrefix(body, "MultipartFile=") {
		return
	}
	paramsText, dataText := body, ""
	if i := strings.IndexByte(body, ':'); i >= 0 {
		paramsText, dataText = body[:i], body[i+1:]
	}
	tokens := strings.SplitN(paramsText, ";", 65)
	if len(tokens) == 0 || len(tokens) > 64 {
		return
	}
	switch {
	case strings.HasPrefix(tokens[0], "File="):
		params := parseITermParams(tokens, "File=")
		if params["inline"] != "1" {
			return
		}
		data, ok := decodeImageBase64(dataText)
		if !ok {
			return
		}
		s.placeITerm(params, data)
	case strings.HasPrefix(tokens[0], "MultipartFile="):
		params := parseITermParams(tokens, "MultipartFile=")
		s.itermChunk = itermTransfer{active: params["inline"] == "1", params: params}
	}
}

func parseITermParams(tokens []string, prefix string) map[string]string {
	params := map[string]string{}
	if len(tokens) == 0 {
		return params
	}
	add := func(token string) {
		if key, value, ok := strings.Cut(token, "="); ok {
			params[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
		}
	}
	add(strings.TrimPrefix(tokens[0], prefix))
	for _, token := range tokens[1:] {
		add(token)
	}
	return params
}

// appendITermPart accumulates raw base64 text. Chunks need not end on a
// 4-byte boundary, so decoding happens once in finishITerm rather than per
// part; the encoded-size cap still bounds the buffer.
func (s *Screen) appendITermPart(text string) {
	if !s.itermChunk.active {
		return
	}
	if len(s.itermChunk.data)+len(text) > maxImageBytes*4/3+8 {
		s.itermChunk = itermTransfer{}
		return
	}
	s.itermChunk.data = append(s.itermChunk.data, text...)
}

func (s *Screen) finishITerm() {
	if !s.itermChunk.active {
		s.itermChunk = itermTransfer{}
		return
	}
	params := s.itermChunk.params
	text := s.itermChunk.data
	s.itermChunk = itermTransfer{}
	if len(text) == 0 {
		return
	}
	data, ok := decodeImageBase64(string(text))
	if !ok {
		return
	}
	s.placeITerm(params, data)
}

func (s *Screen) placeITerm(params map[string]string, data []byte) {
	srcW, srcH, ok := imageDimensions(data, "auto", 0, 0)
	if !ok {
		return
	}
	cellW, cellH := s.imageCellSize()
	dispW, dispH := s.itermDisplaySize(srcW, srcH, params, cellW, cellH)
	dispW, dispH = clampImagePixels(dispW, dispH)
	cols := min(max(ceilDiv(dispW, cellW), 1), maxImageCols)
	rows := min(max(ceilDiv(dispH, cellH), 1), maxImageRows)
	s.emitPlacedImage(data, "auto", srcW, srcH, dispW, dispH, cols, rows, true)
}

func (s *Screen) itermDisplaySize(srcW, srcH int, params map[string]string, cellW, cellH int) (int, int) {
	preserve := params["preserveaspectratio"] != "0"
	screenW := s.cols * cellW
	screenH := s.rows * cellH
	width, hasW := itermDimension(params["width"], cellW, screenW)
	height, hasH := itermDimension(params["height"], cellH, screenH)
	switch {
	case hasW && hasH:
		if preserve {
			scale := math.Min(float64(width)/float64(srcW), float64(height)/float64(srcH))
			return max(int(float64(srcW)*scale), 1), max(int(float64(srcH)*scale), 1)
		}
		return width, height
	case hasW:
		return max(width, 1), max(width*srcH/srcW, 1)
	case hasH:
		return max(height*srcW/srcH, 1), max(height, 1)
	default:
		return srcW, srcH
	}
}

// itermDimension resolves N (cells), Npx, N% or auto. auto and malformed
// values report "not specified".
func itermDimension(spec string, cellPx, screenPx int) (int, bool) {
	spec = strings.ToLower(strings.TrimSpace(spec))
	if spec == "" || spec == "auto" {
		return 0, false
	}
	multiplier := cellPx
	value := spec
	switch {
	case strings.HasSuffix(value, "px"):
		multiplier = 1
		value = strings.TrimSuffix(value, "px")
	case strings.HasSuffix(value, "%"):
		multiplier = screenPx / 100
		value = strings.TrimSuffix(value, "%")
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, false
	}
	d := n * multiplier
	// Clamp before returning: an unclamped value overflows the aspect-ratio
	// math in itermDisplaySize and the pixel-area clamp downstream.
	if d > maxImageDimension || d < 1 {
		d = maxImageDimension
	}
	return d, true
}
