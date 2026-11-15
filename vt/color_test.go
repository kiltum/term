package vt

import "testing"

func TestX11HashColorSpecs(t *testing.T) {
	cases := []struct {
		spec string
		want Color
	}{
		{"#fff", RGBColor(0xf0, 0xf0, 0xf0)},
		{"#888", RGBColor(0x80, 0x80, 0x80)},
		{"#f0f0f0", RGBColor(0xf0, 0xf0, 0xf0)},
		{"#f00f00f00", RGBColor(0xf0, 0xf0, 0xf0)},
		{"#f000f000f000", RGBColor(0xf0, 0xf0, 0xf0)},
		{"#aabbcc", RGBColor(0xaa, 0xbb, 0xcc)},
	}
	for _, tc := range cases {
		got, ok := ParseColor(tc.spec)
		if !ok || got != tc.want {
			t.Errorf("ParseColor(%q) = %+v, %t; want %+v", tc.spec, got, ok, tc.want)
		}
	}
}
