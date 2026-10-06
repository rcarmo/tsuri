package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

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
