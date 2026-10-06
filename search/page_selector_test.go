package search

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestPageSelectorMatchesFullOrder(t *testing.T) {
	e := &Engine{manifest: &format.Manifest{Sorts: map[string]string{"date": format.SortNumber, "name": format.SortString}}}
	rng := rand.New(rand.NewSource(42))
	for _, s := range []*Sort{nil, {Field: "date"}, {Field: "date", Descending: true}, {Field: "name"}, {Field: "name", Descending: true}} {
		for _, offset := range []int{0, 7, 99, 150} {
			source := make([]Result, 100)
			for i := range source {
				r := Result{DocID: uint32(i), Score: float64(rng.Intn(5))}
				if s != nil && i%5 != 0 {
					typ := uint8(format.SortTypeString)
					value := fmt.Sprintf("v%d", rng.Intn(9))
					if s.Field == "date" {
						typ = format.SortTypeNumber
						value = fmt.Sprintf("%d", 1700000000+rng.Intn(10))
					}
					r.sorts = []format.SortField{{Field: s.Field, Type: typ, Value: value}}
				}
				source[i] = r
			}
			want := append([]Result(nil), source...)
			if err := e.order(want, s); err != nil {
				t.Fatal(err)
			}
			p := &Page{Offset: offset, Limit: 11}
			h := newPageSelector(p, s, e.manifest.Sorts, len(source))
			rng.Shuffle(len(source), func(i, j int) { source[i], source[j] = source[j], source[i] })
			for _, r := range source {
				h.offer(r)
				if len(h.items) > h.bound || cap(h.items) > h.bound {
					t.Fatal("selector exceeded bound")
				}
			}
			if err := e.order(h.items, s); err != nil {
				t.Fatal(err)
			}
			start := offset
			if start > len(want) {
				start = len(want)
			}
			end := start + 11
			if end > len(want) {
				end = len(want)
			}
			got := h.items[start:]
			if !reflect.DeepEqual(got, want[start:end]) {
				t.Fatalf("sort %+v offset %d mismatch", s, offset)
			}
		}
	}
}
