package build

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// A-SC026-025: handwritten hot membership; compare wrapper closure, not full
// lexical packing (incremental lexical ranges are deliberately persistent).
func TestPublicHotEmissionAndFullParity(t *testing.T) {
	changes := []Change{upsert(t, "a", "en", []string{"heron", "heron"}), upsert(t, "b", "en", []string{"heron"}), upsert(t, "c", "en", []string{"heron"})}
	sink := MemorySink{}
	p, err := Prepare(context.Background(), state.New("public-hot", state.Options{LeafBytes: 1, DocsPerLeaf: 2, Fanout: 2}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	if p.Candidate.Options.PostingsLayout != state.HotPostingsLayout {
		t.Fatal("new generation has no pinned hot layout")
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil || m.Schema != format.QueryManifestSchema {
		t.Fatalf("public hot schema %v: %v", m, err)
	}
	entry := p.Candidate.Postings["en"][""]
	if entry.Kind != format.KindPostingsRoot || entry.Low != "heron" || entry.High != "heron" {
		t.Fatalf("hot entry %+v", entry)
	}
	var docs []index.Document
	for id, d := range p.Candidate.Docs {
		docs = append(docs, index.Document{ID: id, URL: d.URL, Title: d.Title, Extraction: d.Extraction})
	}
	full, err := index.Build(docs, index.Options{Lineage: "public-hot", Revision: p.Revision, LeafBytes: 1, DocsPerLeaf: 2, Fanout: 2})
	if err != nil {
		t.Fatal(err)
	}
	rootRecord, err := format.DecodeRecord(full.Manifest.Languages[0].Postings, full.Files[full.Manifest.Languages[0].Postings.Path()])
	if err != nil {
		t.Fatal(err)
	}
	entries := rootRecord.(*format.Directory).Entries
	if len(entries) != 1 || entries[0] != entry {
		t.Fatalf("full/incremental hot identity differs: %+v / %+v", entries, entry)
	}
	sink["head.json"] = p.Head
	paths, err := search.Verify(context.Background(), &search.MapFetcher{Files: sink})
	if err != nil || len(paths) != len(p.Candidate.Inventory)+1 {
		t.Fatalf("complete public closure paths=%d inventory=%d: %v", len(paths), len(p.Candidate.Inventory), err)
	}
	engine, err := search.OpenWith(context.Background(), &search.MapFetcher{Files: sink}, search.Options{CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		query string
		count int
	}{{"heron", 3}, {"hero*", 3}, {`"heron heron"`, 1}} {
		results, err := engine.Search(context.Background(), test.query, "en")
		if err != nil || len(results) != test.count {
			t.Fatalf("hot query %q results=%d want%d: %v", test.query, len(results), test.count, err)
		}
	}
	before := p.Candidate.Clone()
	noop, err := Prepare(context.Background(), p.Candidate, changes, MemorySink{})
	if err != nil || !noop.Unchanged || !reflect.DeepEqual(before, p.Candidate) {
		t.Fatalf("v3 no-op/ownership: %v", err)
	}
}
