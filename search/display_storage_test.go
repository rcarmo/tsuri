package search

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rcarmo/tsuri/format"
)

func TestFieldDisplaySkipsTermAnalysis(t *testing.T) {
	text := strings.Repeat("wren ", 299) + "wren"
	result := Result{Locations: []FieldLocation{{Field: "title", WordCount: 300, Positions: []uint32{0, 299}, Weights: []float64{48, 48}}}}
	fragment := &format.Fragment{URL: "/a", Title: text}
	var displays []FieldDisplay
	measured := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			var err error
			displays, err = FieldDisplays(fragment, result.Locations, "en")
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	if len(displays) != 1 || displays[0].Field != "title" || displays[0].Text != text || len(displays[0].Spans) != 300 {
		t.Fatalf("A-SC029-065 missing title display: %+v", displays)
	}
	for i, span := range displays[0].Spans {
		if span.Start != uint32(5*i) || span.End != uint32(5*i+4) {
			t.Fatalf("A-SC029-065 token%d: %+v", i, span)
		}
	}
	if measured.AllocsPerOp() > 500 {
		t.Fatalf("A-SC029-065 display allocations%d;want<=500", measured.AllocsPerOp())
	}
	t.Logf("display %d allocations/%d bytes", measured.AllocsPerOp(), measured.AllocedBytesPerOp())
	displays[0].Spans[0].Start = 1
	again, err := FieldDisplays(fragment, result.Locations, "en")
	if err != nil || again[0].Spans[0].Start != 0 {
		t.Fatal("A-SC029-065 displays alias peer")
	}
}

func TestFieldDisplayReviewedVectors(t *testing.T) {
	f := &format.Fragment{URL: "/a", Title: "café 東京 <b> 🦀", Meta: []format.Meta{{Key: "description", Value: "heron marsh"}}}
	// Literal markup remains text; coordinates are bytes, not UTF-16 offsets.
	r := Result{Locations: []FieldLocation{{Field: "meta:description", WordCount: 2, Positions: []uint32{1}, Weights: []float64{24}}, {Field: "title", WordCount: 5, Positions: []uint32{0, 1, 2, 3, 4}, Weights: []float64{48, 48, 48, 48, 48}}}}
	got, err := FieldDisplays(f, r.Locations, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "heron marsh" || got[1].Text != f.Title {
		t.Fatalf("A-SC029-065 displays%+v", got)
	}
	for i, want := range []struct{ start, length uint32 }{{0, 5}, {6, 3}, {9, 3}, {13, 3}, {17, 4}} {
		span := got[1].Spans[i]
		if span.Start != want.start || span.End != want.start+want.length {
			t.Fatalf("A-SC029-065 Unicode span%d:%+v", i, span)
		}
	}
	if got[0].Spans[1].Start != 6 || got[0].Spans[1].End != 11 {
		t.Fatal("A-SC029-065 metadata coordinates")
	}
	for _, fault := range []string{"length", "missing", "position", "order", "weight", "utf8"} {
		t.Run(fault, func(t *testing.T) {
			bad := r
			bad.Locations = append([]FieldLocation(nil), r.Locations...)
			frag := *f
			switch fault {
			case "length":
				bad.Locations[1].WordCount++
			case "missing":
				frag.Meta = nil
			case "position":
				bad.Locations[1].Positions = []uint32{5}
				bad.Locations[1].Weights = []float64{48}
			case "order":
				bad.Locations[1].Field = "body"
			case "weight":
				bad.Locations[1].Weights = nil
			case "utf8":
				frag.Title = "\xff"
			}
			out, err := FieldDisplays(&frag, bad.Locations, "en")
			if err == nil || out != nil {
				t.Fatalf("A-SC029-065 accepted%s or partial display: %+v %v", fault, out, err)
			}
		})
	}
	body := &format.Fragment{URL: "/a", Text: "heron", Spans: []format.Span{{Start: 0, End: 5}}}
	out, err := FieldDisplays(body, []FieldLocation{{Field: "body", WordCount: 1, Positions: []uint32{0}, Weights: []float64{24}}}, "en")
	if err != nil {
		t.Fatal(err)
	}
	before := append(format.SpanList(nil), body.Spans...)
	out[0].Spans[0].Start++
	if !reflect.DeepEqual(before, body.Spans) {
		t.Fatal("A-SC029-065 body aliases fragment")
	}
}
