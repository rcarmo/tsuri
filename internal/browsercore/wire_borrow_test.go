package browsercore

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestBorrowedQueryWireEncoding(t *testing.T) {
	for _, count := range []int{0, 1, 1000} {
		resp := queryFixture(count)
		owned, err := json.Marshal(Query(resp))
		if err != nil {
			t.Fatal(err)
		}
		borrowed, err := json.Marshal(queryBorrowed(resp))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(owned, borrowed) {
			t.Fatalf("%d hits: borrowed wire differs", count)
		}
	}
}

func BenchmarkBorrowedQueryWireJSON(b *testing.B) {
	resp := queryFixture(10000)
	for _, borrow := range []bool{false, true} {
		name := "owned"
		if borrow {
			name = "borrowed"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := json.Marshal(queryWire(resp, borrow)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestBorrowedQueryWireAllocationCeiling(t *testing.T) {
	resp := queryFixture(1000)
	n := testing.AllocsPerRun(20, func() { wireSink = queryBorrowed(resp) })
	// Hit array, empty facets and boxed response; no occurrence copies.
	if n > 3 {
		t.Fatalf("borrowed query wire allocations = %.0f, want <= 3", n)
	}
}
