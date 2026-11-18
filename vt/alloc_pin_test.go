package vt

import "testing"

// TestCombiningMarkNoAlloc pins the no-allocation-per-cell invariant for
// combining marks: rebuilding an interned cluster (base + mark, the common
// case in diacritic scripts) must not allocate. A genuinely new cluster
// still pays one allocation for its interned copy, which is the storage, not
// the build path.
func TestCombiningMarkNoAlloc(t *testing.T) {
	s := New(200, 50)
	marked := []byte("é") // e + combining acute
	s.Write(marked)        // warm the intern table
	allocs := testing.AllocsPerRun(100, func() {
		s.Write(marked)
	})
	if allocs != 0 {
		t.Fatalf("allocs per marked cell = %v, want 0", allocs)
	}
}
