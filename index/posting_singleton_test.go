package index

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func TestPostingSingletonOwnership(t *testing.T) {
	docs := []FieldDocument{}
	for _, id := range []uint32{20, 3, 9} {
		docs = append(docs, FieldDocument{ID: id, Analysis: analysis.Analysis{Version: format.Analyser, Profile: "en", WordCount: 5, Terms: []analysis.Term{{Key: "heron", Surface: "herons", Position: 2, Weight: 48, Origin: "heading", Kind: analysis.KindWord, Variant: true}}}})
	}
	a, err := postingAssemblyStorage(context.Background(), docs)
	if err != nil {
		t.Fatal(err)
	}
	b, err := postingAssemblyStorage(context.Background(), docs)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range a[0].Body.Postings {
		if p.WordCount != 5 || len(p.Runs) != 1 || p.Runs[0].Flags != format.OriginHeading|format.KindWord|format.FlagVariant || p.Runs[0].Weight != 48 || !reflect.DeepEqual(p.Runs[0].Positions, []uint32{2}) {
			t.Fatalf("A-SC029-054 singleton content%+v", p)
		}
	}
	a[0].Body.Postings[0].Runs[0].Positions[0] = 4
	a[0].Body.Postings[0].Runs[0].Weight = 1
	a[0].Body.Postings[0].Surfaces[0] = "changed"
	for i := 1; i < 3; i++ {
		p := a[0].Body.Postings[i]
		if p.Runs[0].Positions[0] != 2 || p.Runs[0].Weight != 48 || p.Surfaces[0] != "herons" {
			t.Fatal("A-SC029-054 sibling posting aliases")
		}
	}
	if b[0].Body.Postings[0].Runs[0].Positions[0] != 2 || b[0].Body.Postings[0].Surfaces[0] != "herons" || docs[0].Analysis.Terms[0].Surface != "herons" {
		t.Fatal("A-SC029-054 posting aliases input or other assembly")
	}
	p := a[0].Body.Postings[1]
	p.Runs = append(p.Runs, format.Run{})
	p.Surfaces = append(p.Surfaces, "extra")
	p.Runs[0].Positions = append(p.Runs[0].Positions, 1)
	if len(a[0].Body.Postings[2].Runs) != 1 || a[0].Body.Postings[2].Surfaces[0] != "herons" || a[0].Body.Postings[2].Runs[0].Positions[0] != 2 {
		t.Fatal("A-SC029-054 appended posting crosses capacity boundary")
	}
}
