package build

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestRecordBucketsLocal(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	up := func(key, text string) *Upsert {
		ex, e := analysis.ExtractHTML(key, []byte("<html lang=en><body>"+text+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		return &Upsert{SourceKey: key, URL: "/" + key, Extraction: ex}
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 2}
	first, err := PrepareRecordBuckets(ctx, store, parent, []Change{{Upsert: up("a", "heron")}, {Upsert: up("b", "heron")}, {Upsert: up("c", "heron")}, {Upsert: up("d", "heron")}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = store.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	route := state.RecordRoute{Profile: "en", Field: "body", Term: "heron"}
	old, _, err := LoadRecordBucket(ctx, store, parent.Root(), route, 2, opt)
	if err != nil {
		t.Fatal(err)
	}
	second, err := PrepareRecordBuckets(ctx, store, parent, []Change{{Upsert: up("a", "heron heron")}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	if second.DocumentsLoaded != 2 || second.BucketsRebuilt != 1 {
		t.Fatalf("broad rebuild %+v", second)
	}
	next, _, err := store.CommitDelta(ctx, second.Delta)
	if err != nil {
		t.Fatal(err)
	}
	untouched, _, err := LoadRecordBucket(ctx, store, next.Root(), route, 2, opt)
	if err != nil || untouched.Blocks[0].Descriptor != old.Blocks[0].Descriptor {
		t.Fatal("unaffected bucket changed")
	}
	changed, _, err := LoadRecordBucket(ctx, store, next.Root(), route, 0, opt)
	if err != nil || len(changed.Blocks) != 1 {
		t.Fatal(err)
	}
	docs, _, err := loadRecordRouteRange(ctx, store, next.Root(), route, nil, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	term, err := recordRouteTerm(docs, route)
	if err != nil {
		t.Fatal(err)
	}
	full, err := index.PartitionPostings(analysis.AnalyserVersion, "en", term, opt.LeafBytes, opt.DocsPerLeaf)
	if err != nil || full[0].Descriptor != changed.Blocks[0].Descriptor {
		t.Fatal("bucket differs from full partition")
	}
	no, err := PrepareRecordBuckets(ctx, store, next, []Change{{Upsert: up("a", "heron heron")}}, nil, opt)
	if err != nil || no.Delta.Root() != next.Root() || no.DocumentsLoaded != 0 || len(no.Files) != 0 {
		t.Fatalf("noop %+v %v", no, err)
	}
	remove, err := PrepareRecordBuckets(ctx, store, next, []Change{{Remove: "a"}, {Remove: "b"}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = LoadRecordBucket(ctx, store, remove.Delta.Root(), route, 0, opt); err == nil {
		t.Fatal("empty bucket retained")
	}
	ids, cost, err := store.MembersRange(ctx, parent.Root(), route, 2, 3)
	if err != nil || len(ids) != 2 || cost.NodesRead > 30 {
		t.Fatalf("range %v %+v %v", ids, cost, err)
	}
}
