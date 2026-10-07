package build

import (
	"context"
	"encoding/json"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestRecordWrappersDelta(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	up := func(k, text string) *Upsert {
		ex, e := analysis.ExtractHTML(k, []byte("<html lang=en><body>"+text+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		return &Upsert{SourceKey: k, URL: "/" + k, Extraction: ex}
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	first, err := PrepareRecordWrappers(ctx, store, parent, []Change{{Upsert: up("a", "heron")}, {Upsert: up("b", "heron")}, {Upsert: up("c", "heron")}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range first.Files {
		files[p] = b
	}
	parent, _, err = store.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	second, err := PrepareRecordWrappers(ctx, store, parent, []Change{{Remove: "a"}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range second.Files {
		files[p] = b
	}
	next, _, err := store.CommitDelta(ctx, second.Delta)
	if err != nil {
		t.Fatal(err)
	}
	route := state.RecordRoute{Profile: "en", Field: "body", Term: "heron"}
	data, _, err := store.Get(ctx, next.Root(), wrapperKey(route))
	if err != nil {
		t.Fatal(err)
	}
	var w RecordWrapper
	if err = json.Unmarshal(data, &w); err != nil || w.DF != 2 {
		t.Fatalf("DF %+v %v", w, err)
	}
	r, err := format.DecodeRecord(w.Root, files[w.Root.Path()])
	if err != nil || r.(*format.PostingsRoot).DF != 2 {
		t.Fatal("wrapper invalid")
	}
	// Rebuild the fixed-radix tree from all current canonical bucket blocks.
	entries := map[uint32]*format.DirEntry{}
	for _, low := range []uint32{0, 2} {
		bucket, _, e := LoadRecordBucket(ctx, store, next.Root(), route, low, opt)
		if e != nil {
			t.Fatal(e)
		}
		for _, block := range bucket.Blocks {
			d := block.Descriptor
			entry := format.DirEntry{Low: index.DocKey(block.Low), High: index.DocKey(block.High), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
			entries[block.Low] = &entry
		}
	}
	full, err := index.UpdateNumericDirectory(ctx, format.Descriptor{}, entries, opt.Fanout, source)
	if err != nil || full.Root != w.Directory {
		t.Fatal("directory differs from full radix construction")
	}
	noop, err := PrepareRecordWrappers(ctx, store, next, nil, nil, opt, source)
	if err != nil || noop.Delta.Root() != next.Root() || len(noop.Files) != 0 {
		t.Fatal("noop changes root")
	}
	last, err := PrepareRecordWrappers(ctx, store, next, []Change{{Remove: "b"}, {Remove: "c"}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.Get(ctx, last.Delta.Root(), wrapperKey(route)); err == nil {
		t.Fatal("empty wrapper retained")
	}
}
