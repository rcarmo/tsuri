package index

import (
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func TestFieldTreesSparseClosure(t *testing.T) {
	docs := fieldFixture()
	opt := Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}
	roots, files, err := BuildFieldTrees(docs, opt)
	if err != nil {
		t.Fatalf("A-SC029-010 field trees: %v", err)
	}
	if len(roots) != 3 {
		t.Fatalf("roots: %+v", roots)
	}
	lengths := map[string]map[uint32]uint32{}
	seen := map[string]bool{}
	var walk func(format.Descriptor, string, bool)
	walk = func(d format.Descriptor, field string, stats bool) {
		seen[d.Path()] = true
		record, err := format.DecodeRecord(d, files[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		switch r := record.(type) {
		case *format.Directory:
			for _, e := range r.Entries {
				walk(e.Descriptor(), field, stats)
			}
		case *format.QueryStats:
			if !stats || r.Profile != "en" {
				t.Fatalf("wrong stats: %+v", r)
			}
			var id uint32
			for i, delta := range r.Docs {
				id += delta
				if _, dup := lengths[field][id]; dup {
					t.Fatal("duplicate stats ID")
				}
				lengths[field][id] = r.WordCounts[i]
			}
		case *format.PostingsRoot:
			if stats {
				t.Fatal("postings in stats")
			}
			walk(r.Blocks.Descriptor(), field, false)
		case *format.PostingsLeaf:
			if stats {
				t.Fatal("leaf in stats")
			}
			if r.Profile != "en" {
				t.Fatal("profile")
			}
		default:
			t.Fatalf("unexpected field object %T", record)
		}
	}
	for _, f := range roots {
		lengths[f.Name] = map[uint32]uint32{}
		walk(f.QueryStats, f.Name, true)
		if f.Postings != (format.Descriptor{}) {
			walk(f.Postings, f.Name, false)
		}
		var words uint64
		for _, n := range lengths[f.Name] {
			words += uint64(n)
		}
		if f.Documents != uint32(len(lengths[f.Name])) || f.TotalWords != words {
			t.Fatalf("field totals: %+v", f)
		}
	}
	if !reflect.DeepEqual(lengths["body"], map[uint32]uint32{8: 4, ^uint32(0): 0}) || !reflect.DeepEqual(lengths["meta:description"], map[uint32]uint32{8: 1}) || !reflect.DeepEqual(lengths["title"], map[uint32]uint32{8: 2, ^uint32(0): 1}) {
		t.Fatalf("field lengths: %+v", lengths)
	}
	if len(seen) != len(files) || len(files) > 160 {
		t.Fatalf("closure/gap allocation: reachable=%d objects=%d", len(seen), len(files))
	}
	again, againFiles, err := BuildFieldTrees([]FieldDocument{docs[1], docs[0]}, opt)
	if err != nil || !reflect.DeepEqual(again, roots) || !reflect.DeepEqual(files, againFiles) {
		t.Fatal("non-deterministic field trees", err)
	}
}

func TestFieldTreesEmptyAndInvalid(t *testing.T) {
	a := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en"}
	docs := []FieldDocument{{ID: ^uint32(0), Fields: []FieldAnalysis{{Name: "body", Analysis: a}, {Name: "title", Analysis: a}}}}
	roots, files, err := BuildFieldTrees(docs, Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2})
	if err != nil || len(roots) != 2 || len(files) == 0 {
		t.Fatalf("A-SC029-011 empty fields: %+v %v", roots, err)
	}
	for _, f := range roots {
		if f.Postings != (format.Descriptor{}) || f.Documents != 1 || f.TotalWords != 0 {
			t.Fatalf("empty vocabulary: %+v", f)
		}
	}
	for _, opt := range []Options{{}, {LeafBytes: 64, DocsPerLeaf: 0, Fanout: 2}, {LeafBytes: 64, DocsPerLeaf: 1, Fanout: 1}} {
		r, f, err := BuildFieldTrees(docs, opt)
		if err == nil || r != nil || f != nil {
			t.Fatalf("partial invalid output: %+v %v", opt, err)
		}
	}
	bad := append([]FieldDocument(nil), docs...)
	bad = append(bad, docs[0])
	r, f, err := BuildFieldTrees(bad, Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2})
	if err == nil || r != nil || f != nil {
		t.Fatal("duplicate docs admitted")
	}
}
