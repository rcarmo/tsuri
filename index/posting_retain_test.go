package index

import (
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func retainedFixture(t *testing.T) (format.Posting, *termDocument) {
	t.Helper()
	doc := &termDocument{words: 4, terms: []analysis.Term{
		{Surface: "herons", Position: 2, Weight: 24, Origin: "body", Kind: analysis.KindWord},
		{Surface: "heron", Position: 0, Weight: 48, Origin: "heading", Kind: analysis.KindWord, Variant: true},
		{Surface: "herons", Position: 1, Weight: 24, Origin: "body", Kind: analysis.KindWord},
	}}
	p, err := assemblePosting(9, doc)
	if err != nil {
		t.Fatal(err)
	}
	return p, doc
}
func TestRetainedPostingComparison(t *testing.T) {
	old, doc := retainedFixture(t)
	if !postingMatches(9, old, doc) {
		t.Fatal("A-SC029-058 identical posting rejected")
	}
	shuffled := *doc
	shuffled.terms = slices.Clone(doc.terms)
	slices.Reverse(shuffled.terms)
	shuffled.terms = append(shuffled.terms, shuffled.terms[0])
	if !postingMatches(9, old, &shuffled) {
		t.Fatal("A-SC029-058 order/repeated occurrence changes meaning")
	}
	if got := testing.AllocsPerRun(30, func() {
		if !postingMatches(9, old, &shuffled) {
			panic("lost match")
		}
	}); got != 0 {
		t.Fatalf("A-SC029-058 comparator allocations%g;want0", got)
	}
	for _, fault := range []string{"id", "words", "surface", "position", "weight", "origin", "kind", "variant", "missing", "extra", "nil"} {
		t.Run(fault, func(t *testing.T) {
			q := *doc
			q.terms = slices.Clone(doc.terms)
			id := uint32(9)
			switch fault {
			case "id":
				id = 8
			case "words":
				q.words++
			case "surface":
				q.terms[0].Surface = "other"
			case "position":
				q.terms[0].Position = 3
			case "weight":
				q.terms[0].Weight++
			case "origin":
				q.terms[0].Origin = "heading"
			case "kind":
				q.terms[0].Kind = analysis.KindCompound
			case "variant":
				q.terms[0].Variant = true
			case "missing":
				q.terms = q.terms[1:]
			case "extra":
				x := q.terms[0]
				x.Position = 3
				q.terms = append(q.terms, x)
			case "nil":
				if postingMatches(id, old, nil) {
					t.Fatal("A-SC029-058 nil accepted")
				}
				return
			}
			if postingMatches(id, old, &q) {
				t.Fatalf("A-SC029-058 changed%s accepted", fault)
			}
		})
	}
}
