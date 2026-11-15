package themes

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const maxPlistDepth = 64

type plistKind int

const (
	plistDict plistKind = iota
	plistArray
	plistString
	plistReal
	plistInteger
	plistData
	plistBool
)

type plistNode struct {
	kind plistKind
	str  string
	num  float64
	data []byte
	dict map[string]*plistNode
	arr  []*plistNode
}

// parseXMLPlist parses the subset of the Apple XML plist format needed for
// iTerm2 and Terminal theme files: dict, array, key, string, real, integer,
// data, true and false.
func parseXMLPlist(data []byte) (*plistNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("no plist value found")
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "plist":
			continue
		case "dict", "array", "string", "real", "integer", "data", "true", "false":
			return parsePlistValue(dec, start, 0)
		default:
			return nil, fmt.Errorf("unsupported plist root element <%s>", start.Name.Local)
		}
	}
}

func parsePlistValue(dec *xml.Decoder, start xml.StartElement, depth int) (*plistNode, error) {
	if depth > maxPlistDepth {
		return nil, fmt.Errorf("plist nesting exceeds %d levels", maxPlistDepth)
	}
	switch start.Name.Local {
	case "dict":
		node := &plistNode{kind: plistDict, dict: make(map[string]*plistNode)}
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local != "key" {
					return nil, fmt.Errorf("plist dict: expected <key>, got <%s>", t.Name.Local)
				}
				key, err := readElementText(dec, t)
				if err != nil {
					return nil, err
				}
				valueStart, err := nextStartElement(dec)
				if err != nil {
					return nil, err
				}
				value, err := parsePlistValue(dec, valueStart, depth+1)
				if err != nil {
					return nil, err
				}
				node.dict[key] = value
			case xml.EndElement:
				if t.Name.Local == "dict" {
					return node, nil
				}
				return nil, fmt.Errorf("plist dict: unexpected </%s>", t.Name.Local)
			}
		}
	case "array":
		node := &plistNode{kind: plistArray}
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				value, err := parsePlistValue(dec, t, depth+1)
				if err != nil {
					return nil, err
				}
				node.arr = append(node.arr, value)
			case xml.EndElement:
				if t.Name.Local == "array" {
					return node, nil
				}
				return nil, fmt.Errorf("plist array: unexpected </%s>", t.Name.Local)
			}
		}
	case "string":
		text, err := readElementText(dec, start)
		if err != nil {
			return nil, err
		}
		return &plistNode{kind: plistString, str: text}, nil
	case "real":
		text, err := readElementText(dec, start)
		if err != nil {
			return nil, err
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			return nil, fmt.Errorf("plist real: %w", err)
		}
		return &plistNode{kind: plistReal, num: v, str: text}, nil
	case "integer":
		text, err := readElementText(dec, start)
		if err != nil {
			return nil, err
		}
		v, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("plist integer: %w", err)
		}
		return &plistNode{kind: plistInteger, num: float64(v), str: text}, nil
	case "data":
		text, err := readElementText(dec, start)
		if err != nil {
			return nil, err
		}
		decoded, err := decodeBase64(text)
		if err != nil {
			return nil, fmt.Errorf("plist data: %w", err)
		}
		return &plistNode{kind: plistData, data: decoded}, nil
	case "true", "false":
		if _, err := readElementText(dec, start); err != nil {
			return nil, err
		}
		return &plistNode{kind: plistBool, num: map[bool]float64{true: 1, false: 0}[start.Name.Local == "true"]}, nil
	default:
		return nil, fmt.Errorf("unsupported plist element <%s>", start.Name.Local)
	}
}

func readElementText(dec *xml.Decoder, start xml.StartElement) (string, error) {
	var sb strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			sb.Write(t)
		case xml.EndElement:
			if t.Name.Local == start.Name.Local {
				return sb.String(), nil
			}
			return "", fmt.Errorf("plist: unexpected </%s> in <%s>", t.Name.Local, start.Name.Local)
		case xml.StartElement:
			return "", fmt.Errorf("plist: element <%s> is not text-only", t.Name.Local)
		}
	}
}

func nextStartElement(dec *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, nil
		case xml.EndElement:
			return xml.StartElement{}, fmt.Errorf("plist: missing value before </%s>", t.Name.Local)
		}
	}
}

func decodeBase64(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	if b, err := base64.StdEncoding.DecodeString(clean); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(clean)
}

// parseITerm reads an iTerm2 .itermcolors plist.
func parseITerm(data []byte, name string) (Theme, error) {
	root, err := parseXMLPlist(data)
	if err != nil {
		return Theme{}, fmt.Errorf("xml plist: %w", err)
	}
	return parseITermRoot(root, name)
}

func parseITermRoot(root *plistNode, name string) (Theme, error) {
	if root.kind != plistDict {
		return Theme{}, fmt.Errorf("not an iTerm2 color file: root is not a dictionary")
	}
	b := newBuilder(name)
	found := false
	set := func(dst *string, key string) error {
		node, ok := root.dict[key]
		if !ok {
			return nil
		}
		found = true
		c, err := itermColor(node, key)
		if err != nil {
			return err
		}
		return b.setColor(dst, key, c)
	}

	if err := set(&b.theme.Background, "Background Color"); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Foreground, "Foreground Color"); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Cursor, "Cursor Color"); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Selection, "Selection Color"); err != nil {
		return Theme{}, err
	}
	for i := 0; i < 16; i++ {
		if err := set(&b.theme.Palette[i], fmt.Sprintf("Ansi %d Color", i)); err != nil {
			return Theme{}, err
		}
	}
	if !found {
		return Theme{}, fmt.Errorf("not an iTerm2 color file: no color keys found")
	}
	return b.theme, nil
}

// itermColor extracts a color from an iTerm2 "Color Space / Red Component /
// Green Component / Blue Component / Alpha Component" dictionary.
func itermColor(node *plistNode, key string) (string, error) {
	if node.kind != plistDict {
		return "", fmt.Errorf("%s: expected a color dictionary", key)
	}
	component := func(name string) (float64, bool, error) {
		child, ok := node.dict[name]
		if !ok {
			return 0, false, nil
		}
		v, err := plistNumber(child)
		if err != nil {
			return 0, true, fmt.Errorf("%s: %s: %w", key, name, err)
		}
		return v, true, nil
	}
	r, ok, err := component("Red Component")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s: missing Red Component", key)
	}
	g, ok, err := component("Green Component")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s: missing Green Component", key)
	}
	bl, ok, err := component("Blue Component")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s: missing Blue Component", key)
	}
	if alpha, ok, err := component("Alpha Component"); err != nil {
		return "", err
	} else if ok && (alpha < 1-1e-9 || alpha > 1+1e-9) {
		return "", fmt.Errorf("%s: alpha colors are not supported (alpha %g)", key, alpha)
	}
	return rgbHex(r, g, bl, key)
}

func plistNumber(node *plistNode) (float64, error) {
	switch node.kind {
	case plistReal, plistInteger, plistBool:
		return node.num, nil
	case plistString:
		v, err := strconv.ParseFloat(strings.TrimSpace(node.str), 64)
		if err != nil {
			return 0, fmt.Errorf("expected a number, got %q", node.str)
		}
		return v, nil
	case plistDict, plistArray, plistData:
		return 0, fmt.Errorf("expected a number")
	}
	return 0, fmt.Errorf("expected a number")
}

// parseTerminal reads an Apple Terminal .terminal plist.
func parseTerminal(data []byte, name string) (Theme, error) {
	root, err := parseXMLPlist(data)
	if err != nil {
		return Theme{}, fmt.Errorf("xml plist: %w", err)
	}
	return parseTerminalRoot(root, name)
}

func parseTerminalRoot(root *plistNode, name string) (Theme, error) {
	if root.kind != plistDict {
		return Theme{}, fmt.Errorf("not a Terminal theme file: root is not a dictionary")
	}
	b := newBuilder(name)
	found := false
	set := func(dst *string, key string) error {
		node, ok := root.dict[key]
		if !ok {
			return nil
		}
		found = true
		if node.kind != plistData {
			return fmt.Errorf("%s: expected a <data> archive", key)
		}
		c, err := nsColorFromArchive(node.data)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		return b.setColor(dst, key, c)
	}

	if err := set(&b.theme.Background, "BackgroundColor"); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Foreground, "TextColor"); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Cursor, "CursorColor"); err != nil {
		return Theme{}, err
	}
	if err := set(&b.theme.Selection, "SelectionColor"); err != nil {
		return Theme{}, err
	}
	ansi := []string{
		"ANSIBlackColor", "ANSIRedColor", "ANSIGreenColor", "ANSIYellowColor",
		"ANSIBlueColor", "ANSIMagentaColor", "ANSICyanColor", "ANSIWhiteColor",
		"ANSIBrightBlackColor", "ANSIBrightRedColor", "ANSIBrightGreenColor",
		"ANSIBrightYellowColor", "ANSIBrightBlueColor", "ANSIBrightMagentaColor",
		"ANSIBrightCyanColor", "ANSIBrightWhiteColor",
	}
	for i, key := range ansi {
		if err := set(&b.theme.Palette[i], key); err != nil {
			return Theme{}, err
		}
	}
	if !found {
		return Theme{}, fmt.Errorf("not a Terminal theme file: no color keys found")
	}
	return b.theme, nil
}
