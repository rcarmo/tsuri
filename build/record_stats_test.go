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

func TestRecordStatsDelta(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	up := func(k, lang, body string) *Upsert {
		ex, e := analysis.ExtractHTML(k, []byte("<html lang="+lang+"><body>"+body+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		return &Upsert{SourceKey: k, URL: "/" + k, Extraction: ex}
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	a := up("a", "en", "heron river")
	b := up("b", "en", "heron")
	first, err := PrepareRecordStats(ctx, s, parent, []Change{{Upsert: a}, {Upsert: b}}, nil, opt, source)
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
	check := func(root, profile, field string, docs uint32, words uint64) {
		data, _, e := s.Get(ctx, root, fieldStatsKey(profile, field))
		if e != nil {
			t.Fatal(e)
		}
		var stat RecordFieldStats
		if e = json.Unmarshal(data, &stat); e != nil || stat.Documents != docs || stat.TotalWords != words {
			t.Fatalf("stats %+v want %d/%d %v", stat, docs, words, e)
		}
	}
	check(parent.Root(), "en", "body", 2, 3)
	check(parent.Root(), "en", "title", 2, 0)
	moved := up("a", "pt", "garça pesca lago")
	second, err := PrepareRecordStats(ctx, s, parent, []Change{{Upsert: moved}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range second.Files {
		files[p] = b
	}
	next, _, err := s.CommitDelta(ctx, second.Delta)
	if err != nil {
		t.Fatal(err)
	}
	check(next.Root(), "en", "body", 1, 1)
	check(next.Root(), "pt", "body", 1, 3)
	check(next.Root(), "pt", "title", 1, 0)
	data, _, err := s.Get(ctx, next.Root(), fieldStatsBucketKey("pt", "body", 0))
	if err != nil {
		t.Fatal(err)
	}
	var bucket RecordStatsBucket
	if err = json.Unmarshal(data, &bucket); err != nil {
		t.Fatal(err)
	}
	r, err := format.DecodeRecord(bucket.Entry.Descriptor(), files[bucket.Entry.Descriptor().Path()])
	if err != nil {
		t.Fatal(err)
	}
	leaf := r.(*format.QueryStats)
	if len(leaf.WordCounts) != 1 || leaf.WordCounts[0] != 3 {
		t.Fatalf("lengths %+v", leaf)
	}
	noop, err := PrepareRecordStats(ctx, s, next, []Change{{Upsert: moved}}, nil, opt, source)
	if err != nil || noop.Delta.Root() != next.Root() || len(noop.Files) != 0 {
		t.Fatal("noop changed stats")
	}
	removed, err := PrepareRecordStats(ctx, s, next, []Change{{Remove: "a"}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, removed.Delta.Root(), fieldStatsKey("pt", "body")); err == nil {
		t.Fatal("empty field retained")
	}
}
