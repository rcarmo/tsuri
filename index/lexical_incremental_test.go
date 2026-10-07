package index

import (
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

func lexicalFixture() FieldPostings {
	f := FieldPostings{Name: "body", Analyser: "analysis-v1", Profile: "en", Lengths: []FieldLength{{ID: 0, Words: 3}}}
	for _, key := range []string{"aaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccc"} {
		f.Terms = append(f.Terms, format.TermPostings{Key: key, Surfaces: []string{key}, Docs: []format.DocPosting{{WordCount: 3, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}})
	}
	return f
}

func TestLexicalCanonicalRangeReuse(t *testing.T) {
	f := lexicalFixture()
	opt := Options{LeafBytes: 75, DocsPerLeaf: 1, Fanout: 2}
	first, err := BuildFieldTreeCheckpoint(f, opt, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Lexical) != 3 {
		t.Fatalf("fixture lexical leaves %d", len(first.Lexical))
	}
	f.Terms[1].Docs[0].Runs[0].Positions = []uint32{1}
	next, err := BuildFieldTreeCheckpoint(f, opt, &first, f.Lengths)
	if err != nil {
		t.Fatal(err)
	}
	if next.LexicalLeavesEncoded != 1 {
		t.Fatalf("A-SC029-051 lexical encoded %d;want1", next.LexicalLeavesEncoded)
	}
	for _, i := range []int{0, 2} {
		if next.Lexical[i].Entry != first.Lexical[i].Entry {
			t.Fatal("unchanged range changed")
		}
		if _, ok := next.Files[first.Lexical[i].Entry.Descriptor().Path()]; ok {
			t.Fatal("unchanged leaf emitted")
		}
	}
	// No-op, deletion and insertion retain full-build equivalence.
	same, err := BuildFieldTreeCheckpoint(f, opt, &next, f.Lengths)
	if err != nil || same.LexicalLeavesEncoded != 0 {
		t.Fatalf("no-op: %v", err)
	}
	corrupt := next
	corrupt.Lexical = append([]LexicalPostingCheckpoint(nil), next.Lexical...)
	corrupt.Lexical[0].Stored = append([]byte(nil), corrupt.Lexical[0].Stored...)
	corrupt.Lexical[0].Stored[0] ^= 1
	if _, err := BuildFieldTreeCheckpoint(f, opt, &corrupt, f.Lengths); err == nil {
		t.Fatal("corrupt lexical leaf accepted")
	}
	full, err := BuildFieldTreeCheckpoint(f, opt, nil, nil)
	if err != nil || full.Root != next.Root {
		t.Fatalf("full root differs: %v", err)
	}
	f.Terms = append(f.Terms[:1], f.Terms[2:]...)
	removed, err := BuildFieldTreeCheckpoint(f, opt, &next, f.Lengths)
	if err != nil || removed.LexicalLeavesEncoded != 0 {
		t.Fatalf("removed leaf: %v", err)
	}
	for _, changed := range []Options{opt, {LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}, {LeafBytes: 1024, DocsPerLeaf: 1, Fanout: 2}} {
		result, err := BuildFieldTreeCheckpoint(f, changed, &removed, f.Lengths)
		if err != nil {
			t.Fatal(err)
		}
		full, err := BuildFieldTreeCheckpoint(f, changed, nil, nil)
		if err != nil || result.Root != full.Root {
			t.Fatalf("hot/cold root: %v", err)
		}
	}
	inserted := lexicalFixture()
	added := inserted.Terms[0]
	added.Key = "dddddddddddddddddddd"
	added.Surfaces = []string{added.Key}
	inserted.Terms = append(inserted.Terms, added)
	result, err := BuildFieldTreeCheckpoint(inserted, opt, &first, inserted.Lengths)
	if err != nil || result.LexicalLeavesEncoded != 1 {
		t.Fatalf("insertion: %v", err)
	}
}
