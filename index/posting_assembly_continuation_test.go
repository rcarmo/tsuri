package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func sparsePostingDocuments() []FieldDocument {
	docs := make([]FieldDocument, 9600)
	for i := range docs {
		id := uint32(i * 400000)
		if i == 1 {
			id = 7
		}
		if i == len(docs)-1 {
			id = ^uint32(0)
		}
		terms := []analysis.Term{}
		for pos := range 6 {
			term := analysis.Term{Key: "w:common", Surface: []string{"common", "café", "魚猫"}[pos%3], Position: uint32(pos), Weight: []uint8{24, 48, 72}[pos%3], Origin: []string{"body", "heading", "attribute"}[pos%3], Kind: []string{analysis.KindWord, analysis.KindCompound, analysis.KindEmoji}[pos%3], Variant: pos >= 3}
			terms = append(terms, term, term)
		}
		if i == 1 || i == len(docs)-1 {
			terms = append(terms, analysis.Term{Key: "w:rare", Surface: "rare", Position: 7, Weight: 24, Origin: "body", Kind: analysis.KindWord})
		}
		docs[i] = FieldDocument{ID: id, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8, Terms: terms}}
	}
	return docs
}

func TestPostingAssemblySparseOracle(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	docs := sparsePostingDocuments()
	original := sparsePostingDocuments()
	before, err := BuildTerms(ctx, "en", "body", docs)
	if err != nil {
		t.Fatal(err)
	}
	terms := readTerms(t, before)
	if len(terms) != 2 || terms[0].Key != "w:common" || terms[0].DF != 9600 || !terms[0].Body.Chunked || terms[1].Key != "w:rare" || terms[1].DF != 2 || terms[1].Body.Chunked {
		t.Fatal("A-SC026-017: fixture is not mixed sparse canonical postings")
	}
	chunks := 0
	for _, o := range before.Objects {
		if o.Descriptor.Kind == format.KindPostingChunk {
			chunks++
		}
	}
	if chunks < 3 {
		t.Fatalf("fixture has only%d posting chunks", chunks)
	}
	checkTermOracle(t, docs, before)
	termsCollection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en"}}
	postingCollection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: "w:common"}}
	if err = tree.VerifyCanonical(ctx, fetchObjects(before), termsCollection, before.Root, nil); err != nil {
		t.Fatal(err)
	}
	if err = tree.VerifyCanonical(ctx, fetchObjects(before), postingCollection, terms[0].Body.Root, nil); err != nil {
		t.Fatal(err)
	}
	reordered := sparsePostingDocuments()
	slices.Reverse(reordered)
	for i := range reordered {
		slices.Reverse(reordered[i].Analysis.Terms)
	}
	again, err := BuildTerms(ctx, "en", "body", reordered)
	if err != nil || !reflect.DeepEqual(before, again) {
		t.Fatalf("A-SC026-022: order changes canonical closure: %v", err)
	}
	var group sync.WaitGroup
	failures := make(chan error, 3)
	for range 3 {
		group.Add(1)
		go func() {
			defer group.Done()
			got, e := BuildTerms(ctx, "en", "body", docs)
			if e != nil || !reflect.DeepEqual(got, before) {
				failures <- fmt.Errorf("concurrent canonical closure differs: %v", e)
			}
		}()
	}
	group.Wait()
	close(failures)
	for e := range failures {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(docs, original) {
		t.Fatal("assembler mutated caller analysis")
	}
	// One changed local surface must retain distant chunks and exact full-build bytes.
	after := sparsePostingDocuments()
	after[1200].Analysis.Terms[0].Surface = "aaa"
	after[1200].Analysis.Terms[1].Surface = "aaa"
	analysisAfter := after[1200].Analysis
	delta, err := EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, []FieldChange{{ID: after[1200].ID, Before: priorKeys(docs[1200]), After: &analysisAfter}})
	if err != nil {
		t.Fatal(err)
	}
	full := requireTermsDelta(t, before, after, delta)
	reused := 0
	for _, a := range before.Objects {
		if a.Descriptor.Kind != format.KindPostingChunk {
			continue
		}
		for _, b := range full.Objects {
			if a.Descriptor == b.Descriptor {
				if !slices.Equal(a.Stored, b.Stored) {
					t.Fatal("reused chunk bytes changed")
				}
				reused++
				break
			}
		}
	}
	if reused < 2 {
		t.Fatalf("A-SC026-017: insufficient distant posting reuse%d/%d", reused, chunks)
	}
	if !reflect.DeepEqual(docs, original) {
		t.Fatal("editing mutated prior input")
	}
	// The complete build does not depend on either returned storage buffer.
	changed := full.Objects[0].Stored[0]
	full.Objects[0].Stored[0] ^= 1
	repeat, e := BuildTerms(ctx, "en", "body", docs)
	full.Objects[0].Stored[0] = changed
	if e != nil || !reflect.DeepEqual(repeat, before) {
		t.Fatalf("A-SC026-022: output ownership: %v", e)
	}
}
