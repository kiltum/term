package protocol

import "testing"

// TestDecodeSetPaneSizeBounds pins the geometry guard: a zero or oversized
// grid must not decode, or one client could poison the shared minimum.
func TestDecodeSetPaneSizeBounds(t *testing.T) {
	cases := []struct {
		name string
		cols uint16
		rows uint16
		ok   bool
	}{
		{"valid", 80, 24, true},
		{"min", 1, 1, true},
		{"max", MaxGridCols, MaxGridRows, true},
		{"zero cols", 0, 24, false},
		{"zero rows", 80, 0, false},
		{"zero both", 0, 0, false},
		{"large cols", MaxGridCols + 1, 24, false},
		{"large rows", 80, MaxGridRows + 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := (&SetPaneSize{
				PaneID: 7, Cols: tc.cols, Rows: tc.rows,
				CellPx: CellSize{W: 8, H: 16},
			}).Encode()
			if err != nil {
				t.Fatal(err)
			}
			got, err := DecodeSetPaneSize(payload)
			if tc.ok && err != nil {
				t.Fatalf("valid size %dx%d rejected: %v", tc.cols, tc.rows, err)
			}
			if !tc.ok {
				if err == nil {
					t.Fatalf("size %dx%d decoded as %+v", tc.cols, tc.rows, got)
				}
				return
			}
			if got.Cols != tc.cols || got.Rows != tc.rows {
				t.Fatalf("decoded %dx%d, want %dx%d", got.Cols, got.Rows, tc.cols, tc.rows)
			}
		})
	}
}
