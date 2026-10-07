package search

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestFieldDisplaySkipsTermAnalysis(t *testing.T) {
	var text strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&text, "word%d ", i)
	}
	f := &format.Fragment{Meta: []format.MetaField{{Key: "title", Value: text.String()}}}
	locations := []FieldLocation{{Field: "title", WordCount: 300, Positions: []uint32{0}, Weights: []float64{48}}}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			displays, err := FieldDisplays(f, locations, "en")
			if err != nil || len(displays["title"].Spans) != 300 {
				b.Fatal(err)
			}
		}
	})
	t.Logf("field display bytes=%d allocs=%d ns=%d", result.AllocedBytesPerOp(), result.AllocsPerOp(), result.NsPerOp())
	if result.AllocsPerOp() > 500 {
		t.Fatalf("A-SC029-065 field display allocations%d;want<=500", result.AllocsPerOp())
	}
}

func TestFieldDisplayLazyLocalCoordinates(t *testing.T) {
	e, _ := fieldQueryFixture(t)
	response, err := e.Query(context.Background(), Request{Text: `"heron marsh"`, Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	var result Result
	for _, r := range response.Results {
		if r.DocID == 2 {
			result = r
		}
	}
	resolved, f, err := e.Data(context.Background(), result.Reference())
	if err != nil {
		t.Fatal(err)
	}
	displays, err := FieldDisplays(f, resolved.Locations, "en")
	if err != nil || len(displays) != 1 || displays["title"] == nil {
		t.Fatalf("A-SC029-027 display: %+v %v", displays, err)
	}
	title := displays["title"]
	if title.Text != "heron marsh" || len(title.Spans) != 2 || title.Spans[0] != (format.Span{Start: 0, End: 5}) || title.Spans[1] != (format.Span{Start: 6, End: 11}) {
		t.Fatalf("local title spans: %+v", title)
	}
	title.Spans[0].End = 1
	if f.Spans[0].End == 1 {
		t.Fatal("field spans alias body")
	}
	metadata := &format.Fragment{DocID: 7, Title: "fallback", Meta: []format.MetaField{{Key: "title", Value: "Meta heron"}, {Key: "description", Value: "heron <tag>"}}}
	locs := []FieldLocation{{Field: "meta:description", WordCount: 2, Positions: []uint32{0}, Weights: []float64{24}}, {Field: "title", WordCount: 2, Positions: []uint32{1}, Weights: []float64{48}}}
	got, err := FieldDisplays(metadata, locs, "en")
	if err != nil || got["title"].Text != "Meta heron" || got["meta:description"].Text != "heron <tag>" {
		t.Fatalf("metadata precedence/literal: %+v %v", got, err)
	}
	locs[1].WordCount = 99
	if got, err := FieldDisplays(metadata, locs, "en"); err == nil || got != nil {
		t.Fatal("A-SC029-028 partial wrong-length display")
	}
	if got, err := FieldDisplays(metadata, []FieldLocation{{Field: "meta:missing", WordCount: 1, Positions: []uint32{0}, Weights: []float64{24}}}, "en"); err == nil || got != nil {
		t.Fatal("missing metadata accepted")
	}
}
