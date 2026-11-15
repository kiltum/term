package themes

import (
	"fmt"

	toml "github.com/pelletier/go-toml/v2"
)

type ghosttyTheme struct {
	Colors ghosttyColors `toml:"colors"`
}

type ghosttyColors struct {
	Primary   ghosttyPrimary   `toml:"primary"`
	Cursor    ghosttyCursor    `toml:"cursor"`
	Selection ghosttySelection `toml:"selection"`
	Normal    ghosttyPalette   `toml:"normal"`
	Bright    ghosttyPalette   `toml:"bright"`
}

type ghosttyPrimary struct {
	Foreground string `toml:"foreground"`
	Background string `toml:"background"`
}

type ghosttyCursor struct {
	Cursor string `toml:"cursor"`
	Text   string `toml:"text"`
}

type ghosttySelection struct {
	Background string `toml:"background"`
	Text       string `toml:"text"`
}

type ghosttyPalette struct {
	Black   string `toml:"black"`
	Red     string `toml:"red"`
	Green   string `toml:"green"`
	Yellow  string `toml:"yellow"`
	Blue    string `toml:"blue"`
	Magenta string `toml:"magenta"`
	Cyan    string `toml:"cyan"`
	White   string `toml:"white"`
}

// parseGhostty reads a Ghostty TOML theme with [colors.primary],
// [colors.cursor], [colors.selection], [colors.normal] and [colors.bright].
func parseGhostty(data []byte, name string) (Theme, error) {
	var cfg ghosttyTheme
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return Theme{}, fmt.Errorf("toml: %w", err)
	}

	c := cfg.Colors
	if c.Primary.Foreground == "" && c.Primary.Background == "" &&
		c.Cursor.Cursor == "" && c.Selection.Background == "" &&
		isEmptyGhosttyPalette(c.Normal) && isEmptyGhosttyPalette(c.Bright) {
		return Theme{}, fmt.Errorf("toml: no Ghostty [colors.*] entries found")
	}

	b := newBuilder(name)
	set := func(dst *string, key, raw string) error {
		if raw == "" {
			return nil
		}
		return b.setColor(dst, key, raw)
	}
	if err := set(&b.theme.Foreground, "colors.primary.foreground", c.Primary.Foreground); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Background, "colors.primary.background", c.Primary.Background); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Cursor, "colors.cursor.cursor", c.Cursor.Cursor); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Selection, "colors.selection.background", c.Selection.Background); err != nil {
		return Theme{}, err
	}

	palettes := []struct {
		prefix string
		p      ghosttyPalette
		offset int
	}{
		{"colors.normal", c.Normal, 0},
		{"colors.bright", c.Bright, 8},
	}
	for _, group := range palettes {
		entries := []struct {
			name  string
			value string
		}{
			{"black", group.p.Black},
			{"red", group.p.Red},
			{"green", group.p.Green},
			{"yellow", group.p.Yellow},
			{"blue", group.p.Blue},
			{"magenta", group.p.Magenta},
			{"cyan", group.p.Cyan},
			{"white", group.p.White},
		}
		for i, entry := range entries {
			if entry.value == "" {
				continue
			}
			key := group.prefix + "." + entry.name
			if err := b.setPalette(group.offset+i, key, entry.value); err != nil {
				return Theme{}, err
			}
		}
	}
	return b.theme, nil
}

func isEmptyGhosttyPalette(p ghosttyPalette) bool {
	return p == ghosttyPalette{}
}
