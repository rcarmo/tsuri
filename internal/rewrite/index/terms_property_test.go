package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

type occurrence struct {
	key, surface  string
	doc, position uint32
	weight, flags uint8
}

func checkTermOracle(t testing.TB, documents []FieldDocument, result tree.Result) {
	t.Helper()
	expected := make(map[occurrence]bool)
	words := make(map[uint32]uint32)
	frequencies := make(map[string]map[uint32]bool)
	for _, doc := range documents {
		words[doc.ID] = doc.Analysis.WordCount
		for _, term := range doc.Analysis.Terms {
			// Independent literal wire flags; do not use the assembler's conversion.
			origin := map[string]uint8{"body": 0, "heading": 1, "attribute": 2}[term.Origin]
			kind := map[string]uint8{"word": 0, "compound": 4, "emoji": 8}[term.Kind]
			flags := origin | kind
			if term.Variant {
				flags |= 16
			}
			expected[occurrence{term.Key, term.Surface, doc.ID, term.Position, term.Weight, flags}] = true
			if frequencies[term.Key] == nil {
				frequencies[term.Key] = make(map[uint32]bool)
			}
			frequencies[term.Key][doc.ID] = true
		}
	}
	actual := make(map[occurrence]bool)
	terms := readTerms(t, result)
	if len(terms) != len(frequencies) {
		t.Fatal("wrong retrieval-key count")
	}
	for _, term := range terms {
		if term.DF != uint32(len(frequencies[term.Key])) {
			t.Fatal("wrong document frequency")
		}
		rows := term.Body.Postings
		absolute := term.Body.Chunked
		if absolute {
			surfaces := uint32(len(term.Surfaces))
			collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: term.Key, SurfaceCount: &surfaces}}
			if err := tree.Verify(context.Background(), fetchObjects(result), collection, term.Body.Root); err != nil {
				t.Fatal(err)
			}
			if err := tree.Walk(context.Background(), fetchObjects(result), collection, term.Body.Root, nil, func(item tree.Item) (bool, error) {
				value, err := collection.Value(item)
				if err == nil {
					rows = append(rows, value.(format.Posting))
				}
				return true, err
			}); err != nil {
				t.Fatal(err)
			}
		}
		var doc uint32
		for _, row := range rows {
			if absolute {
				doc = row.DocDelta
			} else {
				doc += row.DocDelta
			}
			if row.WordCount != words[doc] {
				t.Fatal("posting lost field word count")
			}
			for _, run := range row.Runs {
				if int(run.Surface) >= len(term.Surfaces) {
					t.Fatal("surface outside dictionary")
				}
				var position uint32
				for _, delta := range run.Positions {
					position += delta
					key := occurrence{term.Key, term.Surfaces[run.Surface], doc, position, run.Weight, run.Flags}
					if actual[key] {
						t.Fatal("duplicate emitted occurrence")
					}
					actual[key] = true
				}
			}
		}
	}
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("occurrence oracle differs: expected %d, actual %d", len(expected), len(actual))
	}
}

func FuzzBuildTerms(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 128, 255})
	f.Add([]byte("same retrieval keys, multiple surfaces and runs"))
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 512 {
			t.Skip()
		}
		docs := make([]FieldDocument, 16)
		for i := range docs {
			docs[i] = FieldDocument{ID: uint32(i * 257), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 32}}
		}
		for i, b := range input {
			index := i % len(docs)
			term := analysis.Term{Key: fmt.Sprintf("w:%d", b%5), Surface: fmt.Sprintf("s:%d", b%3), Position: uint32(i / len(docs)), Weight: 24 * (b%3 + 1), Origin: []string{"body", "heading", "attribute"}[b%3], Kind: []string{analysis.KindWord, analysis.KindCompound, analysis.KindEmoji}[(b/3)%3], Variant: b&128 != 0}
			docs[index].Analysis.Terms = append(docs[index].Analysis.Terms, term)
		}
		result, err := BuildTerms(context.Background(), "en", "body", docs)
		if err != nil {
			t.Fatal(err)
		}
		checkTermOracle(t, docs, result)
		slices.Reverse(docs)
		for i := range docs {
			slices.Reverse(docs[i].Analysis.Terms)
		}
		again, err := BuildTerms(context.Background(), "en", "body", docs)
		if err != nil || !reflect.DeepEqual(result, again) {
			t.Fatal("permutation changed field bytes", err)
		}
	})
}
