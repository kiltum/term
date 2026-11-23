package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/kiltum/term/internal/fonts"
)

// fontListOptions is the parsed form of term -list-fonts.
type fontListOptions struct {
	scripts []string
	chars   string
	verbose bool
	asJSON  bool
	any     bool
}

// runListFonts prints monospaced font families, optionally filtered to those
// whose regular face covers every requested script and custom character.
func runListFonts(opts fontListOptions) error {
	scripts := make([]fonts.Script, 0, len(opts.scripts)+1)
	seen := make(map[string]bool)
	add := func(name string) error {
		s, ok := fonts.ScriptByName(name)
		if !ok {
			return fmt.Errorf("unknown script %q (available: %s)", name, strings.Join(fonts.ScriptNames(), ", "))
		}
		if !seen[s.Name] {
			seen[s.Name] = true
			scripts = append(scripts, s)
		}
		return nil
	}
	for _, name := range opts.scripts {
		for _, part := range strings.Split(name, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if err := add(part); err != nil {
				return err
			}
		}
	}
	if chars := []rune(opts.chars); len(chars) > 0 {
		scripts = append(scripts, fonts.Script{Name: "chars", Sample: chars})
	}

	families, err := fonts.List(fonts.ListOptions{Dirs: fonts.DefaultDirs(), Scripts: scripts})
	if err != nil {
		return err
	}
	families = filterFontFamilies(families, scripts, opts.any)
	return writeFontFamilies(os.Stdout, families, scripts, opts.verbose, opts.asJSON)
}

// filterFontFamilies keeps monospaced families whose regular face covers every
// requested script completely, or any one when any is set. No scripts means
// every monospaced family.
func filterFontFamilies(all []fonts.FamilyInfo, scripts []fonts.Script, anyMatch bool) []fonts.FamilyInfo {
	out := make([]fonts.FamilyInfo, 0, len(all))
	for _, f := range all {
		if !f.Monospace {
			continue
		}
		if len(scripts) == 0 {
			out = append(out, f)
			continue
		}
		matched := 0
		for _, s := range scripts {
			c, has := f.Coverage[s.Name]
			if has && c.Total > 0 && c.Covered == c.Total {
				matched++
			}
		}
		if (anyMatch && matched > 0) || (!anyMatch && matched == len(scripts)) {
			out = append(out, f)
		}
	}
	return out
}

// writeFontFamilies prints family names, a verbose table, or JSON.
func writeFontFamilies(w io.Writer, families []fonts.FamilyInfo, scripts []fonts.Script, verbose, asJSON bool) error {
	if families == nil {
		families = []fonts.FamilyInfo{}
	}
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(families)
	}
	if !verbose {
		for _, f := range families {
			_, _ = fmt.Fprintln(w, f.Name)
		}
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprint(tw, "FAMILY\tSTYLES\tFILE")
	for _, s := range scripts {
		_, _ = fmt.Fprintf(tw, "\t%s", strings.ToUpper(s.Name))
	}
	_, _ = fmt.Fprintln(tw)
	for _, f := range families {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s", f.Name, strings.Join(f.Styles, ", "), f.Path)
		for _, s := range scripts {
			c := f.Coverage[s.Name]
			_, _ = fmt.Fprintf(tw, "\t%d/%d", c.Covered, c.Total)
		}
		_, _ = fmt.Fprintln(tw)
	}
	return tw.Flush()
}
