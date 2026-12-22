package index

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestInlinePostingProbeBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	documents := largeTerms(100)
	for i := range documents {
		documents[i].Analysis.Terms[0].Surface = strings.Repeat("x", 5000)
	}
	full, err := BuildTerms(context.Background(), "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	term := readTerms(t, full)[0]
	if !term.Body.Chunked || len(term.Body.Root.Entries) < 2 {
		t.Fatal("probe fixture needs multiple posting leaves")
	}
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: term.Key}}
	reads := 0
	fetch := fetchObjects(full)
	counting := func(ctx context.Context, descriptor format.Descriptor) ([]byte, error) {
		if descriptor.Kind == format.KindPostingChunk {
			reads++
			if reads > 1 {
				t.Fatal("probe read after exceeding inline budget")
			}
		}
		return fetch(ctx, descriptor)
	}
	rows, fits, err := inlinePostings(context.Background(), counting, collection, term.Body.Root, term.DF)
	if err != nil || fits || len(rows) != 0 || reads != 1 {
		t.Fatalf("probe rows=%d fits=%v reads=%d error=%v", len(rows), fits, reads, err)
	}
	if _, fits, err := inlinePostings(context.Background(), func(context.Context, format.Descriptor) ([]byte, error) {
		t.Fatal("count-proven oversized body read a chunk")
		return nil, nil
	}, collection, term.Body.Root, 10000); err != nil || fits {
		t.Fatalf("count probe fits=%v error=%v", fits, err)
	}
}

func FuzzEditTerms(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{63, 255, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add([]byte{5, 0, 23, 24, 255, 0, 128})
	f.Add([]byte{40, 2, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		if len(data) > 24 {
			data = data[:24]
		}
		ctx := context.Background()
		count := 1 + int(data[0]%64)
		base := uint32(data[1]) * 1000000
		if data[1] == 255 {
			base = math.MaxUint32 - 65536
		}
		makeAnalysis := func(value byte) analysis.Analysis {
			surface := []string{"common", "café", "mão", strings.Repeat("long", 40)}[int(value)%4]
			return analysis.Analysis{Version: format.Analyser, Profile: "en", WordCount: 4, Terms: []analysis.Term{
				{Key: "w:common", Surface: surface, Position: 0, Weight: 24, Origin: "body", Kind: analysis.KindWord},
				{Key: "w:common", Surface: "aaa", Position: 3, Weight: 72, Origin: "heading", Kind: analysis.KindWord},
				{Key: fmt.Sprintf("w:extra-%d", value%3), Surface: surface, Position: 2, Weight: 24, Origin: "body", Kind: analysis.KindWord},
			}}
		}
		documents := make([]FieldDocument, 0, count)
		final := map[uint32]FieldDocument{}
		for i := range count {
			doc := FieldDocument{ID: base + uint32(i)*257, Analysis: makeAnalysis(data[0] + byte(i))}
			documents = append(documents, doc)
			final[doc.ID] = doc
		}
		before, err := BuildTerms(ctx, "en", "body", documents)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[uint32]FieldChange{}
		for i, value := range data[2:] {
			doc := documents[(i+int(value))%len(documents)]
			change := FieldChange{ID: doc.ID, Before: priorKeys(doc)}
			if value%3 != 0 {
				a := makeAnalysis(value)
				change.After = &a
				final[doc.ID] = FieldDocument{ID: doc.ID, Analysis: a}
			} else {
				delete(final, doc.ID)
			}
			byID[doc.ID] = change
		}
		a := makeAnalysis(data[1])
		byID[math.MaxUint32] = FieldChange{ID: math.MaxUint32, After: &a}
		final[math.MaxUint32] = FieldDocument{ID: math.MaxUint32, Analysis: a}
		ids := make([]uint32, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		changes := make([]FieldChange, 0, len(ids))
		for _, id := range ids {
			changes = append(changes, byID[id])
		}
		finalDocuments := make([]FieldDocument, 0, len(final))
		for _, doc := range final {
			finalDocuments = append(finalDocuments, doc)
		}
		snapshot, err := json.Marshal(changes)
		if err != nil {
			t.Fatal(err)
		}
		got, err := EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, changes)
		if err != nil {
			t.Fatal(err)
		}
		requireTermsDelta(t, before, finalDocuments, got)
		afterSnapshot, err := json.Marshal(changes)
		if err != nil || string(snapshot) != string(afterSnapshot) {
			t.Fatal("field edits mutated caller inputs")
		}
		slices.Reverse(changes)
		got, err = EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, changes)
		if err != nil {
			t.Fatal(err)
		}
		requireTermsDelta(t, before, finalDocuments, got)
	})
}
