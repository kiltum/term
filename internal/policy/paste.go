package policy

// PasteNeedsWarning reports whether pasted text should trigger the unsafe-paste
// warning before it is sent to the PTY.
//
// The rule matches docs/SECURITY.md ("multiline/control-char paste warns"):
// a warning is needed when the text contains a C0 control other than horizontal
// tab. That includes LF and CR (multiline paste), ESC, NUL, BEL and the other
// C0 controls, plus DEL (0x7f). Printable text, UTF-8, spaces and tabs alone do
// not warn.
//
// bracketed says whether the application has enabled bracketed paste (mode
// 2004). It does not suppress the warning: bracketed paste still delivers the
// unsafe bytes to the application in one chunk and some line editors execute
// or interpret pasted newlines. The parameter is retained so callers can pass
// the current mode and future policy can distinguish the cases.
func PasteNeedsWarning(text string, bracketed bool) bool {
	_ = bracketed
	for _, r := range text {
		if r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// PasteNeedsWarningBytes is PasteNeedsWarning over raw clipboard bytes. It
// exists so a large paste does not need a string copy just to test its bytes;
// C0 controls and DEL are unambiguous single bytes in UTF-8, and bytes above
// 0x7f are printable text.
func PasteNeedsWarningBytes(data []byte, bracketed bool) bool {
	_ = bracketed
	for _, b := range data {
		if b == '\t' {
			continue
		}
		if b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}
