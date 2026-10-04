package search

import (
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// TestConflictingWordCounts checks that postings disagreeing on a
// document's word count are inconsistent rather than silently resolved.
func TestConflictingWordCounts(t *testing.T) {
	m := &matcher{words: map[uint32]uint32{}, terms: map[string]*format.TermPostings{}}
	if err := m.record("heron", &format.TermPostings{Key: "heron", Docs: []format.DocPosting{{DocDelta: 3, WordCount: 7}}}); err != nil {
		t.Fatal(err)
	}
	if err := m.record("tide", &format.TermPostings{Key: "tide", Docs: []format.DocPosting{{DocDelta: 1, WordCount: 2}, {DocDelta: 2, WordCount: 7}}}); err != nil {
		t.Fatalf("agreeing counts: %v", err)
	}
	err := m.record("gull", &format.TermPostings{Key: "gull", Docs: []format.DocPosting{{DocDelta: 3, WordCount: 8}}})
	if CodeOf(err) != CodeInconsistent {
		t.Fatalf("conflicting counts: %v", err)
	}
}
