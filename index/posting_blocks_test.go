package index

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

const partitionTestAnalyser = "partition-fixture-v1"
const partitionTestProfile = "en"

// A-SC026-017: handwritten deltas represent IDs 0, 2, 8, 9 and MaxUint32.
// The unused surface and non-lexical dictionary order expose incorrect remapping.
func partitionSparseFixture() format.TermPostings {
	return format.TermPostings{
		Key: "hot", Surfaces: []string{"unused", "zeta", "alpha"},
		Docs: []format.DocPosting{
			{DocDelta: 0, WordCount: 10, Runs: []format.Run{
				{Weight: 3, Surface: 1, Positions: []uint32{0, 2}},
				{Weight: 3, Surface: 2, Positions: []uint32{1}},
			}},
			{DocDelta: 2, WordCount: 11, Runs: []format.Run{
				{Weight: 9, Flags: format.OriginHeading | format.KindCompoundFlag | format.VariantFlag, Surface: 2, Positions: []uint32{3, 4}},
			}},
			{DocDelta: 6, WordCount: 12, Runs: []format.Run{
				{Weight: 5, Flags: format.OriginAttribute | format.KindEmojiFlag, Surface: 2, Positions: []uint32{0, 5}},
			}},
			{DocDelta: 1, WordCount: 13, Runs: []format.Run{
				{Weight: 2, Surface: 1, Positions: []uint32{4}},
				{Weight: 2, Surface: 2, Positions: []uint32{4, 3}},
			}},
			{DocDelta: 4294967286, WordCount: 14, Runs: []format.Run{
				{Weight: 7, Flags: format.VariantFlag, Surface: 1, Positions: []uint32{1, 8}},
			}},
		},
	}
}

func partitionOccurrenceOracle() []format.Occurrence {
	return []format.Occurrence{
		{DocID: 0, Position: 0, Surface: "zeta", Weight: 3},
		{DocID: 0, Position: 2, Surface: "zeta", Weight: 3},
		{DocID: 0, Position: 1, Surface: "alpha", Weight: 3},
		{DocID: 2, Position: 3, Surface: "alpha", Weight: 9, Origin: 1, Kind: 4, Variant: true},
		{DocID: 2, Position: 7, Surface: "alpha", Weight: 9, Origin: 1, Kind: 4, Variant: true},
		{DocID: 8, Position: 0, Surface: "alpha", Weight: 5, Origin: 2, Kind: 8},
		{DocID: 8, Position: 5, Surface: "alpha", Weight: 5, Origin: 2, Kind: 8},
		{DocID: 9, Position: 4, Surface: "zeta", Weight: 2},
		{DocID: 9, Position: 4, Surface: "alpha", Weight: 2},
		{DocID: 9, Position: 7, Surface: "alpha", Weight: 2},
		{DocID: 4294967295, Position: 1, Surface: "zeta", Weight: 7, Variant: true},
		{DocID: 4294967295, Position: 9, Surface: "zeta", Weight: 7, Variant: true},
	}
}

func partitionCall(t *testing.T, term format.TermPostings, target, bucket int) []PostingBlock {
	t.Helper()
	blocks, err := PartitionPostings(partitionTestAnalyser, partitionTestProfile, term, target, bucket)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) == 0 {
		t.Fatal("non-empty term produced no blocks")
	}
	return blocks
}

func partitionCheckBlocks(t *testing.T, blocks []PostingBlock, bucket int) [][]uint32 {
	t.Helper()
	ids := make([][]uint32, len(blocks))
	var previous uint64
	for i, b := range blocks {
		if b.Leaf == nil || b.Low > b.High || (i > 0 && blocks[i-1].High >= b.Low) {
			t.Fatalf("block %d: invalid leaf or overlapping bounds [%d,%d]", i, b.Low, b.High)
		}
		if err := b.Leaf.Validate(); err != nil {
			t.Fatalf("block %d invalid: %v", i, err)
		}
		if b.Leaf.Analyser != partitionTestAnalyser || b.Leaf.Profile != partitionTestProfile || len(b.Leaf.Terms) != 1 || b.Leaf.Terms[0].Key != "hot" {
			t.Fatalf("block %d identity: %+v", i, b.Leaf)
		}
		decoded, err := format.DecodeRecord(b.Descriptor, b.Stored)
		if err != nil {
			t.Fatalf("block %d descriptor/stored: %v", i, err)
		}
		if !reflect.DeepEqual(decoded, b.Leaf) {
			t.Fatalf("block %d decoded record differs from returned leaf", i)
		}
		var id uint64
		for j, d := range b.Leaf.Terms[0].Docs {
			id += uint64(d.DocDelta)
			if id > 4294967295 || id < uint64(b.Low) || id > uint64(b.High) || (j > 0 && d.DocDelta == 0) || (i+j > 0 && id <= previous) {
				t.Fatalf("block %d posting %d: invalid absolute ID %d", i, j, id)
			}
			if j == 0 && uint32(id) != b.Low {
				t.Fatalf("block %d low is not its first document", i)
			}
			if j == len(b.Leaf.Terms[0].Docs)-1 && uint32(id) != b.High {
				t.Fatalf("block %d high is not its last document", i)
			}
			if j > 0 && id/uint64(bucket) != uint64(ids[i][0])/uint64(bucket) {
				t.Fatalf("block %d crosses logical buckets", i)
			}
			ids[i] = append(ids[i], uint32(id))
			previous = id
		}
	}
	return ids
}

func TestPartitionPostingsSparseLocalRecords(t *testing.T) {
	term := partitionSparseFixture()
	before := partitionSparseFixture()
	blocks := partitionCall(t, term, format.MaxDecodedSize, 4)
	ids := partitionCheckBlocks(t, blocks, 4)
	if !reflect.DeepEqual(ids, [][]uint32{{0, 2}, {8, 9}, {4294967295}}) {
		t.Fatalf("logical buckets: %v", ids)
	}
	wantSurfaces := [][]string{{"zeta", "alpha"}, {"zeta", "alpha"}, {"zeta"}}
	wantIndices := [][][]uint32{{{0, 1}, {1}}, {{1}, {0, 1}}, {{0}}}
	var got []format.Occurrence
	for i, b := range blocks {
		tp := b.Leaf.Terms[0]
		if !reflect.DeepEqual(tp.Surfaces, wantSurfaces[i]) {
			t.Fatalf("block %d surfaces: %v", i, tp.Surfaces)
		}
		for j, d := range tp.Docs {
			if d.WordCount != [][]uint32{{10, 11}, {12, 13}, {14}}[i][j] {
				t.Fatalf("block %d doc %d word count changed", i, j)
			}
			for k, r := range d.Runs {
				if r.Surface != wantIndices[i][j][k] {
					t.Fatalf("block %d doc %d run %d surface: %d", i, j, k, r.Surface)
				}
			}
		}
		got = append(got, tp.Occurrences()...)
	}
	if !reflect.DeepEqual(got, partitionOccurrenceOracle()) {
		t.Fatalf("occurrences: %+v", got)
	}
	if !reflect.DeepEqual(term, before) {
		t.Fatal("partitioner mutated caller input")
	}
}

func TestPartitionPostingsSoftTargetSingletons(t *testing.T) {
	blocks := partitionCall(t, partitionSparseFixture(), 1, 4)
	if got := partitionCheckBlocks(t, blocks, 4); !reflect.DeepEqual(got, [][]uint32{{0}, {2}, {8}, {9}, {4294967295}}) {
		t.Fatalf("one-byte target must preserve complete singleton documents: %v", got)
	}
	var occ []format.Occurrence
	for _, b := range blocks {
		if b.Descriptor.DecodedSize <= 1 {
			t.Fatal("fixture must exceed the soft target")
		}
		occ = append(occ, b.Leaf.Terms[0].Occurrences()...)
	}
	if !reflect.DeepEqual(occ, partitionOccurrenceOracle()) {
		t.Fatalf("split occurrences: %+v", occ)
	}
}

// This fixture is constructed directly from absolute IDs, without the index builder.
func partitionCompactFixture(ids ...uint32) format.TermPostings {
	term := format.TermPostings{Key: "hot", Surfaces: []string{"zeta"}}
	var previous uint32
	for _, id := range ids {
		term.Docs = append(term.Docs, format.DocPosting{DocDelta: id - previous, WordCount: 8,
			Runs: []format.Run{{Weight: 3, Surface: 0, Positions: []uint32{0, 2}}}})
		previous = id
	}
	return term
}

func TestPartitionPostingsNumericBisection(t *testing.T) {
	// Three low-half documents fit; all four do not. An ordinal midpoint
	// would produce two plus two instead of the required three plus one.
	target, err := format.PayloadSize(&format.PostingsLeaf{Analyser: partitionTestAnalyser, Profile: partitionTestProfile,
		Terms: []format.TermPostings{partitionCompactFixture(0, 1, 2)}})
	if err != nil {
		t.Fatal(err)
	}
	full, err := format.PayloadSize(&format.PostingsLeaf{Analyser: partitionTestAnalyser, Profile: partitionTestProfile,
		Terms: []format.TermPostings{partitionCompactFixture(0, 1, 2, 7)}})
	if err != nil || full <= target {
		t.Fatalf("independent target fixture: %d, %v", full, err)
	}
	blocks := partitionCall(t, partitionCompactFixture(0, 1, 2, 7), target, 8)
	if got := partitionCheckBlocks(t, blocks, 8); !reflect.DeepEqual(got, [][]uint32{{0, 1, 2}, {7}}) {
		t.Fatalf("numeric bisection: %v", got)
	}
	for _, b := range blocks {
		size, err := format.PayloadSize(b.Leaf)
		if err != nil || size > target {
			t.Fatalf("leaf payload exceeds chosen target: %d > %d, %v", size, target, err)
		}
	}
}

func TestPartitionPostingsBucketReuseAndDeterminism(t *testing.T) {
	base := partitionCall(t, partitionCompactFixture(0, 2, 8, 9, 4294967295), 1, 4)
	for _, ids := range [][]uint32{
		{0, 1, 2, 8, 9, 4294967295}, // insertion into bucket zero
		{2, 8, 9, 4294967295},       // removal from bucket zero
	} {
		changed := partitionCall(t, partitionCompactFixture(ids...), 1, 4)
		partitionCheckBlocks(t, changed, 4)
		for _, old := range base {
			id := old.Leaf.Terms[0].Docs[0].DocDelta
			if id < 8 {
				continue
			}
			found := false
			for _, next := range changed {
				if next.Leaf.Terms[0].Docs[0].DocDelta == id {
					found = true
					if old.Low != next.Low || old.High != next.High || old.Descriptor != next.Descriptor || !bytes.Equal(old.Stored, next.Stored) || !reflect.DeepEqual(old.Leaf, next.Leaf) {
						t.Fatalf("unrelated bucket containing %d changed", id)
					}
				}
			}
			if !found {
				t.Fatalf("unrelated document %d disappeared", id)
			}
		}
	}
	for i := 0; i < 5; i++ {
		again := partitionCall(t, partitionCompactFixture(0, 2, 8, 9, 4294967295), 1, 4)
		if !reflect.DeepEqual(base, again) {
			t.Fatalf("repeat %d differs in bytes, descriptors, leaves or bounds", i)
		}
	}
}

func TestPartitionPostingsBoundaryAndWholeBucketReuse(t *testing.T) {
	base := partitionCall(t, partitionCompactFixture(0, 3, 4, 8, 9, 4294967295), format.MaxDecodedSize, 4)
	if got := partitionCheckBlocks(t, base, 4); !reflect.DeepEqual(got, [][]uint32{{0, 3}, {4}, {8, 9}, {4294967295}}) {
		t.Fatalf("boundary groups %v", got)
	}
	changed := partitionCall(t, partitionCompactFixture(0, 1, 3, 4, 8, 9, 4294967295), format.MaxDecodedSize, 4)
	if !reflect.DeepEqual(base[1:], changed[1:]) {
		t.Fatal("unrelated multi-document bucket changed")
	}
}

func TestPartitionPostingsCallerOwnership(t *testing.T) {
	input := partitionSparseFixture()
	first := partitionCall(t, input, 1, 4)
	independent := partitionCall(t, partitionSparseFixture(), 1, 4)
	input.Key = "changed"
	input.Surfaces[1] = "changed"
	input.Docs[0].DocDelta = 99
	input.Docs[0].WordCount = 99
	input.Docs[0].Runs[0].Weight = 99
	input.Docs[0].Runs[0].Positions[0] = 99
	if !reflect.DeepEqual(first, independent) {
		t.Fatal("returned data aliases caller input")
	}
	// Each result owns its mutable records and bytes, including sibling blocks.
	first[0].Leaf.Analyser = "changed"
	first[0].Leaf.Terms[0].Surfaces[0] = "changed"
	first[0].Leaf.Terms[0].Docs[0].Runs[0].Positions[0] = 99
	first[0].Stored[0] ^= 255
	first[0].Descriptor.Digest = "changed"
	if !reflect.DeepEqual(first[1:], independent[1:]) {
		t.Fatal("sibling blocks share mutable data")
	}
	fresh := partitionCall(t, partitionSparseFixture(), 1, 4)
	if !reflect.DeepEqual(independent, fresh) {
		t.Fatal("separate calls share mutable data")
	}
}

func TestPartitionPostingsInvalidOptions(t *testing.T) {
	for _, opt := range []struct{ target, bucket int }{{0, 4}, {-1, 4}, {format.MaxDecodedSize + 1, 4}, {1, 0}, {1, -1}, {1, 65537}} {
		blocks, err := PartitionPostings(partitionTestAnalyser, partitionTestProfile, partitionSparseFixture(), opt.target, opt.bucket)
		if err == nil || len(blocks) != 0 {
			t.Fatalf("options %+v: blocks=%d error=%v", opt, len(blocks), err)
		}
	}
	partitionCall(t, partitionSparseFixture(), 1, 65536)
}

func TestPartitionPostingsInvalidRecordsNoPartialOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*format.TermPostings)
	}{
		{"zero-later-delta", func(p *format.TermPostings) { p.Docs[4].DocDelta = 0 }},
		{"overflow", func(p *format.TermPostings) { p.Docs[4].DocDelta = 4294967295 }},
		{"surface-index", func(p *format.TermPostings) { p.Docs[4].Runs[0].Surface = 3 }},
		{"empty-key", func(p *format.TermPostings) { p.Key = "" }},
		{"no-documents", func(p *format.TermPostings) { p.Docs = nil }},
		{"duplicate-surface", func(p *format.TermPostings) { p.Surfaces[0] = "zeta" }},
		{"invalid-position", func(p *format.TermPostings) { p.Docs[4].Runs[0].Positions[0] = 14 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := partitionSparseFixture()
			tc.edit(&term)
			blocks, err := PartitionPostings(partitionTestAnalyser, partitionTestProfile, term, 1, 4)
			if err == nil || len(blocks) != 0 {
				t.Fatalf("invalid record: blocks=%d error=%v", len(blocks), err)
			}
		})
	}
}

func TestPartitionPostingsHardLimitSingleton(t *testing.T) {
	term := partitionCompactFixture(0, 8)
	term.Surfaces = append(term.Surfaces, strings.Repeat("x", format.MaxDecodedSize+1))
	term.Docs[1].Runs[0].Surface = 1
	blocks, err := PartitionPostings(partitionTestAnalyser, partitionTestProfile, term, 1, 4)
	if err == nil || len(blocks) != 0 {
		t.Fatalf("unencodable singleton: blocks=%d error=%v", len(blocks), err)
	}
	// Wrapping or a formatted error is permitted; context is mandatory.
	for _, context := range []string{partitionTestProfile, term.Key, "document 8"} {
		if !strings.Contains(err.Error(), context) {
			t.Fatalf("singleton failure lacks %q context: %v", context, err)
		}
	}
}

func BenchmarkPartitionPostingsUniform1024(b *testing.B) {
	ids := make([]uint32, 1024)
	for i := range ids {
		ids[i] = uint32(i)
	}
	term := partitionCompactFixture(ids...)
	if _, err := PartitionPostings(partitionTestAnalyser, partitionTestProfile, term, 4096, 256); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		blocks, err := PartitionPostings(partitionTestAnalyser, partitionTestProfile, term, 4096, 256)
		if err != nil || len(blocks) == 0 {
			b.Fatalf("partition: %d blocks, %v", len(blocks), err)
		}
	}
}
