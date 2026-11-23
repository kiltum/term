package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// TestScreenshotResultCarriesRawPNG pins the image payload: ImageContent.Data
// is raw PNG bytes, so the marshaled data field base64-decodes to a PNG rather
// than to the base64 text of one.
func TestScreenshotResultCarriesRawPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var src bytes.Buffer
	if err := png.Encode(&src, img); err != nil {
		t.Fatal(err)
	}
	res := screenshotResult(3, 2, 1, src.Bytes())
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Content []struct {
			Type     string `json:"type"`
			MIMEType string `json:"mimeType"`
			Data     string `json:"data"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, content := range wire.Content {
		if content.Type != "image" {
			continue
		}
		found = true
		if content.MIMEType != "image/png" {
			t.Fatalf("mime type = %q", content.MIMEType)
		}
		data, err := base64.StdEncoding.DecodeString(content.Data)
		if err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("data is not a PNG: %v", err)
		}
	}
	if !found {
		t.Fatal("result has no image content")
	}
}
