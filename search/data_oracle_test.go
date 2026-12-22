package search

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

// Exhaustive rational arithmetic is independent of the sparse sliding window
// and fixed-width integer accumulator used by the implementation.
func FuzzDataWeightedWindows(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8}, uint8(3))
	f.Add([]byte{255, 0, 254, 1, 253, 2, 252, 3}, uint8(1))
	f.Fuzz(func(t *testing.T, raw []byte, window uint8) {
		if len(raw) > 48 {
			raw = raw[:48]
		}
		fragment := displayFragment(t, "zero one two three four five six seven eight nine eleven twelve")
		n := len(fragment.Spans)
		width := int(window)%16 + 1
		w := min(width, n)
		var positions []uint32
		var weights []float64
		maximum := map[uint32]float64{}
		table := []float64{0, math.SmallestNonzeroFloat64, 2 * math.SmallestNonzeroFloat64, 0.5, 1, 24, 168, math.MaxFloat64}
		for i, b := range raw {
			p := uint32(b) % uint32(n+3)
			v := table[(int(b)+i)%len(table)]
			positions = append(positions, p)
			weights = append(weights, v)
			if v > maximum[p] {
				maximum[p] = v
			}
		}
		best := new(big.Rat)
		start := 0
		for lo := 0; lo <= n-w; lo++ {
			total := new(big.Rat)
			for p, v := range maximum {
				if int(p) >= lo && int(p) < lo+w {
					total.Add(total, new(big.Rat).SetFloat64(v))
				}
			}
			if total.Cmp(best) > 0 {
				best.Set(total)
				start = lo
			}
		}
		x := MakeWeightedExcerpt(fragment, positions, weights, width)
		if int(x.First) != start || int(x.Last) != start+w {
			t.Fatalf("width%d p%v w%v got%d..%d want%d..%d", width, positions, weights, x.First, x.Last, start, start+w)
		}
		for i, r := range x.Bytes {
			if r.Start < 0 || r.End > len(x.Text) || r.Start >= r.End || i > 0 && x.Bytes[i-1].End > r.Start {
				t.Fatal("bad highlight", x)
			}
		}
	})
}
func TestDataColdRoutes(t *testing.T) {
	var docs []index.Document
	for i := range 800 {
		docs = append(docs, queryDocument(t, uint32(i*1000000), "red blue", "title", nil))
	}
	f := queryFixtureFor(t, docs, nil)
	out, err := f.e.Query(context.Background(), Request{Text: "red", Profile: "en", Page: &Page{Offset: 600, Limit: 1}})
	if err != nil {
		t.Fatal(err)
	}
	ref := out.Results[0].Reference()
	f.e.resetObjects()
	f.e.options.CacheBytes = -1
	f.f.requests = nil
	prow, pagePaths := lookupPageRow(t, f, 0, ref.DocID)
	want := map[string]bool{f.e.manifest.Profiles[0].Index.Path(): true, prow.Fragment().Path(): true}
	for _, p := range pagePaths {
		want[p] = true
	}
	step, err := driveData(t, f.e.BeginData(ref))
	if err != nil || step.Fragment == nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, n := range f.f.requests {
		got[n.Path] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cold data paths got%v want%v", got, want)
	}
	if len(got) >= len(f.generation.Objects) {
		t.Fatal("data scanned whole generation")
	}
}
func TestDataHeadingURLs(t *testing.T) {
	f := displayFragment(t, "a b c d e f g h")
	f.Anchors = []format.Anchor{{ID: "an id/界", Element: "h2", Text: "Heading", Start: 2, End: 3}, {ID: "zero", Element: "h3", Text: "Empty", Start: 2, End: 2}, {ID: "last", Element: "h2", Text: "Last", Start: 5, End: 6}}
	f.URL = "/words?query=yes#old"
	out := SubResults(f, []uint32{0, 2, 6}, 2)
	if len(out) != 2 || out[0].ID != "zero" || out[1].URL != "/words?query=yes#last" {
		t.Fatal("heading order or sections", out)
	}
	f.Anchors = f.Anchors[:1]
	out = SubResults(f, []uint32{2}, 2)
	if len(out) != 1 || out[0].URL != "/words?query=yes#an%20id/%E7%95%8C" {
		t.Fatal("anchor escaping", fmt.Sprint(out))
	}
}
