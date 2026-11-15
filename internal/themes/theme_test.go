package themes

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func palette(colors ...string) [16]string {
	if len(colors) != 16 {
		panic("palette needs 16 colors")
	}
	var p [16]string
	copy(p[:], colors)
	return p
}

var apprenticePalette = palette(
	"#1c1c1c", "#af5f5f", "#5f875f", "#87875f",
	"#5f87af", "#5f5f87", "#5f8787", "#6c6c6c",
	"#444444", "#ff8700", "#87af87", "#ffffaf",
	"#87afd7", "#8787af", "#5fafaf", "#ffffff",
)

var noctisPalette = palette(
	"#324a4d", "#e66533", "#49e9a6", "#e4b781",
	"#49ace9", "#df769b", "#49d6e9", "#b2cacd",
	"#47686c", "#e97749", "#60ebb1", "#e69533",
	"#60b6eb", "#e798b3", "#60dbeb", "#c1d4d7",
)

func TestBuiltinDefault(t *testing.T) {
	got, ok := Builtin("default")
	if !ok {
		t.Fatal("Builtin(default) not found")
	}
	want := Theme{
		Name:       "default",
		Foreground: "#e5e5e5",
		Background: "#1a1a1a",
		Cursor:     "#e5e5e5",
		Selection:  "#3b82f6",
		Palette: palette(
			"#000000", "#cd0000", "#00cd00", "#cdcd00",
			"#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
			"#7f7f7f", "#ff0000", "#00ff00", "#ffff00",
			"#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
		),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default theme = %#v, want %#v", got, want)
	}
}

func TestBuiltinLookup(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"apprentice", true},
		{"APPRENTICE", true},
		{"  Noctis  ", true},
		{"rose pine moon", true},
		{"Witches' Brew", true},
		{"Witches Brew", true},
		{"default", true},
		{"missing", false},
		{"", false},
	}
	for _, tt := range tests {
		if _, got := Builtin(tt.name); got != tt.want {
			t.Errorf("Builtin(%q) found = %v, want %v", tt.name, got, tt.want)
		}
	}

	apprentice, _ := Builtin("apprentice")
	kitty, err := LoadFile("testdata/kitty/apprentice.conf")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(apprentice, kitty) {
		t.Fatalf("apprentice builtin = %#v, kitty import = %#v", apprentice, kitty)
	}

	noctis, err := LoadBuiltin("noctis")
	if err != nil {
		t.Fatal(err)
	}
	if noctis.Name != "Noctis" || noctis.Background != "#052529" || noctis.Selection != "#0f3a3f" {
		t.Fatalf("Noctis = %#v", noctis)
	}

	// The apostrophe is omitted from the embedded file name, but both the
	// upstream spelling and the safe name select the same theme.
	canonical, ok := Builtin("Witches' Brew")
	if !ok {
		t.Fatal("Witches' Brew not found")
	}
	safe, ok := Builtin("Witches Brew")
	if !ok || !reflect.DeepEqual(canonical, safe) {
		t.Fatalf("apostrophe alias = %#v / %#v", canonical, safe)
	}
}

func TestNames(t *testing.T) {
	names := Names()
	if len(names) < 800 {
		t.Fatalf("Names() has %d themes, want the embedded catalogue", len(names))
	}
	if !sort.SliceIsSorted(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	}) {
		t.Fatal("Names() is not sorted case-insensitively")
	}
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			t.Fatalf("Names() repeats %q", names[i])
		}
	}
	for _, name := range names {
		lower := strings.ToLower(name)
		if lower == "license" || lower == "provenance" || strings.HasSuffix(lower, ".go") || strings.HasSuffix(lower, ".md") {
			t.Fatalf("Names() includes non-theme file %q", name)
		}
	}
	want := map[string]bool{
		"apprentice":       true,
		"default":          true,
		"Noctis Minimus":   true,
		"Rose Pine Moon":   true,
		"Witches' Brew":    true,
		"Gruvbox Material": true,
	}
	for _, name := range names {
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatalf("Names() is missing %v", want)
	}
}

func TestEmbeddedThemesLoad(t *testing.T) {
	for _, name := range Names() {
		theme, err := LoadBuiltin(name)
		if err != nil {
			t.Fatalf("LoadBuiltin(%q): %v", name, err)
		}
		if theme.Name != name || theme.Background == "" || theme.Foreground == "" {
			t.Fatalf("LoadBuiltin(%q) = %#v", name, theme)
		}
	}
}

func TestLoadFileFormats(t *testing.T) {
	tests := []struct {
		name string
		path string
		want Theme
	}{
		{
			name: "kitty .conf",
			path: "testdata/kitty/apprentice.conf",
			want: Theme{
				Name: "apprentice", Foreground: "#bcbcbc", Background: "#262626",
				Cursor: "#bcbcbc", Selection: "#87afd7", Palette: apprenticePalette,
			},
		},
		{
			name: "kitty extensionless",
			path: "testdata/kitty/apprentice",
			want: Theme{
				Name: "apprentice", Foreground: "#bcbcbc", Background: "#262626",
				Cursor: "#bcbcbc", Selection: "#87afd7", Palette: apprenticePalette,
			},
		},
		{
			name: "kitty whitespace directives",
			path: "testdata/kitty/whitespace",
			want: Theme{
				Name: "whitespace", Foreground: "#bcbcbc", Background: "#262626",
				Cursor: "#bcbcbc", Selection: "#87afd7", Palette: apprenticePalette,
			},
		},
		{
			name: "ghostty noctis",
			path: "testdata/ghostty/noctis.toml",
			want: Theme{
				Name: "noctis", Foreground: "#b2cacd", Background: "#03191b",
				Cursor: "#b2cacd", Selection: "#083d44", Palette: noctisPalette,
			},
		},
		{
			name: "yaml apprentice",
			path: "testdata/yaml/apprentice.yaml",
			want: Theme{
				Name: "Apprentice Default", Foreground: "#bcbcbc", Background: "#262626",
				Cursor: "#5f875f", Selection: "#5f875f", Palette: apprenticePalette,
			},
		},
		{
			name: "yaml noctis",
			path: "testdata/yaml/noctis.yaml",
			want: Theme{
				Name: "Noctis Default", Foreground: "#b2cacd", Background: "#03191b",
				Cursor: "#40d4e7", Selection: "#40d4e7", Palette: noctisPalette,
			},
		},
		{
			name: "iterm2",
			path: "testdata/iterm/apprentice.itermcolors",
			want: Theme{
				Name: "apprentice", Foreground: "#bcbcbc", Background: "#262626",
				Cursor: "#bcbcbc", Selection: "#87afd7", Palette: apprenticePalette,
			},
		},
		{
			name: "apple terminal",
			path: "testdata/terminal/apprentice.terminal",
			want: Theme{
				Name: "apprentice", Foreground: "#bcbcbc", Background: "#262626",
				Cursor: "#5f875f", Selection: "#87afd7", Palette: apprenticePalette,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoadFile(tt.path)
			if err != nil {
				t.Fatalf("LoadFile(%q): %v", tt.path, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("LoadFile(%q) =\n%#v\nwant\n%#v", tt.path, got, tt.want)
			}
		})
	}
}

func TestLoadFileSniffsUnknownExtension(t *testing.T) {
	sources := []string{
		"testdata/kitty/apprentice.conf",
		"testdata/kitty/whitespace",
		"testdata/ghostty/apprentice.toml",
		"testdata/yaml/apprentice.yaml",
		"testdata/iterm/apprentice.itermcolors",
		"testdata/terminal/apprentice.terminal",
	}
	for _, source := range sources {
		t.Run(filepath.Base(source), func(t *testing.T) {
			data, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			want, err := LoadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "theme.dat")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := LoadFile(path)
			if err != nil {
				t.Fatalf("sniffed LoadFile: %v", err)
			}
			wantName := "theme"
			if want.Name == "Apprentice Default" || want.Name == "Noctis Default" {
				// YAML files carry their own name; the others use the basename.
				wantName = want.Name
			}
			if got.Name != wantName {
				t.Errorf("sniffed theme name = %q, want %q", got.Name, wantName)
			}
			got.Name = want.Name
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("sniffed theme =\n%#v\nwant\n%#v", got, want)
			}
		})
	}
}

func TestLoadFileMalformed(t *testing.T) {
	tests := []struct {
		name    string
		ext     string
		content string
		wantErr string
	}{
		{
			name:    "kitty short hex",
			ext:     ".conf",
			content: "foreground = #12345\n",
			wantErr: "foreground",
		},
		{
			name:    "kitty alpha",
			ext:     ".conf",
			content: "background = #11223344\n",
			wantErr: "alpha",
		},
		{
			name:    "kitty bad palette",
			ext:     ".conf",
			content: "palette = nope\n",
			wantErr: "palette",
		},
		{
			name:    "toml syntax",
			ext:     ".toml",
			content: "[colors.primary\nforeground = \"#fff\"\n",
			wantErr: "toml",
		},
		{
			name:    "toml invalid color",
			ext:     ".toml",
			content: "[colors.primary]\nforeground = \"red\"\n",
			wantErr: "colors.primary.foreground",
		},
		{
			name:    "yaml tab indent",
			ext:     ".yaml",
			content: "terminal_colors:\n\tnormal:\n\t\tred: \"#ff0000\"\n",
			wantErr: "tab",
		},
		{
			name:    "yaml missing colon",
			ext:     ".yaml",
			content: "foreground #ffffff\n",
			wantErr: "expected key",
		},
		{
			name:    "yaml invalid color",
			ext:     ".yaml",
			content: "foreground: \"#12345\"\n",
			wantErr: "foreground",
		},
		{
			name:    "xml malformed",
			ext:     ".itermcolors",
			content: "<plist><dict><key>Background Color</key>",
			wantErr: "xml",
		},
		{
			name: "iterm missing blue",
			ext:  ".itermcolors",
			content: `<plist><dict><key>Background Color</key><dict>` +
				`<key>Red Component</key><real>0.1</real>` +
				`<key>Green Component</key><real>0.2</real>` +
				`</dict></dict></plist>`,
			wantErr: "Background Color",
		},
		{
			name: "iterm alpha",
			ext:  ".itermcolors",
			content: `<plist><dict><key>Background Color</key><dict>` +
				`<key>Red Component</key><real>0.1</real>` +
				`<key>Green Component</key><real>0.2</real>` +
				`<key>Blue Component</key><real>0.3</real>` +
				`<key>Alpha Component</key><real>0.5</real>` +
				`</dict></dict></plist>`,
			wantErr: "alpha",
		},
		{
			name:    "terminal bad archive",
			ext:     ".terminal",
			content: `<plist><dict><key>BackgroundColor</key><data>bm90IGJwbGlzdA==</data></dict></plist>`,
			wantErr: "BackgroundColor",
		},
		{
			name:    "unknown extension unsupported",
			ext:     ".dat",
			content: "hello world\n",
			wantErr: "unsupported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "theme"+tt.ext)
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadFile(path)
			if err == nil {
				t.Fatalf("LoadFile succeeded, want error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("LoadFile error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadFileEmptyAndSizeCap(t *testing.T) {
	dir := t.TempDir()

	empty := filepath.Join(dir, "empty.conf")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(empty); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty file error = %v, want empty file error", err)
	}

	big := filepath.Join(dir, "big.conf")
	if err := os.WriteFile(big, []byte(strings.Repeat("#", maxFileSize+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(big); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized file error = %v, want size limit error", err)
	}
}

func TestLoadFileKittyUnknownKeysIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.conf")
	content := "background = #010203\n" +
		"cursor-color = '#040506'\n" +
		"selection_background = rgb:f/0/0 # inline comment\n" +
		"color3 = #aabbcc\n" +
		"palette = 15=#DDEEFF\n" +
		"font_family = Some Font\n" +
		"cursor_text = #ffffff\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Background != "#010203" {
		t.Errorf("background = %q", got.Background)
	}
	if got.Cursor != "#040506" {
		t.Errorf("cursor = %q", got.Cursor)
	}
	if got.Selection != "#ff0000" {
		t.Errorf("selection = %q", got.Selection)
	}
	if got.Palette[3] != "#aabbcc" {
		t.Errorf("palette[3] = %q", got.Palette[3])
	}
	if got.Palette[15] != "#ddeeff" {
		t.Errorf("palette[15] = %q", got.Palette[15])
	}
}

func TestParseKittyWhitespaceAndEqualForms(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{
			name: "whitespace",
			content: "background #010203\n" +
				"foreground #040506\n" +
				"cursor #070809\n" +
				"selection_background #0a0b0c\n" +
				"color2 #aabbcc\n" +
				"palette 3=#ddeeff\n",
		},
		{
			name: "equals",
			content: "background = #010203\n" +
				"foreground = #040506\n" +
				"cursor = #070809\n" +
				"selection_background = #0a0b0c\n" +
				"color2 = #aabbcc\n" +
				"palette = 3=#ddeeff\n",
		},
		{
			name: "mixed",
			content: "background = #010203\n" +
				"foreground #040506\n" +
				"cursor\t#070809\n" +
				"color2 #aabbcc\n" +
				"palette\t3=#ddeeff\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseKitty([]byte(tt.content), "test")
			if err != nil {
				t.Fatal(err)
			}
			if got.Background != "#010203" || got.Foreground != "#040506" {
				t.Errorf("background/foreground = %q/%q", got.Background, got.Foreground)
			}
			if got.Cursor != "#070809" {
				t.Errorf("cursor = %q", got.Cursor)
			}
			if got.Palette[2] != "#aabbcc" {
				t.Errorf("palette[2] = %q", got.Palette[2])
			}
			if got.Palette[3] != "#ddeeff" {
				t.Errorf("palette[3] = %q", got.Palette[3])
			}
		})
	}
}

func TestSniffWhitespaceKittyWithRGB(t *testing.T) {
	// The "rgb:" colon must not make the YAML sniffer claim this file.
	content := "foreground rgb:ff/ff/ff\nbackground rgb:00/00/00\ncursor rgb:ff/00/00\n"
	got, err := sniffContent([]byte(content), "theme")
	if err != nil {
		t.Fatal(err)
	}
	if got.Foreground != "#ffffff" || got.Background != "#000000" || got.Cursor != "#ff0000" {
		t.Fatalf("sniffed theme = %#v", got)
	}
}

func TestCleanName(t *testing.T) {
	valid := map[string]string{
		//nolint:gocritic // intentionally padded input
		"  Rose Pine Moon ": "Rose Pine Moon",
		"apprentice":        "apprentice",
	}
	for in, want := range valid {
		got, err := CleanName(in)
		if err != nil {
			t.Errorf("CleanName(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"", "   ", "..", "../secret", "a/b", `a\b`, "foo..bar", "."} {
		if got, err := CleanName(in); err == nil {
			t.Errorf("CleanName(%q) = %q, want error", in, got)
		}
	}
}

func TestLoadBuiltinUnknownAndInvalid(t *testing.T) {
	if _, err := LoadBuiltin("Definitely Not A Theme"); !errors.Is(err, ErrUnknownTheme) {
		t.Fatalf("unknown theme error = %v, want ErrUnknownTheme", err)
	}
	if _, err := LoadBuiltin("../escape"); err == nil || errors.Is(err, ErrUnknownTheme) {
		t.Fatalf("invalid name error = %v, want a validation error", err)
	}
	if _, ok := Builtin("../escape"); ok {
		t.Fatal("Builtin accepted an invalid name")
	}
}

func TestLoadFileRequiresRegularFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadFile(dir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("directory error = %v, want not-a-regular-file", err)
	}
}

func TestLoadFileRejectsBinaryPlist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.terminal")
	if err := os.WriteFile(path, []byte("bplist00not really a plist"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "binary property list") {
		t.Fatalf("binary plist error = %v", err)
	}
	if _, err := sniffContent([]byte("bplist00junk"), "theme"); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("sniffed binary plist error = %v", err)
	}
}

func TestThemeNameTrimmed(t *testing.T) {
	if got := themeName("/tmp/ theme .conf"); got != "theme" {
		t.Fatalf("themeName = %q, want %q", got, "theme")
	}
}

func TestBplistResolveVisitBudget(t *testing.T) {
	// A shared-reference chain: every level points at the next one twice.
	// 40 levels stay under the depth cap but expand to 2^40 nodes without the
	// visit budget.
	const levels = 40
	objects := make([]bpObject, levels+1)
	for i := 0; i < levels; i++ {
		objects[i] = bpObject{kind: bpArrayKind, refs: []uint64{uint64(i + 1), uint64(i + 1)}}
	}
	objects[levels] = bpObject{kind: bpNullKind}
	r := &bpReader{objects: objects}
	if _, err := r.resolve(0, 0); err == nil || !strings.Contains(err.Error(), "object visits") {
		t.Fatalf("resolve error = %v, want visit budget", err)
	}

	// A direct cycle is caught by the depth cap instead.
	cyclic := &bpReader{objects: []bpObject{{kind: bpArrayKind, refs: []uint64{0}}}}
	if _, err := cyclic.resolve(0, 0); err == nil || !strings.Contains(err.Error(), "nesting") {
		t.Fatalf("cyclic resolve error = %v, want depth limit", err)
	}
}

func TestNormalizeColor(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"#abc", "#aabbcc", false},
		{"#A1B2C3", "#a1b2c3", false},
		{`"#fff"`, "#ffffff", false},
		{"'#123'", "#112233", false},
		{"rgb:f/0/0", "#ff0000", false},
		{"rgb:bc/bc/bc", "#bcbcbc", false},
		{"rgb:ffff/0000/8080", "#ff0080", false},
		{"#12345", "", true},
		{"#11223344", "", true},
		{"#ggg", "", true},
		{"red", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		got, err := normalizeColor(tt.in, "test")
		if tt.wantErr {
			if err == nil {
				t.Errorf("normalizeColor(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeColor(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("normalizeColor(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func FuzzParseContent(f *testing.F) {
	for _, path := range []string{
		"testdata/kitty/apprentice.conf",
		"testdata/ghostty/apprentice.toml",
		"testdata/yaml/apprentice.yaml",
		"testdata/iterm/apprentice.itermcolors",
		"testdata/terminal/apprentice.terminal",
	} {
		if data, err := os.ReadFile(path); err == nil {
			f.Add(data)
		}
	}
	f.Add([]byte("foreground = #ffffff\n"))
	f.Add([]byte("<plist><dict></dict></plist>"))
	f.Add([]byte("bplist00"))

	f.Fuzz(func(_ *testing.T, data []byte) {
		if len(data) > maxFileSize {
			return
		}
		// The parsers must return an error, not panic, on malformed input.
		_, _ = sniffContent(data, "fuzz")
	})
}

func FuzzParseBplist(f *testing.F) {
	if data, err := os.ReadFile("testdata/terminal/apprentice.terminal"); err == nil {
		if root, err := parseXMLPlist(data); err == nil {
			if node, ok := root.dict["BackgroundColor"]; ok && node.kind == plistData {
				f.Add(node.data)
			}
		}
	}
	f.Add([]byte("bplist00"))

	f.Fuzz(func(_ *testing.T, data []byte) {
		if len(data) > maxFileSize {
			return
		}
		_, _ = parseBplist(data)
		_, _ = nsColorFromArchive(data)
	})
}
