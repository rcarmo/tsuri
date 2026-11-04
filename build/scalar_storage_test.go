package build

import (
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestNormaliseScalarStorage(t *testing.T) {
	d := Document{SourceKey: "a", URL: "/a", Title: "scalar", Extraction: analysis.Extraction{Language: "en"}}
	for i := 0; i < 300; i++ {
		d.Extraction.Tokens = append(d.Extraction.Tokens, analysis.Token{Text: fmt.Sprintf("word%d", i), Position: uint32(i), Weight: 24, Origin: "body"})
		d.Extraction.Anchors = append(d.Extraction.Anchors, analysis.Anchor{ID: fmt.Sprintf("h%d", i)})
	}
	input := ChangeSet{Changes: []Change{{Upsert: &d}}}
	var got ChangeSet
	allocs := testing.AllocsPerRun(30, func() {
		var err error
		got, err = Normalise(input)
		if err != nil {
			panic(err)
		}
	})
	if allocs > 100 {
		t.Fatalf("A-SC029-059 normalisation allocations%g;want<=100", allocs)
	}
	if !reflect.DeepEqual(input, got) {
		t.Fatal("A-SC029-059 normalisation changed scalar values")
	}
	peer, err := Normalise(input)
	if err != nil {
		t.Fatal(err)
	}
	got.Changes[0].Upsert.Extraction.Tokens[0].Text = "changed"
	got.Changes[0].Upsert.Extraction.Anchors[0].ID = "changed"
	got.Changes[0].Upsert.Title = "changed"
	got.Changes[0].Remove = "changed"
	if d.Title != "scalar" || d.Extraction.Tokens[0].Text != "word0" || d.Extraction.Anchors[0].ID != "h0" || !reflect.DeepEqual(input, peer) {
		t.Fatal("A-SC029-059 normalised slices alias input/peer")
	}
	t.Logf("scalar normalisation %g allocations", allocs)
}
