package vt

import (
	"strings"
	"testing"
	"unsafe"
)

func TestSGRBasicAttributes(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[1;3;4;7;9;53mX")
	c := tm.s.CellAt(0, 0)
	for _, attr := range []Attr{AttrBold, AttrItalic, AttrUnderline, AttrReverse, AttrStrike, AttrOverline} {
		if c.Attr&attr == 0 {
			t.Errorf("missing attribute %d in %+v", attr, c)
		}
	}
	if c.Underline != UnderlineSingle {
		t.Fatalf("underline = %d", c.Underline)
	}
}

func TestSGRUnderlineStyles(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[4:3mA\x1b[4:0mB\x1b[21mC")
	tests := []struct {
		x    int
		want UnderlineStyle
	}{
		{0, UnderlineCurly},
		{1, UnderlineNone},
		{2, UnderlineDouble},
	}
	for _, tc := range tests {
		if got := tm.s.CellAt(tc.x, 0).Underline; got != tc.want {
			t.Errorf("cell %d underline = %d, want %d", tc.x, got, tc.want)
		}
	}
}

func TestSGRExtendedColorsSemicolon(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[1;38;5;196;48;2;1;2;3;4:3;58;5;9mX")
	c := tm.s.CellAt(0, 0)
	if c.Attr&AttrBold == 0 || c.Attr&AttrUnderline == 0 {
		t.Fatalf("attributes = %+v", c.Attr)
	}
	if c.FG != IndexedColor(196) {
		t.Errorf("fg = %+v", c.FG)
	}
	if c.BG != RGBColor(1, 2, 3) {
		t.Errorf("bg = %+v", c.BG)
	}
	if c.UL != IndexedColor(9) {
		t.Errorf("underline color = %+v", c.UL)
	}
	if c.Underline != UnderlineCurly {
		t.Errorf("underline = %d", c.Underline)
	}
}

func TestSGRExtendedColorsColon(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[38:2::1:2:3mA\x1b[38:5:200mB")
	if got := tm.s.CellAt(0, 0).FG; got != RGBColor(1, 2, 3) {
		t.Errorf("colon truecolor = %+v", got)
	}
	if got := tm.s.CellAt(1, 0).FG; got != IndexedColor(200) {
		t.Errorf("colon indexed = %+v", got)
	}
}

func TestSGRClampsComponents(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[38;2;300;0;0mX")
	if got := tm.s.CellAt(0, 0).FG; got != RGBColor(255, 0, 0) {
		t.Fatalf("fg = %+v", got)
	}
}

func TestSGRReset(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[31mR\x1b[0mN")
	if got := tm.s.CellAt(0, 0).FG; got != IndexedColor(1) {
		t.Errorf("red fg = %+v", got)
	}
	if got := tm.s.CellAt(1, 0); got.FG != DefaultColor() || got.Attr != 0 {
		t.Errorf("reset cell = %+v", got)
	}
}

func TestSGRBrightColors(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[91;104mX")
	c := tm.s.CellAt(0, 0)
	if c.FG != IndexedColor(9) || c.BG != IndexedColor(12) {
		t.Fatalf("cell = %+v", c)
	}
}

func TestSGRResetPreservesProtection(t *testing.T) {
	// DECSCA protection survives both the parameterized and the empty SGR
	// reset forms, so text printed after the reset is still protected from
	// selective erase.
	tm := newTerm(8, 2)
	tm.write("\x1b[1\"q") // DECSCA: protect
	tm.write("ab")
	tm.write("\x1b[0m") // SGR 0 must not end the protected area
	tm.write("cd")
	tm.write("\x1b[?2J") // DECSED
	if got := tm.line(0); got != "abcd" {
		t.Fatalf("DECSCA protection lost across SGR 0: row = %q, want abcd", got)
	}

	tm = newTerm(8, 2)
	tm.write("\x1bV") // SPA
	tm.write("xy")
	tm.write("\x1b[m") // empty SGR form
	tm.write("z")
	tm.write("\x1b[?2J")
	if got := tm.line(0); got != "xyz" {
		t.Fatalf("SPA protection lost across empty SGR: row = %q, want xyz", got)
	}
}

func TestModesAndDECRQM(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[?2004h\x1b[?2026h\x1b[?1000h\x1b[?1006h")
	m := tm.s.Modes()
	if !m.BracketedPaste || !m.SynchronizedOutput {
		t.Fatalf("modes = %+v", m)
	}
	if m.MouseMode != MouseVT200 || m.MouseEncoding != MouseEncodingSGR {
		t.Fatalf("mouse = %d/%d", m.MouseMode, m.MouseEncoding)
	}

	tm.write("\x1b[?2004$p")
	if got, want := string(tm.replies), "\x1b[?2004;1$y"; got != want {
		t.Fatalf("DECRQM set = %q, want %q", got, want)
	}

	tm.write("\x1b[?2004l\x1b[?2004$p")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[?2004;2$y") {
		t.Fatalf("DECRQM reset = %q", got)
	}
}

func TestDECRQMAnsiMode(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[4$p")
	if got, want := string(tm.replies), "\x1b[4;2$y"; got != want {
		t.Fatalf("DECRQM = %q, want %q", got, want)
	}
	tm.write("\x1b[4h\x1b[4$p")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[4;1$y") {
		t.Fatalf("DECRQM insert = %q", got)
	}
}

func TestDeviceAttributes(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[c")
	tm.write("\x1b[>c")
	tm.write("\x1b[=c")
	want := "\x1b[?64;1;2;6;9;15;16;17;18;21;22;28;29c\x1b[>41;400;0c\x1b[=1;0;0c"
	if got := string(tm.replies); got != want {
		t.Fatalf("DA replies = %q, want %q", got, want)
	}
}

func TestDSR(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("\x1b[5n")
	if got, want := string(tm.replies), "\x1b[0n"; got != want {
		t.Fatalf("DSR 5 = %q", got)
	}
	tm.write("\x1b[3;4H\x1b[6n")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[3;4R") {
		t.Fatalf("DSR 6 = %q", got)
	}
	tm.write("\x1b[?6n")
	if !strings.Contains(string(tm.replies), "\x1b[3;4R") {
		t.Fatalf("DECDSR = %q", tm.replies)
	}
}

func TestXTVersion(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[>q")
	if got, want := string(tm.replies), "\x1bP>|term(0.1.0)\x1b\\"; got != want {
		t.Fatalf("XTVERSION = %q, want %q", got, want)
	}
}

func TestWindowSizeReports(t *testing.T) {
	tm := newTerm(10, 4)
	tm.s.SetCellSize(8, 16)
	tm.write("\x1b[18t")
	if got, want := string(tm.replies), "\x1b[8;4;10t"; got != want {
		t.Fatalf("18t = %q, want %q", got, want)
	}
	tm.write("\x1b[14t")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[4;64;80t") {
		t.Fatalf("14t = %q", got)
	}
	tm.write("\x1b[16t")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[6;16;8t") {
		t.Fatalf("16t = %q", got)
	}
}

func TestKittyKeyboardFlags(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[>2u")
	if got := tm.s.Modes().KittyKeyboardFlags; got != 2 {
		t.Fatalf("flags = %d", got)
	}
	tm.write("\x1b[?u")
	if got, want := string(tm.replies), "\x1b[?2u"; got != want {
		t.Fatalf("query = %q, want %q", got, want)
	}
	tm.write("\x1b[<1u")
	if got := tm.s.Modes().KittyKeyboardFlags; got != 0 {
		t.Fatalf("flags after pop = %d", got)
	}
}

func TestModifyOtherKeys(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[>4;2m")
	if got := tm.s.Modes().ModifyOtherKeys; got != 2 {
		t.Fatalf("level = %d", got)
	}
	tm.write("\x1b[>4;0m")
	if got := tm.s.Modes().ModifyOtherKeys; got != 0 {
		t.Fatalf("level = %d", got)
	}
}

func TestDECSCUSR(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[4 q")
	c := tm.s.Cursor()
	if c.Style != CursorUnderline || c.Blink {
		t.Fatalf("cursor = %+v", c)
	}
	tm.write("\x1b[5 q")
	c = tm.s.Cursor()
	if c.Style != CursorBar || !c.Blink {
		t.Fatalf("cursor = %+v", c)
	}
}

func TestOSCTitle(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]2;hello\x07")
	if got := tm.s.Title(); got != "hello" {
		t.Fatalf("title = %q", got)
	}
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventTitle || events[0].Text != "hello" {
		t.Fatalf("events = %+v", events)
	}

	tm.write("\x1b]1;icon\x07")
	if got := tm.s.IconTitle(); got != "icon" {
		t.Fatalf("icon title = %q", got)
	}
}

func TestOSCPalette(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]4;1;rgb:00/ff/00\x07")
	if got := tm.s.PaletteColor(1); got != RGBColor(0, 255, 0) {
		t.Fatalf("palette 1 = %+v", got)
	}
	tm.write("\x1b]4;1;?\x07")
	if got, want := string(tm.replies), "\x1b]4;1;rgb:0000/ffff/0000\x1b\\"; got != want {
		t.Fatalf("palette query = %q, want %q", got, want)
	}
	tm.write("\x1b]104;1\x07")
	if got := tm.s.PaletteColor(1); got != RGBColor(0xcd, 0, 0) {
		t.Fatalf("palette after reset = %+v", got)
	}
}

func TestOSCDefaultColors(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]10;?\x07")
	if got, want := string(tm.replies), "\x1b]10;rgb:e5e5/e5e5/e5e5\x1b\\"; got != want {
		t.Fatalf("OSC 10 query = %q, want %q", got, want)
	}
	tm.write("\x1b]10;rgb:ffff/0000/0000\x07\x1b]11;rgb:0000/0000/ffff\x07")
	fg, bg, _ := tm.s.DefaultColors()
	if fg != RGBColor(255, 0, 0) || bg != RGBColor(0, 0, 255) {
		t.Fatalf("defaults = %+v / %+v", fg, bg)
	}
	tm.write("\x1b]110\x07\x1b]111\x07")
	fg, bg, _ = tm.s.DefaultColors()
	if fg != RGBColor(0xe5, 0xe5, 0xe5) || bg != RGBColor(0x1a, 0x1a, 0x1a) {
		t.Fatalf("defaults after reset = %+v / %+v", fg, bg)
	}
}

func TestOSCClipboard(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]52;c;aGk=\x07")
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventClipboard {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Selection != "c" || events[0].Data != "aGk=" || events[0].Query {
		t.Fatalf("clipboard event = %+v", events[0])
	}
	if len(tm.replies) != 0 {
		t.Fatalf("unexpected reply %q", tm.replies)
	}

	tm.write("\x1b]52;c;?\x07")
	events = tm.s.DrainEvents()
	if len(events) != 1 || !events[0].Query {
		t.Fatalf("query event = %+v", events)
	}
	if len(tm.replies) != 0 {
		t.Fatalf("OSC 52 query must not be answered: %q", tm.replies)
	}
}

func TestOSCHyperlink(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]8;;https://example.com\x07X")
	c := tm.s.CellAt(0, 0)
	if c.Link == 0 {
		t.Fatal("cell has no hyperlink")
	}
	link, ok := tm.s.Hyperlink(c.Link)
	if !ok || link.URI != "https://example.com" {
		t.Fatalf("link = %+v ok=%t", link, ok)
	}
	tm.write("\x1b]8;;\x07Y")
	if got := tm.s.CellAt(1, 0).Link; got != 0 {
		t.Fatalf("closed link still set: %d", got)
	}
}

func TestOSCHyperlinkSchemePolicy(t *testing.T) {
	allowed := []string{
		"http://example.com",
		"https://example.com",
		"mailto:user@example.com",
		"HTTPS://example.com",
	}
	for _, uri := range allowed {
		tm := newTerm(10, 1)
		tm.write("\x1b]8;;" + uri + "\x07X")
		c := tm.s.CellAt(0, 0)
		if c.Link == 0 {
			t.Errorf("allowed URI %q was dropped", uri)
			continue
		}
		link, ok := tm.s.Hyperlink(c.Link)
		if !ok || link.URI != uri {
			t.Errorf("link for %q = %+v ok=%t", uri, link, ok)
		}
	}

	disallowed := []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"ftp://example.com",
		"example.com", // no scheme
		"custom:thing",
	}
	for _, uri := range disallowed {
		tm := newTerm(10, 1)
		tm.write("\x1b]8;;" + uri + "\x07X")
		if got := tm.s.CellAt(0, 0).Link; got != 0 {
			t.Errorf("disallowed URI %q was stored as link %d", uri, got)
		}
	}

	// A disallowed URI closes an already-open link; it must not leave the
	// previous target in effect.
	tm := newTerm(10, 1)
	tm.write("\x1b]8;;https://ok.example\x07A")
	tm.write("\x1b]8;;file:///tmp/x\x07B")
	if tm.s.CellAt(0, 0).Link == 0 {
		t.Fatal("allowed link was not set")
	}
	if got := tm.s.CellAt(1, 0).Link; got != 0 {
		t.Fatalf("disallowed URI left link %d in effect", got)
	}
}

func TestOSCHyperlinkURICap(t *testing.T) {
	const scheme = "https://e.com/"
	tm := newTerm(10, 1)
	tooLong := scheme + strings.Repeat("a", maxLinkURIBytes-len(scheme)+1)
	tm.write("\x1b]8;;" + tooLong + "\x07X")
	if got := tm.s.CellAt(0, 0).Link; got != 0 {
		t.Fatalf("over-cap URI (%d bytes) was stored as link %d", len(tooLong), got)
	}

	tm = newTerm(10, 1)
	atCap := scheme + strings.Repeat("a", maxLinkURIBytes-len(scheme))
	if len(atCap) != maxLinkURIBytes {
		t.Fatalf("test URI length = %d", len(atCap))
	}
	tm.write("\x1b]8;;" + atCap + "\x07X")
	if got := tm.s.CellAt(0, 0).Link; got == 0 {
		t.Fatal("URI at the cap was rejected")
	}
}

func TestOSCHyperlinkSanitizesComponents(t *testing.T) {
	tm := newTerm(10, 1)
	// C0, DEL and a bidirectional override inside the URI are stripped before
	// storing; the params component is cleaned the same way.
	tm.write("\x1b]8;id=\x01x;https://exa\x00mple.com/\u202e\x7f\x07X")
	c := tm.s.CellAt(0, 0)
	if c.Link == 0 {
		t.Fatal("link was not stored")
	}
	link, ok := tm.s.Hyperlink(c.Link)
	if !ok {
		t.Fatal("link id did not resolve")
	}
	if want := "https://example.com/"; link.URI != want {
		t.Errorf("URI = %q, want %q", link.URI, want)
	}
	if want := "id=x"; link.Params != want {
		t.Errorf("params = %q, want %q", link.Params, want)
	}
}

// TestOSCHyperlinkDoesNotRetainPayload pins the cloning in linkTable.intern.
// The sanitized URI/params are views into the OSC payload, so storing them
// uncloned retained the whole sequence (up to the 1 MiB parser cap) for as long
// as the link table lived.
func TestOSCHyperlinkDoesNotRetainPayload(t *testing.T) {
	filler := strings.Repeat("p", 1<<16)
	params := filler[:maxLinkParamsBytes]
	uri := "https://example.com/" + filler[:64]
	tbl := newLinkTable()
	id := tbl.intern(Hyperlink{Params: params, URI: uri})
	if id == 0 {
		t.Fatal("link was not stored")
	}
	got, ok := tbl.get(id)
	if !ok || got.URI != uri || got.Params != params {
		t.Fatalf("stored link = %+v ok=%t", got, ok)
	}
	if unsafe.StringData(got.URI) == unsafe.StringData(uri) ||
		unsafe.StringData(got.Params) == unsafe.StringData(params) {
		t.Fatal("stored link aliases the caller's payload buffer")
	}
	if want := len(uri) + len(params); tbl.bytes != want {
		t.Fatalf("table bytes = %d, want %d", tbl.bytes, want)
	}
}

func TestOSCSanitizeStripsBidiControls(t *testing.T) {
	tm := newTerm(10, 2)
	payload := "a\x00b\x01c\x7fd\u061ce\u200ef\u200fg\u202ah\u202bi\u202cj\u202dk\u202el\u2066m\xc2\x80n"
	tm.write("\x1b]2;" + payload + "\x07")
	if got, want := tm.s.Title(), "abcdefghijklmn"; got != want {
		t.Fatalf("sanitized title = %q, want %q", got, want)
	}
	tm.s.DrainEvents()

	tm.write("\x1b]9;x\u202ey\x7fz\x07")
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventNotification {
		t.Fatalf("events = %+v", events)
	}
	if got, want := events[0].Body, "xyz"; got != want {
		t.Fatalf("sanitized notification = %q, want %q", got, want)
	}
}

func TestOSCShellIntegration(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("\x1b]133;A\x07")
	if got := tm.s.RowPrompt(0); got&PromptStart == 0 {
		t.Fatalf("prompt mark = %d", got)
	}
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].PromptKind != 'A' {
		t.Fatalf("events = %+v", events)
	}

	tm.write("\x1b]133;D;7\x07")
	if got := tm.s.grid().lines[0].ExitCode; got != 7 {
		t.Fatalf("exit code = %d", got)
	}
	events = tm.s.DrainEvents()
	if len(events) != 1 || events[0].PromptKind != 'D' || events[0].ExitCode != 7 {
		t.Fatalf("events = %+v", events)
	}
}

func TestOSCCWDAndNotification(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]7;file://localhost/tmp\x07")
	if got := tm.s.CWD(); got != "file://localhost/tmp" {
		t.Fatalf("cwd = %q", got)
	}
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventCWD {
		t.Fatalf("cwd events = %+v", events)
	}

	tm.write("\x1b]9;hello\x07")
	events = tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventNotification || events[0].Body != "hello" {
		t.Fatalf("notify events = %+v", events)
	}

	tm.write("\x1b]777;notify;Title;Body\x07")
	events = tm.s.DrainEvents()
	if len(events) != 1 || events[0].Title != "Title" || events[0].Body != "Body" {
		t.Fatalf("777 events = %+v", events)
	}
}

func TestDECRQSS(t *testing.T) {
	tm := newTerm(10, 5)
	tm.write("\x1bP$qm\x1b\\")
	if got, want := string(tm.replies), "\x1bP1$r0m\x1b\\"; got != want {
		t.Fatalf("DECRQSS SGR = %q, want %q", got, want)
	}

	tm.write("\x1b[1;31m\x1bP$qm\x1b\\")
	if got := string(tm.replies); !strings.HasSuffix(got, "0;1;38;5;1m\x1b\\") {
		t.Fatalf("DECRQSS SGR after set = %q", got)
	}

	tm.write("\x1bP$qr\x1b\\")
	if !strings.Contains(string(tm.replies), "\x1bP1$r1;5r\x1b\\") {
		t.Fatalf("DECRQSS margins = %q", tm.replies)
	}

	tm.write("\x1bP$qZ\x1b\\")
	if got := string(tm.replies); !strings.Contains(got, "\x1bP0$r\x1b\\") {
		t.Fatalf("DECRQSS unknown = %q", got)
	}
}

func TestXTGETTCAP(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1bP+q544e\x1b\\")
	if got, want := string(tm.replies), "\x1bP1+r544e=7465726d\x1b\\"; got != want {
		t.Fatalf("XTGETTCAP = %q, want %q", got, want)
	}
	tm.write("\x1bP+q7a7a\x1b\\")
	if got := string(tm.replies); !strings.Contains(got, "\x1bP0+r\x1b\\") {
		t.Fatalf("XTGETTCAP unknown = %q", got)
	}
}

func TestSGRColonColorWithoutColorSpace(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[38:2:1:2:3mX")
	if got := tm.s.CellAt(0, 0).FG; got != RGBColor(1, 2, 3) {
		t.Fatalf("fg = %+v", got)
	}
}

func TestDECRQCRA(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("ABC")
	tm.write("\x1b[7;0;1;1;1;3*y")
	if got, want := string(tm.replies), "\x1bP7!~00C6\x1b\\"; got != want {
		t.Fatalf("checksum = %q, want %q", got, want)
	}
}

func TestDECRQCRAOriginMode(t *testing.T) {
	tm := newTerm(10, 10)
	tm.write("\x1b[5;5HX")
	tm.write("\x1b[5;7r")          // top=5, bottom=7 (1-based)
	tm.write("\x1b[?69h\x1b[5;7s") // left=5, right=7
	tm.write("\x1b[?6h")           // origin mode
	tm.write("\x1b[1;0;1;1;1;1*y")
	if got, want := string(tm.replies), "\x1bP1!~0058\x1b\\"; got != want {
		t.Fatalf("origin checksum = %q, want %q", got, want)
	}
}

func TestDECRQCRAEmptyCells(t *testing.T) {
	tm := newTerm(5, 5)
	tm.write("\x1b[1;0;2;1;2;2*y")
	if got, want := string(tm.replies), "\x1bP1!~0040\x1b\\"; got != want {
		t.Fatalf("empty checksum = %q, want %q", got, want)
	}
}

func TestXTGETTCAPPreservesCase(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1bP+q436F\x1b\\")
	if got, want := string(tm.replies), "\x1bP1+r436F=323536\x1b\\"; got != want {
		t.Fatalf("XTGETTCAP = %q, want %q", got, want)
	}
}

func TestOSCSpecialColors(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]4;256;#aaaabbbbcccc\x07")
	tm.write("\x1b]4;256;?\x07")
	if got, want := string(tm.replies), "\x1b]4;256;rgb:aaaa/bbbb/cccc\x1b\\"; got != want {
		t.Fatalf("OSC 4 special query = %q, want %q", got, want)
	}

	tm.write("\x1b]5;1;#010203\x07")
	tm.write("\x1b]5;1;?\x07")
	if got := string(tm.replies); !strings.Contains(got, "\x1b]5;1;rgb:0101/0202/0303\x1b\\") {
		t.Fatalf("OSC 5 query = %q", got)
	}

	tm.write("\x1b]105\x07")
	tm.write("\x1b]4;256;?\x07")
	if got := string(tm.replies); !strings.Contains(got, "\x1b]4;256;rgb:ffff/ffff/ffff\x1b\\") {
		t.Fatalf("special color reset = %q", got)
	}
}

func TestOSC104EmptyResetsAll(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]4;3;#aabbcc\x07")
	tm.write("\x1b]104;\x07")
	tm.write("\x1b]4;3;?\x07")
	if got, want := string(tm.replies), "\x1b]4;3;rgb:cdcd/cdcd/0000\x1b\\"; got != want {
		t.Fatalf("OSC 104 reset = %q, want %q", got, want)
	}
}

func TestOSC7SanitizedAndBounded(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]7;file://host/\x01tmp/\u202e\x07")
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventCWD {
		t.Fatalf("events = %+v", events)
	}
	if got, want := tm.s.CWD(), "file://host/tmp/"; got != want || events[0].Text != want {
		t.Fatalf("cwd = %q event=%q, want %q", got, events[0].Text, want)
	}
}

func TestOSCPointerShape(t *testing.T) {
	sc := New(10, 2)
	sc.Write([]byte("\x1b]22;hand\x07"))
	events := sc.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventPointerShape || events[0].Text != "hand" {
		t.Fatalf("pointer shape events = %+v", events)
	}

	// An empty value restores the default pointer.
	sc.Write([]byte("\x1b]22;\x07"))
	events = sc.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventPointerShape || events[0].Text != "" {
		t.Fatalf("reset pointer events = %+v", events)
	}

	// Queries are not answered by the core.
	sc.Write([]byte("\x1b]22;?\x07"))
	if events := sc.DrainEvents(); len(events) != 0 {
		t.Fatalf("pointer query produced %+v", events)
	}

	// Control and bidi characters are stripped before the event escapes.
	sc.Write([]byte("\x1b]22;a\x1b\u202eb\x07"))
	events = sc.DrainEvents()
	if len(events) != 1 || events[0].Text != "ab" {
		t.Fatalf("sanitized pointer shape = %+v", events)
	}
}

func TestOSCFontChange(t *testing.T) {
	sc := New(10, 2)
	sc.Write([]byte("\x1b]50;Menlo\x07"))
	events := sc.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventFont || events[0].Text != "Menlo" {
		t.Fatalf("font events = %+v", events)
	}

	sc.Write([]byte("\x1b]50;?\x07"))
	if events := sc.DrainEvents(); len(events) != 0 {
		t.Fatalf("font query produced %+v", events)
	}

	sc.Write([]byte("\x1b]50;Fira\x1b Code\x07"))
	events = sc.DrainEvents()
	if len(events) != 1 || events[0].Text != "Fira Code" {
		t.Fatalf("sanitized font event = %+v", events)
	}
}
