package index

import (
	"bytes"
	"reflect"
	"strconv"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// A-SC026-022: expected logical occurrences and sparse IDs are handwritten.
func inspectPostingTree(t testing.TB, tree *PostingTree) []format.Occurrence {
	t.Helper()
	r, err := format.DecodeRecord(tree.Root, tree.Files[tree.Root.Path()])
	if err != nil {
		t.Fatal(err)
	}
	root, ok := r.(*format.PostingsRoot)
	if !ok {
		t.Fatalf("hot tree root %T, want exact-key wrapper", r)
	}
	if root.Analyser != partitionTestAnalyser || root.Profile != partitionTestProfile || root.Key != "hot" {
		t.Fatal("wrapper identity")
	}
	seen := map[string]bool{tree.Root.Path(): true}
	var occurrences []format.Occurrence
	var count uint64
	var walk func(format.Descriptor, *format.DirEntry)
	walk = func(d format.Descriptor, parent *format.DirEntry) {
		if seen[d.Path()] {
			t.Fatal("unexpected repeated descriptor")
		}
		seen[d.Path()] = true
		r, err := format.DecodeRecord(d, tree.Files[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		switch v := r.(type) {
		case *format.Directory:
			if parent != nil && (v.Entries[0].Low != parent.Low || v.Entries[len(v.Entries)-1].High != parent.High) {
				t.Fatal("directory bounds")
			}
			for _, en := range v.Entries {
				if len(en.Low) != 10 || len(en.High) != 10 {
					t.Fatal("noncanonical ID bounds")
				}
				walk(en.Descriptor(), &en)
			}
		case *format.PostingsLeaf:
			if len(v.Terms) != 1 || v.Terms[0].Key != root.Key || v.Analyser != root.Analyser || v.Profile != root.Profile {
				t.Fatal("block identity")
			}
			tp := v.Terms[0]
			var id uint64
			for _, p := range tp.Docs {
				id += uint64(p.DocDelta)
			}
			low, e1 := strconv.ParseUint(parent.Low, 10, 32)
			high, e2 := strconv.ParseUint(parent.High, 10, 32)
			if e1 != nil || e2 != nil || uint64(tp.Docs[0].DocDelta) != low || id != high {
				t.Fatal("actual document bounds")
			}
			count += uint64(len(tp.Docs))
			occurrences = append(occurrences, tp.Occurrences()...)
		default:
			t.Fatalf("unexpected nested record %T", r)
		}
	}
	walk(root.Blocks.Descriptor(), nil)
	if count != uint64(root.DF) || len(seen) != len(tree.Files) {
		t.Fatalf("DF/closure: docs%d df%d visited%d files%d", count, root.DF, len(seen), len(tree.Files))
	}
	return occurrences
}

func TestAssemblePostingsSparseClosure(t *testing.T) {
	input := partitionSparseFixture()
	before := partitionSparseFixture()
	tree, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, input, 1, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := inspectPostingTree(t, tree); !reflect.DeepEqual(got, partitionOccurrenceOracle()) {
		t.Fatalf("occurrences%v", got)
	}
	if !reflect.DeepEqual(input, before) {
		t.Fatal("assembler changed caller input")
	}
	input.Surfaces[0] = "mutated"
	input.Docs[0].Runs[0].Positions[0] = 999
	if got := inspectPostingTree(t, tree); !reflect.DeepEqual(got, partitionOccurrenceOracle()) {
		t.Fatal("returned closure aliases caller input")
	}
	again, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, partitionSparseFixture(), 1, 4, 2)
	if err != nil || !reflect.DeepEqual(tree, again) {
		t.Fatal("deterministic closure", err)
	}
}

func decodedPostingTree(t testing.TB, tree *PostingTree) map[string]format.Record {
	t.Helper()
	records := map[string]format.Record{}
	var walk func(format.Descriptor)
	walk = func(d format.Descriptor) {
		if _, seen := records[d.Path()]; seen {
			return
		}
		r, err := format.DecodeRecord(d, tree.Files[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		records[d.Path()] = r
		switch v := r.(type) {
		case *format.PostingsRoot:
			walk(v.Blocks.Descriptor())
		case *format.Directory:
			for _, entry := range v.Entries {
				walk(entry.Descriptor())
			}
		}
	}
	walk(tree.Root)
	return records
}

func TestAssemblePostingsUnrelatedBucketReuse(t *testing.T) {
	base, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, partitionCompactFixture(0, 2, 8, 9, 4294967295), 1, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, partitionCompactFixture(0, 1, 2, 8, 9, 4294967295), 1, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	inspectPostingTree(t, base)
	inspectPostingTree(t, changed)
	var unrelatedLeaves, unrelatedDirectories int
	for path, r := range decodedPostingTree(t, base) {
		unrelated := false
		switch v := r.(type) {
		case *format.PostingsLeaf:
			unrelated = v.Terms[0].Docs[0].DocDelta >= 8
			if unrelated {
				unrelatedLeaves++
			}
		case *format.Directory:
			unrelated = v.Entries[0].Low >= DocKey(8)
			if unrelated {
				unrelatedDirectories++
			}
		}
		if unrelated && !bytes.Equal(base.Files[path], changed.Files[path]) {
			t.Fatalf("unrelated subtree changed %s", path)
		}
	}
	if unrelatedLeaves != 3 || unrelatedDirectories != 1 {
		t.Fatalf("unrelated leaves=%d directories=%d", unrelatedLeaves, unrelatedDirectories)
	}
}

func TestAssemblePostingsAllocationCeiling(t *testing.T) {
	fixture := partitionSparseFixture()
	allocations := testing.AllocsPerRun(20, func() {
		tree, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, fixture, 1, 4, 2)
		if err != nil || tree == nil {
			t.Fatal(err)
		}
	})
	// The five-document sparse fixture must not encode 32 unary ID levels.
	if allocations > 400 {
		t.Fatalf("sparse tree allocations %.0f exceed 400", allocations)
	}
}

func TestAssemblePostingsInvalidOptions(t *testing.T) {
	for _, opt := range []struct{ target, bucket, fan int }{{0, 4, 2}, {format.MaxDecodedSize + 1, 4, 2}, {1, 0, 2}, {1, 65537, 2}, {1, 4, 1}, {1, 4, 4097}} {
		tree, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, partitionSparseFixture(), opt.target, opt.bucket, opt.fan)
		if tree != nil || err == nil {
			t.Fatalf("invalid options %+v yielded output", opt)
		}
	}
}
