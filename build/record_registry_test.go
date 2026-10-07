package build

import (
	"context"
	"encoding/json"
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"reflect"
	"testing"
)

func TestRecordRegistryDelta(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	up := func(key, lang string, sorted bool) *Upsert {
		ex, e := analysis.ExtractHTML(key, []byte("<html lang="+lang+"><body>heron</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		if sorted {
			ex.Fields = &analysis.Fields{Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "1"}}}
		}
		return &Upsert{SourceKey: key, URL: "/" + key, Title: "Title", Extraction: ex}
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	p, err := PrepareRecordGeneration(ctx, s, parent, []Change{{Upsert: up("a", "en", true)}, {Upsert: up("b", "pt", false)}}, nil, opt, "registry", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Poison an unrelated bucket-like key: a registry refresh must not enumerate it.
	p.Delta, _, err = s.ExtendDelta(ctx, p.Delta, []state.RecordChange{{Key: "field-stats/not-hex/ignored/00000001", Value: []byte("bad")}, {Key: "sort-counts/zz", Value: []byte("bad")}})
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = s.CommitDelta(ctx, p.Delta)
	if err != nil {
		t.Fatal(err)
	}
	files := p.Files
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	next, err := PrepareRecordGeneration(ctx, s, parent, []Change{{Remove: "a"}}, nil, opt, "registry", source)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Get(ctx, next.Delta.Root(), "generation/current")
	if err != nil {
		t.Fatal(err)
	}
	var current recordGenerationState
	if err = json.Unmarshal(b, &current); err != nil {
		t.Fatal(err)
	}
	if len(current.Manifest.Languages) != 1 || current.Manifest.Languages[0].Profile != "pt" || len(current.Manifest.Sorts) != 0 {
		t.Fatalf("registry %+v", current.Manifest)
	}
	var prior recordGenerationState
	b, _, err = s.Get(ctx, parent.Root(), "generation/current")
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(b, &prior)
	if !reflect.DeepEqual(prior.Manifest.Languages[1], current.Manifest.Languages[0]) {
		t.Fatal("untouched profile changed")
	}
}

func TestRecordGenerationRejectsInconsistentPrior(t *testing.T) {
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
	options := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	change := Change{Upsert: &Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}
	plan, err := PrepareRecordGeneration(ctx, store, parent, []Change{change}, nil, options, "audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := store.Get(ctx, plan.Delta.Root(), "generation/current")
	if err != nil {
		t.Fatal(err)
	}
	var prior recordGenerationState
	if err = json.Unmarshal(b, &prior); err != nil {
		t.Fatal(err)
	}
	prior.Manifest.Revision++
	b, err = json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	delta, _, err := store.ExtendDelta(ctx, plan.Delta, []state.RecordChange{{Key: "generation/current", Value: b}})
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = store.CommitDelta(ctx, delta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PrepareRecordGeneration(ctx, store, parent, []Change{change}, nil, options, "audit", nil); err == nil {
		t.Fatal("inconsistent prior generation reused")
	}
}
