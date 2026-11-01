package state

import (
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func TestCloneOwnsEveryMutableComponent(t *testing.T) {
	fixture := func() *State {
		s := New("clone", Options{})
		s.Head = []byte("head")
		s.Docs[1] = &Doc{ID: 1, Extraction: analysis.Extraction{Tokens: []analysis.Token{{Text: "heron"}}, Anchors: []analysis.Anchor{{ID: "anchor"}}, Fields: &analysis.Fields{Meta: map[string]string{"description": "heron"}, Filters: map[string][]string{"tag": {"bird"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: "number", Value: "1"}}}}, Analysis: analysis.Analysis{Terms: []analysis.Term{{Key: "heron"}}}}
		s.Bounds["en"] = []string{""}
		s.Postings["en"] = map[string]format.DirEntry{"": {Low: "heron"}}
		s.QueryValues = map[string]map[uint32]format.DirEntry{"en": {0: {Low: "0"}}}
		s.FieldTrees = &FieldTrees{Documents: map[uint32]FieldDocumentAnalysis{1: {Fields: []FieldAnalysis{{Name: "body", Analysis: analysis.Analysis{Terms: []analysis.Term{{Key: "heron"}}}}}}}, HotBlocks: map[string]map[string]map[string][]FieldPostingBlock{"en": {"body": {"heron": {{Stored: []byte("encoded"), Leaf: &format.PostingsLeaf{Terms: []format.TermPostings{{Surfaces: []string{"heron"}, Docs: []format.DocPosting{{Runs: []format.Run{{Positions: []uint32{0}}}}}}}}}}}}}, LexicalLeaves: map[string]map[string][]FieldLexicalLeaf{"en": {"body": {{Stored: []byte("leaf")}}}}}
		s.Inventory["object"] = 7
		s.IDs["source"] = 1
		s.FieldTrees.Metadata = []string{"description"}
		s.FieldTrees.Roots = map[string][]format.FieldRoot{"en": {{Name: "body", Documents: 1}}}
		s.FieldTrees.Objects = map[string]uint32{"object": 7}
		s.FieldTrees.ProfileObjects = map[string]map[string]uint32{"en": {"object": 7}}
		s.FieldTrees.FieldObjects = map[string]map[string]map[string]uint32{"en": {"body": {"object": 7}}}
		s.FieldTrees.StatsBuckets = map[string]map[string]map[uint32]format.DirEntry{"en": {"body": {0: {Low: "0"}}}}
		return s
	}
	s, original := fixture(), fixture()
	c := s.Clone()
	if !reflect.DeepEqual(c, original) {
		t.Fatal("clone values differ")
	}
	c.Head[0] = 'x'
	c.Docs[1].Extraction.Tokens[0].Text = "changed"
	c.Docs[1].Extraction.Anchors[0].ID = "changed"
	c.Docs[1].Extraction.Fields.Meta["description"] = "changed"
	c.Docs[1].Extraction.Fields.Filters["tag"][0] = "changed"
	c.Docs[1].Extraction.Fields.Sorts["rank"] = analysis.SortValue{Value: "changed"}
	c.Docs[1].Analysis.Terms[0].Key = "changed"
	c.Bounds["en"][0] = "changed"
	c.Postings["en"][""] = format.DirEntry{Low: "changed"}
	c.QueryValues["en"][0] = format.DirEntry{Low: "changed"}
	record := c.FieldTrees.Documents[1]
	record.Fields[0].Analysis.Terms[0].Key = "changed"
	block := c.FieldTrees.HotBlocks["en"]["body"]["heron"][0]
	block.Stored[0] = 'x'
	block.Leaf.Terms[0].Surfaces[0] = "changed"
	block.Leaf.Terms[0].Docs[0].Runs[0].Positions[0] = 99
	c.FieldTrees.LexicalLeaves["en"]["body"][0].Stored[0] = 'x'
	c.Inventory["object"] = 99
	c.IDs["source"] = 99
	c.FieldTrees.Metadata[0] = "changed"
	c.FieldTrees.Roots["en"][0].Documents = 99
	c.FieldTrees.Objects["object"] = 99
	c.FieldTrees.ProfileObjects["en"]["object"] = 99
	c.FieldTrees.FieldObjects["en"]["body"]["object"] = 99
	c.FieldTrees.StatsBuckets["en"]["body"][0] = format.DirEntry{Low: "changed"}
	if reflect.DeepEqual(c, original) {
		t.Fatal("clone mutation did not change fixture")
	}
	if !reflect.DeepEqual(s, original) {
		t.Fatalf("mutable storage aliases: parent %+v; independent original %+v", s, original)
	}
}

func TestCloneBulkTypesContainOnlyValues(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[analysis.Term](), reflect.TypeFor[analysis.Token](), reflect.TypeFor[analysis.Anchor]()} {
		for i := 0; i < typ.NumField(); i++ {
			kind := typ.Field(i).Type.Kind()
			if kind != reflect.String && kind != reflect.Bool && kind != reflect.Uint8 && kind != reflect.Uint32 {
				t.Fatalf("bulk clone type %s gained mutable or unreviewed field %s", typ, typ.Field(i).Name)
			}
		}
	}
}

func TestCloneScalarSliceCost(t *testing.T) {
	s := New("scalar-clone", Options{})
	d := &Doc{ID: 1}
	for i := 0; i < 300; i++ {
		d.Analysis.Terms = append(d.Analysis.Terms, analysis.Term{Key: "heron", Surface: "heron", Position: uint32(i)})
		d.Extraction.Tokens = append(d.Extraction.Tokens, analysis.Token{Text: "heron", Position: uint32(i)})
		d.Extraction.Anchors = append(d.Extraction.Anchors, analysis.Anchor{ID: "heron"})
	}
	s.Docs[1] = d
	allocs := testing.AllocsPerRun(10, func() { _ = s.Clone() })
	if allocs > 100 {
		t.Fatalf("A-SC029-059 scalar clone allocations%g;want<=100", allocs)
	}
	c := s.Clone()
	c.Docs[1].Analysis.Terms[0].Key = "changed"
	c.Docs[1].Extraction.Tokens[0].Text = "changed"
	c.Docs[1].Extraction.Anchors[0].ID = "changed"
	if d.Analysis.Terms[0].Key != "heron" || d.Extraction.Tokens[0].Text != "heron" || d.Extraction.Anchors[0].ID != "heron" {
		t.Fatal("scalar slices alias parent")
	}
}

func TestCloneMatchesPersistenceValues(t *testing.T) {
	s := candidate(1, "a")
	encoded, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	clone := s.Clone()
	encodedClone, err := Marshal(clone)
	if err != nil {
		t.Fatal(err)
	}
	decodedClone, err := decode(encodedClone)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(persisted, decodedClone) {
		t.Fatal("clone changes persistence values")
	}
	var nilState *State
	if nilState.Clone() != nil {
		t.Fatal("nil clone")
	}
}
