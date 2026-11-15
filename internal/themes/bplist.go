package themes

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	maxBplistObjects = 100_000
	maxBplistDepth   = 64
	// maxBplistVisits bounds the total number of objects materialized by
	// resolve. A tiny, highly shared object graph can reference the same
	// children twice at every level, which would otherwise expand
	// exponentially while staying under the depth cap.
	maxBplistVisits = 100_000
)

type bpKind int

const (
	bpNullKind bpKind = iota
	bpBoolKind
	bpIntKind
	bpRealKind
	bpDateKind
	bpDataKind
	bpStringKind
	bpUIDKind
	bpArrayKind
	bpSetKind
	bpDictKind
)

type bpObject struct {
	kind bpKind
	str  string
	data []byte
	num  float64
	uint uint64
	refs []uint64 // arrays/sets, or alternating keys/values for dicts
}

type bpValue struct {
	kind bpKind
	str  string
	data []byte
	num  float64
	uint uint64
	arr  []*bpValue
	dict map[string]*bpValue
}

type bpReader struct {
	data       []byte
	objects    []bpObject
	top        uint64
	refSize    int
	offsetSize int
	// visits counts objects materialized since the root resolve call. It
	// bounds expansion through shared references.
	visits int
}

// parseBplist reads a binary property list ("bplist00") far enough to expose
// arrays, dictionaries, strings, data, UIDs, integers and reals. It is used
// only for the NSKeyedArchiver color blobs embedded in .terminal files.
func parseBplist(data []byte) (*bpReader, error) {
	if len(data) < 8+32 {
		return nil, fmt.Errorf("bplist: file is too short")
	}
	if string(data[:8]) != "bplist00" {
		return nil, fmt.Errorf("bplist: missing bplist00 header")
	}
	trailer := data[len(data)-32:]
	offsetSize := int(trailer[6])
	refSize := int(trailer[7])
	numObjects := binary.BigEndian.Uint64(trailer[8:16])
	top := binary.BigEndian.Uint64(trailer[16:24])
	tableOffset := binary.BigEndian.Uint64(trailer[24:32])

	if offsetSize < 1 || offsetSize > 8 {
		return nil, fmt.Errorf("bplist: invalid offset size %d", offsetSize)
	}
	if refSize < 1 || refSize > 8 {
		return nil, fmt.Errorf("bplist: invalid object reference size %d", refSize)
	}
	if numObjects == 0 || numObjects > maxBplistObjects {
		return nil, fmt.Errorf("bplist: invalid object count %d", numObjects)
	}
	if top >= numObjects {
		return nil, fmt.Errorf("bplist: top object %d is out of range", top)
	}
	tableBytes := numObjects * uint64(offsetSize)
	if tableOffset > uint64(len(data)) || tableBytes > uint64(len(data))-tableOffset || tableOffset+tableBytes > uint64(len(data)-32) {
		return nil, fmt.Errorf("bplist: object offset table is out of range")
	}

	r := &bpReader{
		data:       data,
		objects:    make([]bpObject, numObjects),
		top:        top,
		refSize:    refSize,
		offsetSize: offsetSize,
	}
	for i := uint64(0); i < numObjects; i++ {
		entry := tableOffset + i*uint64(offsetSize)
		offset, err := readBigEndianUint(data, int(entry), offsetSize)
		if err != nil {
			return nil, fmt.Errorf("bplist: object %d offset: %w", i, err)
		}
		if offset < 8 || offset >= uint64(len(data)-32) {
			return nil, fmt.Errorf("bplist: object %d offset %d is out of range", i, offset)
		}
		obj, err := r.parseObject(int(offset))
		if err != nil {
			return nil, fmt.Errorf("bplist: object %d: %w", i, err)
		}
		r.objects[i] = obj
	}
	return r, nil
}

func (r *bpReader) parseObject(pos int) (bpObject, error) {
	if pos < 0 || pos >= len(r.data) {
		return bpObject{}, fmt.Errorf("offset is out of range")
	}
	marker := r.data[pos]
	pos++
	typeNibble := marker >> 4
	info := marker & 0x0f

	switch typeNibble {
	case 0x0:
		switch marker {
		case 0x00:
			return bpObject{kind: bpNullKind}, nil
		case 0x08, 0x09:
			return bpObject{kind: bpBoolKind, uint: uint64(marker - 0x08)}, nil
		case 0x0f:
			return bpObject{kind: bpNullKind}, nil
		default:
			return bpObject{}, fmt.Errorf("unsupported simple object 0x%02x", marker)
		}
	case 0x1:
		if info > 3 {
			return bpObject{}, fmt.Errorf("unsupported integer size")
		}
		size := 1 << info
		v, err := readBigEndianUint(r.data, pos, size)
		if err != nil {
			return bpObject{}, err
		}
		return bpObject{kind: bpIntKind, uint: v, num: float64(v)}, nil
	case 0x2:
		switch info {
		case 2:
			v, err := readBigEndianUint(r.data, pos, 4)
			if err != nil {
				return bpObject{}, err
			}
			return bpObject{kind: bpRealKind, num: float64(math.Float32frombits(uint32(v)))}, nil
		case 3:
			v, err := readBigEndianUint(r.data, pos, 8)
			if err != nil {
				return bpObject{}, err
			}
			return bpObject{kind: bpRealKind, num: math.Float64frombits(v)}, nil
		default:
			return bpObject{}, fmt.Errorf("unsupported real size")
		}
	case 0x3:
		v, err := readBigEndianUint(r.data, pos, 8)
		if err != nil {
			return bpObject{}, err
		}
		return bpObject{kind: bpDateKind, num: math.Float64frombits(v)}, nil
	case 0x4, 0x5:
		count, err := readBpCount(r.data, &pos, info)
		if err != nil {
			return bpObject{}, err
		}
		payload, err := takeBytes(r.data, pos, count)
		if err != nil {
			return bpObject{}, err
		}
		if typeNibble == 0x4 {
			return bpObject{kind: bpDataKind, data: payload}, nil
		}
		return bpObject{kind: bpStringKind, str: string(payload)}, nil
	case 0x6:
		count, err := readBpCount(r.data, &pos, info)
		if err != nil {
			return bpObject{}, err
		}
		payload, err := takeBytes(r.data, pos, count*2)
		if err != nil {
			return bpObject{}, err
		}
		units := make([]uint16, count)
		for i := range units {
			units[i] = binary.BigEndian.Uint16(payload[i*2:])
		}
		return bpObject{kind: bpStringKind, str: string(utf16.Decode(units))}, nil
	case 0x8:
		size := int(info) + 1
		if size > 8 {
			return bpObject{}, fmt.Errorf("unsupported UID size")
		}
		v, err := readBigEndianUint(r.data, pos, size)
		if err != nil {
			return bpObject{}, err
		}
		return bpObject{kind: bpUIDKind, uint: v}, nil
	case 0xa, 0xc:
		count, err := readBpCount(r.data, &pos, info)
		if err != nil {
			return bpObject{}, err
		}
		refs, err := readBpRefs(r.data, &pos, count, r.refSize)
		if err != nil {
			return bpObject{}, err
		}
		kind := bpArrayKind
		if typeNibble == 0xc {
			kind = bpSetKind
		}
		return bpObject{kind: kind, refs: refs}, nil
	case 0xd:
		count, err := readBpCount(r.data, &pos, info)
		if err != nil {
			return bpObject{}, err
		}
		refs, err := readBpRefs(r.data, &pos, count*2, r.refSize)
		if err != nil {
			return bpObject{}, err
		}
		return bpObject{kind: bpDictKind, refs: refs}, nil
	default:
		return bpObject{}, fmt.Errorf("unsupported object type 0x%x", typeNibble)
	}
}

func readBpCount(data []byte, pos *int, info byte) (int, error) {
	count := int(info)
	if info != 0x0f {
		return count, nil
	}
	if *pos >= len(data) {
		return 0, fmt.Errorf("missing extended count")
	}
	marker := data[*pos]
	*pos++
	if marker>>4 != 0x1 {
		return 0, fmt.Errorf("invalid extended count marker 0x%02x", marker)
	}
	size := 1 << (marker & 0x0f)
	if size > 8 {
		return 0, fmt.Errorf("extended count is too large")
	}
	v, err := readBigEndianUint(data, *pos, size)
	if err != nil {
		return 0, err
	}
	*pos += size
	if v > uint64(len(data)) {
		return 0, fmt.Errorf("count %d exceeds the file size", v)
	}
	return int(v), nil
}

func readBpRefs(data []byte, pos *int, count, refSize int) ([]uint64, error) {
	if count < 0 || count > maxBplistObjects {
		return nil, fmt.Errorf("invalid reference count %d", count)
	}
	if refSize < 1 || refSize > 8 || *pos < 0 || *pos > len(data) || count > (len(data)-*pos)/refSize {
		return nil, fmt.Errorf("reference table is out of range")
	}
	refs := make([]uint64, count)
	for i := range refs {
		v, err := readBigEndianUint(data, *pos, refSize)
		if err != nil {
			return nil, err
		}
		refs[i] = v
		*pos += refSize
	}
	return refs, nil
}

func takeBytes(data []byte, pos, count int) ([]byte, error) {
	if count < 0 || pos < 0 || pos > len(data) || count > len(data)-pos {
		return nil, fmt.Errorf("object payload is out of range")
	}
	return data[pos : pos+count], nil
}

func readBigEndianUint(data []byte, pos, size int) (uint64, error) {
	if size < 1 || size > 8 {
		return 0, fmt.Errorf("invalid integer size %d", size)
	}
	if pos < 0 || pos > len(data) || size > len(data)-pos {
		return 0, fmt.Errorf("integer is out of range")
	}
	var v uint64
	for _, b := range data[pos : pos+size] {
		v = v<<8 | uint64(b)
	}
	return v, nil
}

// resolve materializes an object and its transitive references. UIDs stay
// symbolic because the color extractor only needs the $objects array.
//
// A binary plist may reference the same object many times, so the graph is a
// DAG rather than a tree. Revisiting shared children is cheap for real color
// archives but can expand exponentially for a crafted one, so the total number
// of materialized objects is bounded by maxBplistVisits. The depth cap alone is
// not enough: 2^40 visits fit within maxBplistDepth.
func (r *bpReader) resolve(index uint64, depth int) (*bpValue, error) {
	if depth == 0 {
		r.visits = 0
	}
	if depth > maxBplistDepth {
		return nil, fmt.Errorf("bplist nesting exceeds %d levels", maxBplistDepth)
	}
	if r.visits >= maxBplistVisits {
		return nil, fmt.Errorf("bplist object graph exceeds %d object visits", maxBplistVisits)
	}
	r.visits++
	if index >= uint64(len(r.objects)) {
		return nil, fmt.Errorf("object reference %d is out of range", index)
	}
	obj := &r.objects[index]
	switch obj.kind {
	case bpNullKind:
		return &bpValue{kind: bpNullKind}, nil
	case bpBoolKind:
		return &bpValue{kind: bpBoolKind, uint: obj.uint, num: float64(obj.uint)}, nil
	case bpIntKind:
		return &bpValue{kind: bpIntKind, uint: obj.uint, num: obj.num}, nil
	case bpRealKind:
		return &bpValue{kind: bpRealKind, num: obj.num}, nil
	case bpDateKind:
		return &bpValue{kind: bpDateKind, num: obj.num}, nil
	case bpDataKind:
		return &bpValue{kind: bpDataKind, data: obj.data}, nil
	case bpStringKind:
		return &bpValue{kind: bpStringKind, str: obj.str}, nil
	case bpUIDKind:
		return &bpValue{kind: bpUIDKind, uint: obj.uint}, nil
	case bpArrayKind, bpSetKind:
		value := &bpValue{kind: obj.kind, arr: make([]*bpValue, len(obj.refs))}
		for i, ref := range obj.refs {
			child, err := r.resolve(ref, depth+1)
			if err != nil {
				return nil, err
			}
			value.arr[i] = child
		}
		return value, nil
	case bpDictKind:
		value := &bpValue{kind: bpDictKind, dict: make(map[string]*bpValue, len(obj.refs)/2)}
		count := len(obj.refs) / 2
		// A bplist dictionary stores all key references followed by all value
		// references.
		for i := 0; i < count; i++ {
			key, err := r.resolve(obj.refs[i], depth+1)
			if err != nil {
				return nil, err
			}
			if key.kind != bpStringKind {
				return nil, fmt.Errorf("dictionary key is not a string")
			}
			child, err := r.resolve(obj.refs[count+i], depth+1)
			if err != nil {
				return nil, err
			}
			value.dict[key.str] = child
		}
		return value, nil
	default:
		return nil, fmt.Errorf("unsupported bplist object")
	}
}

// nsColorFromArchive extracts an NSColor's NSRGB components from an
// NSKeyedArchiver binary plist. NSRGB holds three space-separated components
// in the 0..1 range, usually followed by a NUL byte.
func nsColorFromArchive(data []byte) (string, error) {
	r, err := parseBplist(data)
	if err != nil {
		return "", err
	}
	root, err := r.resolve(r.top, 0)
	if err != nil {
		return "", err
	}
	if root.kind != bpDictKind {
		return "", fmt.Errorf("archive root is not a dictionary")
	}
	objects, ok := root.dict["$objects"]
	if !ok || objects.kind != bpArrayKind {
		return "", fmt.Errorf("archive has no $objects array")
	}
	if len(objects.arr) < 2 {
		return "", fmt.Errorf("archive $objects array is too short")
	}
	color := objects.arr[1]
	if color.kind != bpDictKind {
		return "", fmt.Errorf("archive $objects[1] is not a color dictionary")
	}
	rgb, ok := color.dict["NSRGB"]
	if !ok {
		return "", fmt.Errorf("archive color has no NSRGB value")
	}
	var raw string
	switch rgb.kind {
	case bpStringKind:
		raw = rgb.str
	case bpDataKind:
		raw = string(rgb.data)
	case bpNullKind, bpBoolKind, bpIntKind, bpRealKind, bpDateKind, bpUIDKind, bpArrayKind, bpSetKind, bpDictKind:
		return "", fmt.Errorf("archive NSRGB is not a string or data value")
	}
	raw = strings.TrimRight(raw, "\x00")
	parts := strings.Fields(raw)
	if len(parts) != 3 {
		return "", fmt.Errorf("archive NSRGB has %d components, want 3", len(parts))
	}
	var components [3]float64
	for i, part := range parts {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return "", fmt.Errorf("archive NSRGB component %q is not a number", part)
		}
		components[i] = v
	}
	return rgbHex(components[0], components[1], components[2], "NSRGB")
}
