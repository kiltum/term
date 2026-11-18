package vt

import (
	"bufio"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// protocolTestRegistry maps every v1 ID in docs/PROTOCOL.md to at least one
// existing Go test. Several IDs may share a grouped test, and a test does not
// need to be named TestProtocol_<ID>; TestProtocolCoverage enforces both the
// coverage and the existence of each named function.
//
// Tests in other packages are qualified with the package directory name
// (input.TestEncodeKeys, clientui.TestKeyFiltersRouteInput).
var protocolTestRegistry = map[string][]string{
	// C0 controls.
	"C0-BEL":    {"TestBellEvent"},
	"C0-BS":     {"TestBackspace"},
	"C0-HT":     {"TestTabStopsProtocol"},
	"C0-LF":     {"TestC0LineAndDeleteControls"},
	"C0-VT":     {"TestC0LineAndDeleteControls"},
	"C0-FF":     {"TestC0LineAndDeleteControls"},
	"C0-CR":     {"TestC0LineAndDeleteControls"},
	"C0-SOSI":   {"TestCharsetG1Shift"},
	"C0-CANSUB": {"TestCANAbortsCSI"},
	"C0-ESC":    {"TestESCSequenceInProgressAcrossWrites"},
	"C0-DEL":    {"TestC0LineAndDeleteControls"},

	// ESC sequences.
	"ESC-DECSC":   {"TestSaveRestoreCursor"},
	"ESC-DECRC":   {"TestSaveRestoreCursor"},
	"ESC-IND":     {"TestIndexClearsPendingWrap"},
	"ESC-NEL":     {"TestC0LineAndDeleteControls"},
	"ESC-HTS":     {"TestTabStopsProtocol"},
	"ESC-RI":      {"TestReverseIndexScrollsAtTop"},
	"ESC-RIS":     {"TestFullReset"},
	"ESC-DECALN":  {"TestDECALN"},
	"ESC-DECBI":   {"TestIndexLeftRight"},
	"ESC-DECFI":   {"TestIndexLeftRight"},
	"ESC-DECKPAM": {"TestESCKeypadAndProtection"},
	"ESC-DECKPNM": {"TestESCKeypadAndProtection"},
	"ESC-DECID":   {"TestDeviceAttributes"},
	"ESC-SPA":     {"TestESCKeypadAndProtection"},
	"ESC-EPA":     {"TestESCKeypadAndProtection"},
	"ESC-DCS":     {"TestDECRQSS"},
	"ESC-OSC":     {"TestOSCTitle"},
	"ESC-APC":     {"TestProtocol_APCKitty"},
	"ESC-ST":      {"TestOSCTerminatorsEquivalent"},

	// CSI cursor, editing and scrolling.
	"CSI-CUU":     {"TestCursorMovementClamps"},
	"CSI-CUD":     {"TestCursorMovementClamps"},
	"CSI-CUF":     {"TestCursorColumnCommands"},
	"CSI-CUB":     {"TestCursorColumnCommands"},
	"CSI-CNL":     {"TestCursorColumnCommands"},
	"CSI-CPL":     {"TestCursorColumnCommands"},
	"CSI-CHA":     {"TestCursorColumnCommands"},
	"CSI-CUP":     {"TestCSIMissingParameters"},
	"CSI-HVP":     {"TestCursorPositionVariants"},
	"CSI-CHT":     {"TestTabStopsProtocol"},
	"CSI-CBT":     {"TestTabStopsProtocol"},
	"CSI-HPA":     {"TestCursorColumnCommands"},
	"CSI-HPR":     {"TestCursorPositionVariants"},
	"CSI-VPA":     {"TestCursorPositionVariants"},
	"CSI-VPR":     {"TestCursorPositionVariants"},
	"CSI-ED":      {"TestEraseLineAndDisplay"},
	"CSI-EL":      {"TestEraseLineAndDisplay"},
	"CSI-DECSED":  {"TestSelectiveErase"},
	"CSI-DECSEL":  {"TestSelectiveErase"},
	"CSI-IL":      {"TestInsertAndDeleteLines"},
	"CSI-DL":      {"TestInsertAndDeleteLines"},
	"CSI-DCH":     {"TestInsertAndDeleteChars"},
	"CSI-ICH":     {"TestInsertAndDeleteChars"},
	"CSI-ECH":     {"TestEraseChars"},
	"CSI-SU":      {"TestVerticalScrollingCommands"},
	"CSI-SD":      {"TestVerticalScrollingCommands"},
	"CSI-REP":     {"TestRepeatLastCharacter"},
	"CSI-TBC":     {"TestTabStopsProtocol"},
	"CSI-SCOSC":   {"TestSaveRestoreCursorCSI"},
	"CSI-SCORC":   {"TestSaveRestoreCursorCSI"},
	"CSI-DECSTBM": {"TestScrollRegionLeavesTopAlone"},
	"CSI-DECSLRM": {"TestLeftRightMargins"},
	"CSI-DECSCUSR": {
		"TestDECSCUSR", "TestDECRQSSDECSCUSR",
	},
	"CSI-DECSCA":  {"TestSelectiveErase"},
	"CSI-DECSCL":  {"TestDECSCLConformance"},
	"CSI-DECCRA":  {"TestRectOps"},
	"CSI-DECFRA":  {"TestRectOps"},
	"CSI-DECERA":  {"TestRectOps"},
	"CSI-DECSERA": {"TestSelectiveErase"},
	"CSI-DECIC":   {"TestInsertDeleteColumns"},
	"CSI-DECDC":   {"TestInsertDeleteColumns"},
	"CSI-SGR": {
		"TestSGRBasicAttributes", "TestSGRUnderlineStyles",
		"TestSGRExtendedColorsSemicolon", "TestSGRExtendedColorsColon",
		"TestSGRClampsComponents", "TestSGRReset", "TestSGRBrightColors",
		"TestSGRColonColorWithoutColorSpace", "TestSGRResetPreservesProtection",
	},
	"CSI-SM":     {"TestDECRQMAnsiMode"},
	"CSI-RM":     {"TestDECRQMAnsiMode"},
	"CSI-DECSET": {"TestModesAndDECRQM"},
	"CSI-DECRST": {"TestModesAndDECRQM"},

	// CSI reports, queries and window operations.
	"CSI-DSR":                {"TestDSR"},
	"CSI-DECDSR":             {"TestDECDSRReports"},
	"CSI-DA1":                {"TestDeviceAttributes"},
	"CSI-DA2":                {"TestDeviceAttributes"},
	"CSI-DA3":                {"TestDeviceAttributes"},
	"CSI-XTVERSION":          {"TestXTVersion"},
	"CSI-DECRQM":             {"TestModesAndDECRQM"},
	"CSI-XTSAVE":             {"TestXtermSaveRestoreMode"},
	"CSI-XTRESTORE":          {"TestXtermSaveRestoreMode"},
	"CSI-DECRQCRA":           {"TestDECRQCRA"},
	"CSI-WINOPS-SIZE":        {"TestWindowSizeReports"},
	"CSI-WINOPS-PIXELS":      {"TestWindowSizeReports"},
	"CSI-WINOPS-CELL":        {"TestWindowSizeReports"},
	"CSI-WINOPS-TITLE":       {"TestTitleStack"},
	"CSI-WINOPS-RESIZE":      {"TestWindowOpsVirtualWindow"},
	"CSI-WINOPS-PIXELRESIZE": {"TestWindowOpsVirtualWindow"},
	"CSI-WINOPS-SCREENPIXELS": {
		"TestWindowOpsVirtualWindow",
	},
	"CSI-WINOPS-SCREENCHARS": {"TestWindowOpsVirtualWindow"},
	"CSI-WINOPS-STATE":       {"TestWindowOpsVirtualWindow"},
	"CSI-WINOPS-MOVE":        {"TestWindowOpsVirtualWindow"},
	"CSI-WINOPS-MAXIMIZE":    {"TestWindowOpsVirtualWindow"},
	"CSI-WINOPS-FULLSCREEN":  {"TestWindowOpsVirtualWindow"},
	"CSI-DECSLPP":            {"TestWindowOpsVirtualWindow"},
	"CSI-XTSMTITLE":          {"TestXTSMTitleHex"},

	// DEC private modes.
	"DECCKM":       {"input.TestEncodeKeys"},
	"DECSCNM":      {"TestReverseVideoMarksFullDamage"},
	"DECOM":        {"TestOriginMode"},
	"DECAWM":       {"TestAutoWrap"},
	"DECARM":       {"TestModesAndDECRQM"},
	"DECSTBM-69":   {"TestLeftRightMargins"},
	"DECCOLM":      {"TestDECCOLM"},
	"DECCKM-X10":   {"input.TestEncodeMouseModeFiltering"},
	"DECTCEM":      {"TestDECSCUSR"},
	"DECCKM-BLINK": {"TestDECSCUSR"},
	"ALT47":        {"TestAltScreen47"},
	"ALT1047":      {"TestAltScreen47"},
	"ALT1048":      {"TestSaveRestoreMode1048"},
	"ALT1049":      {"TestAltScreen1049"},
	"MOUSE1000":    {"input.TestEncodeMouseModeFiltering"},
	"MOUSE1002":    {"input.TestEncodeMouseModeFiltering"},
	"MOUSE1003":    {"input.TestEncodeMouseModeFiltering"},
	"MOUSE1005":    {"input.TestEncodeMouseUTF8Coordinates"},
	"MOUSE1006":    {"input.TestEncodeMouseSGR"},
	"MOUSE1015":    {"input.TestEncodeMouseURXVT"},
	"FOCUS1004":    {"clientui.TestKeyFiltersRouteInput"},
	"META1034":     {"input.TestEncodeKeys"},
	"ALT1036":      {"input.TestEncodeKeys"},
	"ALT1039":      {"input.TestEncodeKeys"},
	"BRACKETPASTE": {"input.TestEncodePaste"},
	"SYNCOUT":      {"TestModesAndDECRQM"},
	"GRAPHEME":     {"TestEmojiZWJCluster"},

	// ANSI modes.
	"IRM": {"TestInsertMode"},
	"LNM": {"TestLNMNewLineMode"},

	// OSC.
	"OSC0":        {"TestOSCTitle"},
	"OSC1":        {"TestOSCTitle"},
	"OSC2":        {"TestOSCTitle"},
	"OSC4":        {"TestOSCPalette"},
	"OSC5":        {"TestOSCSpecialColors"},
	"OSC7":        {"TestOSCCWDAndNotification"},
	"OSC8":        {"TestOSCHyperlink", "TestOSCHyperlinkSanitizesComponents", "clientui.TestLinkAtDocument"},
	"OSC9":        {"TestOSCCWDAndNotification"},
	"OSC10":       {"TestOSCDefaultColors"},
	"OSC11":       {"TestOSCDefaultColors"},
	"OSC12":       {"TestOSCDefaultColors"},
	"OSC22":       {"TestOSCPointerShape"},
	"OSC50":       {"TestOSCFontChange"},
	"OSC52":       {"TestOSCClipboard"},
	"OSC104":      {"TestOSC104EmptyResetsAll"},
	"OSC105":      {"TestOSCSpecialColors"},
	"OSC110":      {"TestOSCDefaultColors"},
	"OSC111":      {"TestOSCDefaultColors"},
	"OSC112":      {"TestOSCDefaultColors"},
	"OSC133":      {"TestOSCShellIntegration"},
	"OSC1337-IMG": {"TestProtocol_OSC1337IMG", "TestProtocol_OSC1337ImageMultipart", "TestProtocol_OSC1337ImageSizingAndDownload"},
	"OSC777":      {"TestOSCCWDAndNotification"},
	"OSC7501": {
		"TestProgramStatusReportAndQuery", "TestProgramStatusLimitsAndValidation",
		"TestProgramStatusLifetimes",
	},
	"APC-KITTY": {
		"TestProtocol_APCKitty", "TestProtocol_APCKittyQueries", "TestProtocol_APCKittyChunkedAndStored",
		"TestKittyAnimationFrames", "TestKittyAnimationPlaceUsesCurrentFrame",
		"TestKittyUnicodePlaceholders", "TestKittyPlaceholderInheritance", "TestKittyVirtualPlacementEvent",
	},
	"APC-OTHER":     {"TestAPCUnknownDiscarded"},
	"DCS-DECRQSS":   {"TestDECRQSS"},
	"DCS-XTGETTCAP": {"TestXTGETTCAP"},
	"DCS-SIXEL": {
		"TestProtocol_DCSSixel", "TestSixelRasterAttributes",
		"TestSixelBackgroundTransparency", "TestSixelColorModels",
		"TestSixelMalformedAndCaps", "TestSixelCursorAdvancesAndScrolls",
	},

	// Character sets.
	"CS-ASCII":       {"TestCharsetG1Shift"},
	"CS-UK":          {"TestCharsetG1Shift"},
	"CS-DECGRAPHICS": {"TestCharsetDECGraphics"},
	"CS-UTF8":        {"TestUTF8SplitAcrossWrites"},

	// Input protocols.
	"IN-LEGACY":      {"input.TestEncodeKeys"},
	"IN-MODIFIERS":   {"input.TestEncodeModifyOtherKeys"},
	"IN-KITTY-KBD":   {"input.TestEncodeKitty"},
	"IN-MOUSE-X10":   {"input.TestEncodeMouseLegacy"},
	"IN-MOUSE-SGR":   {"input.TestEncodeMouseSGR"},
	"IN-MOUSE-URXVT": {"input.TestEncodeMouseURXVT"},
	"IN-PASTE":       {"input.TestEncodePaste"},
	"IN-FOCUS":       {"clientui.TestKeyFiltersRouteInput"},
	"IN-IME":         {"clientui.TestKeyFiltersRouteInput"},
}

var protocolIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)

// TestProtocolCoverage is the machine-checked half of the protocol contract.
// It parses docs/PROTOCOL.md, requires every v1 ID to be registered against an
// existing test, and rejects registry entries for v2/out or unknown IDs.
func TestProtocolCoverage(t *testing.T) {
	statuses, err := readProtocolStatuses("../docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) == 0 {
		t.Fatal("docs/PROTOCOL.md contained no protocol IDs")
	}
	tests := collectTestFunctions(t)

	for id, status := range statuses {
		names, registered := protocolTestRegistry[id]
		switch status {
		case "v1":
			if !registered {
				t.Errorf("v1 ID %s has no entry in protocolTestRegistry", id)
				continue
			}
			if len(names) == 0 {
				t.Errorf("v1 ID %s is registered without a test", id)
			}
			for _, name := range names {
				if !tests[name] {
					t.Errorf("%s maps to missing test %s", id, name)
				}
			}
		case "v2", "out":
			if registered {
				t.Errorf("%s is %s but protocolTestRegistry still maps it", id, status)
			}
		}
	}
	for id := range protocolTestRegistry {
		if status, ok := statuses[id]; !ok {
			t.Errorf("registry ID %s is not present in docs/PROTOCOL.md", id)
		} else if status != "v1" {
			t.Errorf("registry ID %s is %s, not v1", id, status)
		}
	}
}

// readProtocolStatuses extracts ID/status pairs from the markdown tables. A
// row is a protocol row when its first cell looks like an ID and its
// penultimate cell is one of the status words.
func readProtocolStatuses(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	statuses := map[string]string{}
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			continue
		}
		id := strings.TrimSpace(cells[1])
		status := strings.TrimSpace(cells[len(cells)-2])
		if !protocolIDPattern.MatchString(id) {
			continue
		}
		if status != "v1" && status != "v2" && status != "out" {
			continue
		}
		if old, ok := statuses[id]; ok && old != status {
			return nil, fmt.Errorf("%s:%d: ID %s has conflicting statuses %q and %q", path, lineNo, id, old, status)
		}
		statuses[id] = status
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return statuses, nil
}

// collectTestFunctions gathers top-level Test functions from vt and the two
// packages the protocol matrix also names (input encoding and UI routing).
func collectTestFunctions(t *testing.T) map[string]bool {
	t.Helper()
	dirs := []struct {
		prefix string
		dir    string
	}{
		{"", "."},
		{"input.", "../internal/input"},
		{"clientui.", "../internal/clientui"},
	}
	tests := map[string]bool{}
	fset := token.NewFileSet()
	for _, d := range dirs {
		files, err := filepath.Glob(filepath.Join(d.dir, "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no test files in %s", d.dir)
		}
		for _, file := range files {
			parsed, err := goparser.ParseFile(fset, file, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", file, err)
			}
			for _, decl := range parsed.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") {
					continue
				}
				tests[d.prefix+fn.Name.Name] = true
			}
		}
	}
	return tests
}

// TestC0LineAndDeleteControls covers the C0 and NEL rows that grouped tests
// otherwise leave implicit.
func TestC0LineAndDeleteControls(t *testing.T) {
	for name, control := range map[string]byte{
		"LF": '\n',
		"VT": '\v',
		"FF": '\f',
	} {
		t.Run(name, func(t *testing.T) {
			tm := newTerm(6, 2)
			tm.write("ab")
			tm.write(string([]byte{control}))
			tm.write("c")
			if got := tm.line(0); got != "ab" {
				t.Errorf("row 0 = %q", got)
			}
			if got := tm.line(1); got != "  c" {
				t.Errorf("row 1 = %q, want column preserved", got)
			}
		})
	}

	t.Run("CR", func(t *testing.T) {
		tm := newTerm(6, 1)
		tm.write("ab\rc")
		if got := tm.line(0); got != "cb" {
			t.Errorf("row 0 = %q", got)
		}
	})

	t.Run("DEL", func(t *testing.T) {
		tm := newTerm(6, 1)
		tm.write("ab\x7fc")
		if got := tm.line(0); got != "abc" {
			t.Errorf("row 0 = %q", got)
		}
	})

	t.Run("NEL", func(t *testing.T) {
		tm := newTerm(6, 2)
		tm.write("ab\x1bEc")
		if got := tm.line(1); got != "c" {
			t.Errorf("row 1 = %q, want carriage return plus line feed", got)
		}
	})
}

// TestDECCOLM verifies the 80/132-column mode is gated by mode 40, matching
// xterm, and that DECRQM reports the resulting state.
func TestDECCOLM(t *testing.T) {
	tm := newTerm(80, 24)
	tm.write("\x1b[?3h")
	if cols, _ := tm.s.Size(); cols != 80 {
		t.Fatalf("DECCOLM without Allow80To132 resized to %d columns", cols)
	}

	tm.write("\x1b[?40h\x1b[?3h")
	if cols, rows := tm.s.Size(); cols != 132 || rows != 24 {
		t.Fatalf("DECCOLM set size = %dx%d, want 132x24", cols, rows)
	}
	tm.replies = nil
	tm.write("\x1b[?3$p")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[?3;1$y") {
		t.Fatalf("DECRQM DECCOLM set = %q", got)
	}

	tm.write("\x1b[?3l")
	if cols, rows := tm.s.Size(); cols != 80 || rows != 24 {
		t.Fatalf("DECCOLM reset size = %dx%d, want 80x24", cols, rows)
	}
	tm.replies = nil
	tm.write("\x1b[?3$p")
	if got := string(tm.replies); !strings.Contains(got, "\x1b[?3;2$y") {
		t.Fatalf("DECRQM DECCOLM reset = %q", got)
	}
}

// TestCursorPositionVariants covers HVP, HPR, VPA and VPR, whose behavior is
// shared with CUP/CHA but which no other test names.
func TestCursorPositionVariants(t *testing.T) {
	tm := newTerm(20, 10)
	tm.write("\x1b[4;7f") // HVP
	if c := tm.s.Cursor(); c.X != 6 || c.Y != 3 {
		t.Fatalf("HVP cursor = %+v", c)
	}
	tm.write("\x1b[2a") // HPR
	if c := tm.s.Cursor(); c.X != 8 {
		t.Fatalf("HPR cursor = %+v", c)
	}
	tm.write("\x1b[8d") // VPA
	if c := tm.s.Cursor(); c.Y != 7 {
		t.Fatalf("VPA cursor = %+v", c)
	}
	tm.write("\x1b[2e") // VPR
	if c := tm.s.Cursor(); c.Y != 9 {
		t.Fatalf("VPR cursor = %+v", c)
	}
}

// TestSaveRestoreCursorCSI covers SCOSC/SCORC (CSI s / CSI u) without DECLRMM.
func TestSaveRestoreCursorCSI(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("\x1b[3;4H\x1b[s\x1b[1;1H\x1b[u")
	if c := tm.s.Cursor(); c.X != 3 || c.Y != 2 {
		t.Fatalf("cursor = %+v, want x=3 y=2", c)
	}
}

// TestXTSMTitleHex covers CSI > Pp ; Pq t for hex-encoded title input and
// WINOPS 21 reports.
func TestXTSMTitleHex(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[>0;1t")      // hex on set, hex on report
	tm.write("\x1b]2;6869\x07") // "hi"
	if got := tm.s.Title(); got != "hi" {
		t.Fatalf("title = %q, want hi", got)
	}
	tm.replies = nil
	tm.write("\x1b[21t")
	if got, want := string(tm.replies), "\x1b]l6869\x1b\\"; got != want {
		t.Fatalf("title report = %q, want %q", got, want)
	}
}

// TestESCKeypadAndProtection covers DECKPAM/DECKPNM and SPA/EPA.
func TestESCKeypadAndProtection(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b=")
	if !tm.s.Modes().ApplicationKeypad {
		t.Fatal("DECKPAM did not set application keypad")
	}
	tm.write("\x1b>")
	if tm.s.Modes().ApplicationKeypad {
		t.Fatal("DECKPNM did not clear application keypad")
	}

	tm.write("\x1bVX\x1bWY")
	if tm.s.CellAt(0, 0).Attr&AttrProtected == 0 {
		t.Error("SPA did not protect the written cell")
	}
	if tm.s.CellAt(1, 0).Attr&AttrProtected != 0 {
		t.Error("EPA did not clear protection")
	}
}

// TestLNMNewLineMode covers ANSI mode 20.
func TestLNMNewLineMode(t *testing.T) {
	tm := newTerm(6, 3)
	tm.write("\x1b[20h")
	tm.write("ab\nc")
	if got := tm.line(1); got != "c" {
		t.Fatalf("row 1 = %q, want column reset by LNM", got)
	}
	tm.write("\x1b[20l")
	tm.write("d\ne")
	if got := tm.line(1); got != "cd" {
		t.Fatalf("row 1 = %q", got)
	}
	if got := tm.line(2); got != "  e" {
		t.Fatalf("row 2 = %q, want column preserved after LNM reset", got)
	}
}

// TestAPCUnknownDiscarded covers the APC-OTHER row: unknown APC payloads are
// consumed and never rendered.
func TestAPCUnknownDiscarded(t *testing.T) {
	tm := newTerm(10, 1)
	tm.write("a\x1b_unknown;payload\x1b\\b")
	if got := tm.line(0); got != "ab" {
		t.Fatalf("row 0 = %q", got)
	}
	if events := tm.s.DrainEvents(); len(events) != 0 {
		t.Fatalf("unknown APC emitted events: %+v", events)
	}
}
