package config

import (
	"bytes"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// FuzzDecode exercises strict TOML decoding and validation with arbitrary
// bytes. Theme file loading is deliberately excluded (a fuzz corpus must not
// make the process read arbitrary paths); theme parsing has its own fuzz target
// in internal/themes.
func FuzzDecode(f *testing.F) {
	f.Add([]byte("[window]\nwidth = 900\n\n[keybindings]\npaste = \"cmd+v\"\n"))
	f.Add([]byte("font-size = 18\n[theme]\nname = \"Rose Pine Moon\"\n"))
	f.Add([]byte("scrollback = -1\n"))
	f.Fuzz(func(_ *testing.T, data []byte) {
		if len(data) > 64<<10 {
			data = data[:64<<10]
		}
		cfg := Default()
		dec := toml.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return
		}
		_ = applyKeybindings(&cfg, data)
		_ = cfg.Validate()
	})
}
