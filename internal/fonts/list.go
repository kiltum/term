package fonts

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// maxListFileSize bounds one font file while enumerating families. It is
// larger than Resolve's load cap because some installed collections (CJK fonts,
// Apple Color Emoji) are bigger; the emoji collection is intentionally skipped
// because it is not a terminal text font.
const maxListFileSize = 128 << 20

// Script is a Unicode script sample used to test glyph coverage. The sample is
// a curated core alphabet, not every assigned code point: a font that covers
// Russian but lacks historic Cyrillic letters is still suitable for Russian.
type Script struct {
	Name   string
	Sample []rune

	aliases []string
}

// Coverage reports how many distinct sample runes a face has.
type Coverage struct {
	Covered int `json:"covered"`
	Total   int `json:"total"`
}

// FamilyInfo is one installed font family. Path and Index identify the face
// Resolve would pick for the family (the regular face, or the first face when
// no regular style is named).
type FamilyInfo struct {
	Name      string              `json:"family"`
	Styles    []string            `json:"styles"`
	Path      string              `json:"path"`
	Index     int                 `json:"index"`
	Monospace bool                `json:"monospace"`
	Coverage  map[string]Coverage `json:"coverage,omitempty"`
}

var scriptTable = []Script{
	{Name: "latin", Sample: []rune("AaBbCcEeNnOoUu"), aliases: []string{"lat"}},
	{Name: "cyrillic", Sample: []rune("АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯабвгдеёжзийклмнопрстуфхцчшщъыьэюя"), aliases: []string{"cyr", "ru"}},
	{Name: "greek", Sample: []rune("ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΩαβγδεζηθικλμνξοπρστυφχψω"), aliases: []string{"el", "gr"}},
	{Name: "hebrew", Sample: []rune("אבגדהוזחטיכלמנסעפצקרשת"), aliases: []string{"he", "iw"}},
	{Name: "arabic", Sample: []rune("ابتثجحخدذرزسشصضطظعغفقكلمنهوي"), aliases: []string{"ar"}},
	{Name: "devanagari", Sample: []rune("अआइईउऊऋएऐओऔकखगघङचछजझञटठडढणतथदधनपफबभमयरलवशषसह"), aliases: []string{"hi", "deva"}},
	{Name: "thai", Sample: []rune("กขฃคฅฆงจฉชซฌญฎฏฐฑฒณดตถทธนบปผฝพฟภมยรลวศษสหฬอฮ"), aliases: []string{"th"}},
}

// Scripts returns the built-in script samples. The returned slice and samples
// are copies; callers may keep or modify them.
func Scripts() []Script {
	out := make([]Script, len(scriptTable))
	for i, s := range scriptTable {
		out[i] = Script{Name: s.Name, Sample: append([]rune(nil), s.Sample...), aliases: append([]string(nil), s.aliases...)}
	}
	return out
}

// ScriptNames returns the built-in script names in display order.
func ScriptNames() []string {
	out := make([]string, len(scriptTable))
	for i, s := range scriptTable {
		out[i] = s.Name
	}
	return out
}

// ScriptByName resolves a case-insensitive script name or alias.
func ScriptByName(name string) (Script, bool) {
	want := normalizeScript(name)
	if want == "" {
		return Script{}, false
	}
	for _, s := range scriptTable {
		if normalizeScript(s.Name) == want {
			return Scripts()[scriptIndex(s.Name)], true
		}
		for _, alias := range s.aliases {
			if normalizeScript(alias) == want {
				return Scripts()[scriptIndex(s.Name)], true
			}
		}
	}
	return Script{}, false
}

func scriptIndex(name string) int {
	for i, s := range scriptTable {
		if s.Name == name {
			return i
		}
	}
	return 0
}

func normalizeScript(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

// ListOptions selects what List reports.
type ListOptions struct {
	// Dirs are the font roots to scan. Empty means DefaultDirs.
	Dirs []string
	// Scripts are the samples for which coverage is computed. Mono detection
	// always probes a few Latin glyphs in addition.
	Scripts []Script
}

// List enumerates installed font families. It never fails for one unreadable
// or malformed font; such files are skipped. Results are sorted by family name,
// case-insensitively. The family's metadata comes from the face Resolve would
// pick (the first regular face in directory/walk order).
func List(opts ListOptions) ([]FamilyInfo, error) {
	dirs := opts.Dirs
	if len(dirs) == 0 {
		dirs = DefaultDirs()
	}
	probes := make([][]rune, 0, len(opts.Scripts)+1)
	probes = append(probes, []rune("iW0m"))
	for _, s := range opts.Scripts {
		if len(s.Sample) > 0 {
			probes = append(probes, s.Sample)
		}
	}

	builders := make(map[string]*familyBuilder)
	order := make([]string, 0, 256)
	seenFiles := make(map[string]bool)
	for _, dir := range dirs {
		walkFontFiles(dir, func(path string) {
			abs, err := filepath.Abs(path)
			if err != nil || seenFiles[abs] {
				return
			}
			seenFiles[abs] = true
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxListFileSize {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return
			}
			coll, err := opentype.ParseCollection(data)
			if err != nil {
				return
			}
			var buf sfnt.Buffer
			for i := 0; i < coll.NumFonts(); i++ {
				f, err := coll.Font(i)
				if err != nil {
					continue
				}
				family, _ := f.Name(&buf, sfnt.NameIDFamily)
				family = strings.TrimSpace(family)
				if family == "" {
					family, _ = f.Name(&buf, sfnt.NameIDFull)
					family = strings.TrimSpace(family)
				}
				if family == "" {
					continue
				}
				key := strings.ToLower(family)
				b := builders[key]
				if b == nil {
					b = &familyBuilder{name: family, styles: make(map[string]bool)}
					builders[key] = b
					order = append(order, key)
				}
				style, _ := f.Name(&buf, sfnt.NameIDSubfamily)
				style = strings.TrimSpace(style)
				if style == "" {
					style = "Regular"
				}
				b.styles[style] = true

				regular := isRegular(f, &buf)
				if b.regular || (!regular && b.hasMeta) {
					continue
				}
				cov := make(map[string]Coverage, len(opts.Scripts))
				for _, s := range opts.Scripts {
					if c := coverageOf(f, &buf, s.Sample); c.Total > 0 {
						cov[s.Name] = c
					}
				}
				b.info = FamilyInfo{
					Name:      family,
					Path:      path,
					Index:     i,
					Monospace: isMonospace(f, &buf, probes),
					Coverage:  cov,
				}
				b.hasMeta = true
				if regular {
					b.regular = true
				}
			}
		})
	}

	out := make([]FamilyInfo, 0, len(order))
	for _, key := range order {
		b := builders[key]
		if !b.hasMeta {
			continue
		}
		b.info.Styles = make([]string, 0, len(b.styles))
		for style := range b.styles {
			b.info.Styles = append(b.info.Styles, style)
		}
		sort.Strings(b.info.Styles)
		out = append(out, b.info)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a == b {
			return out[i].Name < out[j].Name
		}
		return a < b
	})
	return out, nil
}

type familyBuilder struct {
	name    string
	styles  map[string]bool
	info    FamilyInfo
	hasMeta bool
	regular bool
}

// walkFontFiles visits the font files under root with the same hidden-file,
// depth and extension rules as Resolve.
func walkFontFiles(root string, fn func(string)) {
	root = strings.TrimSpace(root)
	if root == "" {
		return
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && path != root {
				return fs.SkipDir
			}
			return nil
		}
		if path != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != root && depthBelow(root, path) >= maxSearchDepth {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && isFontFile(d.Name()) {
			fn(path)
		}
		return nil
	})
}

// coverageOf counts distinct sample runes with a non-zero glyph index.
func coverageOf(f *sfnt.Font, buf *sfnt.Buffer, sample []rune) Coverage {
	var c Coverage
	seen := make(map[rune]bool, len(sample))
	for _, r := range sample {
		if seen[r] {
			continue
		}
		seen[r] = true
		c.Total++
		if gi, err := f.GlyphIndex(buf, r); err == nil && gi != 0 {
			c.Covered++
		}
	}
	return c
}

// isMonospace compares advances for the probe runes. PostTable.IsFixedPitch is
// only a fallback: some real monospaced fonts (macOS Courier) leave it false.
func isMonospace(f *sfnt.Font, buf *sfnt.Buffer, probes [][]rune) bool {
	var first int32
	have, differ := false, false
	seen := make(map[rune]bool)
	for _, probe := range probes {
		for _, r := range probe {
			if seen[r] {
				continue
			}
			seen[r] = true
			gi, err := f.GlyphIndex(buf, r)
			if err != nil || gi == 0 {
				continue
			}
			adv, err := f.GlyphAdvance(buf, gi, 1000, font.HintingNone)
			if err != nil || adv <= 0 {
				continue
			}
			if !have {
				first, have = int32(adv), true
				continue
			}
			if int32(adv) != first {
				differ = true
			}
		}
	}
	if have {
		return !differ
	}
	if post := f.PostTable(); post != nil {
		return post.IsFixedPitch
	}
	return false
}
