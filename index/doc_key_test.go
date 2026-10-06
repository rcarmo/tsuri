package index

import (
	"testing"
)

var docKeySink string

func TestDocKeyFormatting(t *testing.T) {
	for _, tc := range []struct {
		id   uint32
		want string
	}{{0, "0000000000"}, {9, "0000000009"}, {10, "0000000010"}, {999999999, "0999999999"}, {1000000000, "1000000000"}, {^uint32(0), "4294967295"}} {
		if got := DocKey(tc.id); got != tc.want {
			t.Fatalf("%d: %q want %q", tc.id, got, tc.want)
		}
	}
	id := ^uint32(0)
	allocs := testing.AllocsPerRun(20, func() {
		docKeySink = DocKey(id)
		id--
	})
	if allocs > 1 {
		t.Fatalf("DocKey %.0f allocations, want at most one owned string", allocs)
	}
}
