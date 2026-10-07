package build

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestRecordTermsPreparation(t *testing.T) {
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
		return &Upsert{SourceKey: key, URL: "/" + key, Title: "Title", Extraction: ex}
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 1, Fanout: 2}
	first, err := PrepareRecordTerms(ctx, store, parent, []Change{{Upsert: up("a", "heron fishing")}, {Upsert: up("b", "heron river")}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = store.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	route := state.RecordRoute{Profile: "en", Field: "body", Term: "heron"}
	old, _, err := LoadRecordTerm(ctx, store, parent.Root(), route, opt)
	if err != nil || len(old.Blocks) != 2 {
		t.Fatalf("old blocks %v", err)
	}
	second, err := PrepareRecordTerms(ctx, store, parent, []Change{{Upsert: up("a", "heron heron marsh")}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	next, _, err := store.CommitDelta(ctx, second.Delta)
	if err != nil {
		t.Fatal(err)
	}
	current, _, err := LoadRecordTerm(ctx, store, next.Root(), route, opt)
	if err != nil || len(current.Blocks) != 2 || current.Blocks[1].Descriptor != old.Blocks[1].Descriptor || current.Blocks[0].Descriptor == old.Blocks[0].Descriptor {
		t.Fatalf("block reuse %v", err)
	}
	docs, _, err := LoadRecordRoute(ctx, store, next.Root(), route, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected := []index.Analysed{}
	for _, d := range docs {
		for _, f := range d.Fields {
			if f.Name == route.Field {
				selected = append(selected, index.Analysed{ID: d.ID, Analysis: f.Analysis})
			}
		}
	}
	postings, err := index.Postings(selected)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, term := range postings {
		if term.Key == route.Term {
			full, e := index.AssemblePostingsIncremental(analysis.AnalyserVersion, route.Profile, term, opt, nil)
			if e != nil || full.Tree.Root != current.Tree.Root {
				t.Fatal("routed tree differs from full construction")
			}
			found = true
		}
	}
	if !found {
		t.Fatal("term absent")
	}
	if _, _, err = LoadRecordTerm(ctx, store, next.Root(), state.RecordRoute{Profile: "en", Field: "body", Term: "fish"}, opt); err == nil {
		t.Fatal("obsolete term checkpoint retained")
	}
	// River is unrelated to the changed document and its checkpoint must survive.
	river := state.RecordRoute{Profile: "en", Field: "body", Term: "river"}
	before, _, err := LoadRecordTerm(ctx, store, parent.Root(), river, opt)
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := LoadRecordTerm(ctx, store, next.Root(), river, opt)
	if err != nil || before.Tree.Root != after.Tree.Root {
		t.Fatal("unrelated term rebuilt")
	}
	noop, err := PrepareRecordTerms(ctx, store, next, []Change{{Upsert: up("a", "heron heron marsh")}}, nil, opt)
	if err != nil || noop.Delta.Root() != next.Root() || len(noop.Files) != 0 || noop.TermsRebuilt != 0 {
		t.Fatalf("noop %+v %v", noop, err)
	}
	if _, err = PrepareRecordTerms(ctx, store, next, nil, nil, index.Options{LeafBytes: 8192, DocsPerLeaf: 1, Fanout: 2}); err == nil {
		t.Fatal("options change bypassed migration")
	}
}

func TestRecordTermsCorruptCheckpoint(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	u := &Upsert{SourceKey: "a", URL: "/a", Extraction: ex}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 1, Fanout: 2}
	first, err := PrepareRecordTerms(ctx, store, parent, []Change{{Upsert: u}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = store.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	route := state.RecordRoute{Profile: "en", Field: "body", Term: "heron"}
	c, _, err := LoadRecordTerm(ctx, store, parent.Root(), route, opt)
	if err != nil {
		t.Fatal(err)
	}
	c.Blocks[0].Stored[0] ^= 1
	bytes, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	broken, _, err := store.PrepareDelta(ctx, parent, []state.RecordChange{{Key: termRecordKey(route), Value: bytes}})
	if err != nil {
		t.Fatal(err)
	}
	corrupt, _, err := store.CommitDelta(ctx, broken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PrepareRecordTerms(ctx, store, corrupt, []Change{{Remove: "a"}}, nil, opt); err == nil {
		t.Fatal("corrupt checkpoint accepted on removal")
	}
	// Removing the last occurrence from an intact root removes its checkpoint.
	last, err := PrepareRecordTerms(ctx, store, parent, []Change{{Remove: "a"}}, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = LoadRecordTerm(ctx, store, last.Delta.Root(), route, opt); !errors.Is(err, state.ErrRecordMissing) {
		t.Fatalf("last term %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = PrepareRecordTerms(cancelled, store, parent, []Change{{Remove: "a"}}, nil, opt); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel %v", err)
	}
}
