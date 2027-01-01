package index

import (
	"testing"

	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/format"
)

func TestFragmentRoundTripWithDuplicateHTMLIDs(t *testing.T) {
	e, err := analysis.ExtractHTML("doc", []byte(`<html lang="en"><body><h2 id="section">First heading</h2><div id="section">Duplicate</div><h2 id="section">Another heading</h2></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := AnalyseDocument(t.Context(), "en", nil, Document{ID: 1, URL: "/doc", Extraction: e})
	if err != nil {
		t.Fatal(err)
	}
	obj := doc.Fragment
	decoded, err := format.DecodeRecord(obj.Stored, obj.Descriptor, format.Context{})
	if err != nil {
		t.Fatal(err)
	}
	anchors := decoded.(*format.Fragment).Anchors
	want := format.Anchor{ID: "section", Element: "h2", Text: "First heading", Start: 0, End: 2}
	if len(anchors) != 1 || anchors[0] != want {
		t.Fatalf("anchors = %+v, want %+v", anchors, want)
	}
}
