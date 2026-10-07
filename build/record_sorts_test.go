package build

import (
	"context"
	"encoding/json"
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"testing"
)

func TestRecordSortsDelta(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up := func(key, value, kind string) *Upsert {
		ex, e := analysis.ExtractHTML(key, []byte("<html lang=en><body>heron</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		if value != "" {
			ex.Fields = &analysis.Fields{Sorts: map[string]analysis.SortValue{"date": {Type: kind, Value: value}}}
		}
		return &Upsert{SourceKey: key, URL: "/" + key, Extraction: ex}
	}
	first, err := PrepareRecordSorts(ctx, s, parent, []Change{{Upsert: up("a", "2", analysis.SortNumber)}, {Upsert: up("b", "", "")}, {Upsert: up("c", "1", analysis.SortNumber)}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range first.Files {
		files[p] = b
	}
	parent, _, err = s.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Get(ctx, parent.Root(), sortBucketKey("en", "date", 0))
	if err != nil {
		t.Fatal(err)
	}
	var bucket RecordSortBucket
	if err = json.Unmarshal(b, &bucket); err != nil {
		t.Fatal(err)
	}
	r, err := format.DecodeRecord(bucket.Entry.Descriptor(), files[bucket.Entry.Descriptor().Path()])
	if err != nil {
		t.Fatal(err)
	}
	leaf := r.(*format.SortValues)
	if len(leaf.Docs) != 1 || leaf.Docs[0] != 0 || leaf.Values[0] != "2" {
		t.Fatalf("sparse %+v", leaf)
	}
	unchanged, _, err := s.Get(ctx, parent.Root(), sortBucketKey("en", "date", 2))
	if err != nil {
		t.Fatal(err)
	}
	second, err := PrepareRecordSorts(ctx, s, parent, []Change{{Upsert: up("a", "3", analysis.SortNumber)}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for path, b := range second.Files {
		files[path] = b
	}
	next, _, err := s.CommitDelta(ctx, second.Delta)
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := s.Get(ctx, next.Root(), sortBucketKey("en", "date", 2))
	if err != nil || string(after) != string(unchanged) {
		t.Fatal("unaffected bucket changed")
	}
	if _, err = PrepareRecordSorts(ctx, s, next, []Change{{Upsert: up("b", "4", analysis.SortString)}}, nil, opt, source); err == nil {
		t.Fatal("mixed live types accepted")
	}
	removed, err := PrepareRecordSorts(ctx, s, next, []Change{{Remove: "a"}, {Remove: "c"}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, removed.Delta.Root(), sortRootKey("en", "date")); err == nil {
		t.Fatal("empty sort root retained")
	}
	noop, err := PrepareRecordSorts(ctx, s, next, []Change{{Upsert: up("a", "3", analysis.SortNumber)}}, nil, opt, source)
	if err != nil || noop.Delta.Root() != next.Root() || len(noop.Files) != 0 {
		t.Fatal("noop emits columns")
	}
}
