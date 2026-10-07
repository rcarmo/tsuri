package index

import (
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

func TestFieldStatsReuseUnchangedBuckets(t *testing.T) {
	opt := Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}
	f := FieldPostings{Name: "title", Profile: "en", Lengths: []FieldLength{{ID: 0, Words: 1}, {ID: 1, Words: 2}, {ID: 2, Words: 3}}}
	first, err := BuildFieldTreeCheckpoint(f, opt, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	old := append([]FieldLength(nil), f.Lengths...)
	f.Lengths[1].Words = 4
	next, err := BuildFieldTreeCheckpoint(f, opt, &first, old)
	if err != nil {
		t.Fatal(err)
	}
	if next.StatsBucketsEncoded != 1 {
		t.Fatalf("A-SC029-048 encoded %d stats buckets; want1", next.StatsBucketsEncoded)
	}
	if next.StatsBuckets[0] != first.StatsBuckets[0] || next.StatsBuckets[2] != first.StatsBuckets[2] {
		t.Fatal("untouched stats leaves changed")
	}
	for _, bucket := range []uint32{0, 2} {
		if _, ok := next.Files[first.StatsBuckets[bucket].Descriptor().Path()]; ok {
			t.Fatal("untouched stats leaf emitted")
		}
	}
	full, err := BuildFieldTreeCheckpoint(f, opt, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if next.Root != full.Root {
		t.Fatal("incremental root differs")
	}
	f.Lengths = []FieldLength{{ID: 0, Words: 1}, {ID: 2, Words: 3}}
	removed, err := BuildFieldTreeCheckpoint(f, opt, &next, []FieldLength{{ID: 0, Words: 1}, {ID: 1, Words: 4}, {ID: 2, Words: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if removed.StatsBucketsEncoded != 0 || len(removed.StatsBuckets) != 2 {
		t.Fatal("removal emitted unchanged leaves")
	}
	for _, e := range removed.StatsBuckets {
		if e.Descriptor() == (format.Descriptor{}) {
			t.Fatal("missing reused leaf")
		}
	}
}
