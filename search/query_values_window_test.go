package search

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestQueryValuesWindowSparseRows(t *testing.T) {
	q := &format.QueryValues{Profile: "en", Docs: []uint32{0, 7, ^uint32(0) - 7}, URLs: []string{"/zero", "/seven", "/max"}, WordCounts: []uint32{1, 2, 3}}
	d := format.Descriptor{Kind: format.KindQueryValues}
	w := newQueryValuesWindow(q, d)
	for i, id := range []uint32{0, 7, ^uint32(0)} {
		v, err := w.value(id)
		if err != nil || v.DocID != id || v.URL != q.URLs[i] || v.WordCount != q.WordCounts[i] || v.Language != "en" {
			t.Fatalf("row %d: %+v %v", i, v, err)
		}
	}
	w = newQueryValuesWindow(q, d)
	if _, err := w.value(1); CodeOf(err) != CodeInconsistent {
		t.Fatalf("gap: %v", err)
	}
	if _, err := w.value(7); err != nil {
		t.Fatal(err)
	}
	if _, err := w.value(0); CodeOf(err) != CodeInconsistent {
		t.Fatalf("backward: %v", err)
	}
}

func TestQueryWindowCacheModes(t *testing.T) {
	for _, limit := range []int64{-1, 1, 0} {
		t.Run(strconv.FormatInt(limit, 10), func(t *testing.T) {
			f := &MapFetcher{Files: fieldGeneration(t)}
			e, err := Open(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			e.opt.CacheBytes = limit
			c := newQueryCursor(e, Request{Text: "salmon", Profile: "en"}, false)
			got, err := c.run(context.Background())
			if err != nil || len(got.Results) != 2 || c.valuesWindow != nil {
				t.Fatalf("query: %+v %v retained=%v", got, err, c.valuesWindow != nil)
			}
			for _, r := range got.Results {
				position := uint32(0)
				if r.DocID == 1 {
					position = 1
				}
				if !reflect.DeepEqual(r.Positions, []uint32{position}) || !reflect.DeepEqual(r.Weights, []float64{24}) {
					t.Fatal(r)
				}
			}
		})
	}
}
