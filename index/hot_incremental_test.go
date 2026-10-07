package index

import (
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

func TestHotPostingAssemblyReusesCanonicalBlocks(t *testing.T) {
	term := format.TermPostings{Key: "heron", Surfaces: []string{"heron"}, Docs: []format.DocPosting{{DocDelta: 0, WordCount: 3, Runs: []format.Run{{Positions: []uint32{0}, Weight: 24}}}, {DocDelta: 1, WordCount: 3, Runs: []format.Run{{Positions: []uint32{0}, Weight: 24}}}, {DocDelta: 1, WordCount: 3, Runs: []format.Run{{Positions: []uint32{0}, Weight: 24}}}}}
	opt := Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}
	first, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	term.Docs[1].Runs[0].Positions = []uint32{1}
	next, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, &first)
	if err != nil {
		t.Fatal(err)
	}
	if next.BlocksEncoded != 1 {
		t.Fatalf("A-SC029-049 encoded %d blocks;want1", next.BlocksEncoded)
	}
	for _, i := range []int{0, 2} {
		if next.Blocks[i].Descriptor != first.Blocks[i].Descriptor {
			t.Fatal("untouched descriptor changed")
		}
		if _, ok := next.Tree.Files[first.Blocks[i].Descriptor.Path()]; ok {
			t.Fatal("unchanged block encoded")
		}
	}
	full, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	if full.Tree.Root != next.Tree.Root {
		t.Fatal("incremental root differs from full")
	}
	if next.Tree.Root == first.Tree.Root {
		t.Fatal("changed position ignored")
	}
	same, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, &next)
	if err != nil || same.BlocksEncoded != 0 {
		t.Fatalf("no-op: %v", err)
	}
	changedOptions := opt
	changedOptions.Fanout = 4
	fallback, err := AssemblePostingsIncremental("analysis-v1", "en", term, changedOptions, &next)
	if err != nil || fallback.BlocksEncoded != 3 {
		t.Fatalf("options fallback: %v", err)
	}
	corrupt := next
	corrupt.Blocks = append([]PostingBlock(nil), next.Blocks...)
	corrupt.Blocks[0].Descriptor.StoredSize++
	if _, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, &corrupt); err == nil {
		t.Fatal("corrupt checkpoint accepted")
	}
	// Returned checkpoint records and encoded bytes must not alias the parent.
	original := first.Blocks[0].Leaf.Terms[0].Docs[0].Runs[0].Positions[0]
	next.Blocks[0].Leaf.Terms[0].Docs[0].Runs[0].Positions[0] = 2
	if first.Blocks[0].Leaf.Terms[0].Docs[0].Runs[0].Positions[0] != original {
		t.Fatal("checkpoint aliases parent")
	}
	next = full
	term.Docs = term.Docs[:2]
	removed, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, &next)
	if err != nil || removed.BlocksEncoded != 0 || len(removed.Blocks) != 2 {
		t.Fatalf("remove: %v", err)
	}
}

func TestHotPostingIncrementalSparseSplitClosure(t *testing.T) {
	term := partitionSparseFixture()
	opt := Options{LeafBytes: 1, DocsPerLeaf: 4, Fanout: 2}
	first, err := AssemblePostingsIncremental(partitionTestAnalyser, partitionTestProfile, term, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	term.Docs[1].WordCount++
	next, err := AssemblePostingsIncremental(partitionTestAnalyser, partitionTestProfile, term, opt, &first)
	if err != nil {
		t.Fatal(err)
	}
	if next.BlocksEncoded != 1 {
		t.Fatalf("split encoded %d", next.BlocksEncoded)
	}
	full, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, term, 1, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	if full.Root != next.Tree.Root {
		t.Fatal("sparse root mismatch")
	}
	// Reconstruct the live closure from emitted files and reused sized blocks.
	for _, block := range next.Blocks {
		next.Tree.Files[block.Descriptor.Path()] = block.Stored
	}
	inspectPostingTree(t, next.Tree)
}

func BenchmarkHotBlockUpdate1k(b *testing.B) {
	term := format.TermPostings{Key: "heron", Surfaces: []string{"heron"}}
	for i := 0; i < 1000; i++ {
		delta := uint32(1)
		if i == 0 {
			delta = 0
		}
		term.Docs = append(term.Docs, format.DocPosting{DocDelta: delta, WordCount: 3, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}})
	}
	opt := Options{LeafBytes: 128, DocsPerLeaf: 16, Fanout: 4}
	first, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, nil)
	if err != nil {
		b.Fatal(err)
	}
	term.Docs[500].Runs[0].Positions = []uint32{1}
	for _, mode := range []string{"full", "incremental"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var prior *HotPostingCheckpoint
				if mode == "incremental" {
					prior = &first
				}
				out, err := AssemblePostingsIncremental("analysis-v1", "en", term, opt, prior)
				if err != nil {
					b.Fatal(err)
				}
				b.ReportMetric(float64(out.BlocksEncoded), "blocks/op")
			}
		})
	}
}
