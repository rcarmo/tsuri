package search_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

type recorder struct {
	f     search.Fetcher
	mu    sync.Mutex
	paths map[string]bool
}

func (r *recorder) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	r.mu.Lock()
	r.paths[p] = true
	r.mu.Unlock()
	return r.f.Fetch(ctx, p, limit)
}

// TestPrefixRouting checks TSURI-009.6 with one term per leaf.
func TestPrefixRouting(t *testing.T) {
	ctx := context.Background()
	var changes []build.Change
	for i, text := range []string{"heron hermit", "hero apple", "harbour zebra", "herring"} {
		key := fmt.Sprintf("d%d", i)
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body><p>`+text+`</p></body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Title: key, Extraction: e}})
	}
	sink := build.MemorySink{}
	plan, err := build.Prepare(ctx, state.New("routing", state.Options{LeafBytes: 1, Fanout: 2}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	sink["head.json"] = plan.Head
	leafOf := map[string]string{}
	for _, e := range plan.Candidate.Postings["en"] {
		if e.Low != e.High {
			t.Fatalf("fixture: leaf %s..%s holds several terms", e.Low, e.High)
		}
		leafOf[e.Low] = e.Descriptor().Path()
	}
	rec := &recorder{f: &search.MapFetcher{Files: sink}, paths: map[string]bool{}}
	eng, err := search.Open(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := eng.Search(ctx, "her*", "en")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rs {
		got[fmt.Sprintf("/d%d", r.DocID)] = true
	}
	// Reviewed: heron, hermit, hero and herring (key "her") start with "her".
	for _, u := range []string{"/d0", "/d1", "/d3"} {
		if !got[u] {
			t.Errorf("her* misses %s: %v", u, got)
		}
	}
	if got["/d2"] {
		t.Error("her* matched harbour")
	}
	for key, path := range leafOf {
		want := len(key) >= 3 && key[:3] == "her"
		if rec.paths[path] != want {
			t.Errorf("leaf of %q loaded %v, want %v", key, rec.paths[path], want)
		}
	}
}
