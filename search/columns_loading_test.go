package search

import (
	"context"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func TestColumnsLoadOnlyRequestedData(t *testing.T) {
	ctx := context.Background()
	var changes []build.Change
	for _, page := range []struct{ key, html string }{
		{"a", `<html lang="en"><body><p data-tsuri-filter="tag:fish" data-tsuri-sort="rank:2">Salmon swim</p><span data-tsuri-sort="other:z"></span></body></html>`},
		{"b", `<html lang="en"><body><p data-tsuri-filter="tag:fish" data-tsuri-sort="rank:1">Salmon swim</p><span data-tsuri-sort="other:a"></span></body></html>`},
	} {
		ext, err := analysis.ExtractHTML(page.key, []byte(page.html))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: page.key, URL: "/" + page.key, Extraction: ext}})
	}
	files := build.MemorySink{}
	p, err := build.Prepare(ctx, state.New("columns-loading", state.Options{DocsPerLeaf: 1, Fanout: 2}), changes, files)
	if err != nil {
		t.Fatal(err)
	}
	files["head.json"] = p.Head
	fetch := &MapFetcher{Files: files}
	e, err := Open(ctx, fetch)
	if err != nil {
		t.Fatal(err)
	}
	kinds := func() map[format.Kind]int {
		t.Helper()
		counts := map[format.Kind]int{}
		for _, path := range fetch.Requests {
			if !strings.HasSuffix(path, ".cbor.gz") {
				continue
			}
			size := p.Candidate.Inventory[path]
			// Descriptors are available through the candidate's verified inventory
			// only for size; resolve the kind from records retained by this engine.
			for _, c := range e.cache {
				if c.desc.Path() == path && c.desc.StoredSize == size {
					counts[c.desc.Kind]++
				}
			}
		}
		return counts
	}
	fetch.Requests = nil
	results, err := e.Search(ctx, "salmon", "en")
	if err != nil || len(results) != 2 {
		t.Fatalf("query: %v %v", results, err)
	}
	got := kinds()
	if got[format.KindQueryValues] != 2 || got[format.KindFragmentRefs] != 0 || got[format.KindFragment] != 0 || got[format.KindSortValues] != 0 {
		t.Fatalf("unsorted fetches: %v", got)
	}
	fetch.Requests = nil
	sorted, err := e.Query(ctx, Request{Text: "salmon", Profile: "en", Sort: &Sort{Field: "rank"}, Facets: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(sorted.Results) != 2 || sorted.Results[0].URL != "/b" || sorted.Facets["tag"]["fish"] != 2 {
		t.Fatalf("sorted/facets: %+v", sorted)
	}
	got = kinds()
	if got[format.KindSortValues] != 2 || got[format.KindFragmentRefs] != 0 || got[format.KindFragment] != 0 {
		t.Fatalf("sort fetches: %v", got)
	}
	for _, c := range e.cache {
		if s, ok := c.rec.(*format.SortValues); ok && s.Field != "rank" {
			t.Fatal("unrequested sort field loaded")
		}
	}
	fetch.Requests = nil
	f, err := e.Fragment(ctx, results[0])
	if err != nil || f.URL != results[0].URL {
		t.Fatalf("fragment: %v %v", f, err)
	}
	got = kinds()
	if got[format.KindFragmentRefs] != 1 || got[format.KindFragment] != 1 || got[format.KindQueryValues] != 0 || got[format.KindSortValues] != 0 {
		t.Fatalf("data fetches: %v", got)
	}
}
