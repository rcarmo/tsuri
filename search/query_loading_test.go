package search

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func loadingGeneration(t *testing.T) (map[string][]byte, map[uint32]string) {
	t.Helper()
	var changes []build.Change
	for _, key := range []string{"a", "b", "c"} {
		tag := "keep"
		if key != "a" {
			tag = "drop"
		}
		ex, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body data-tsuri-filter="tag:`+tag+`"><p>Salmon swim salmon</p></body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Extraction: ex}})
	}
	sink := build.MemorySink{}
	plan, err := build.Prepare(context.Background(), state.New("loading", state.Options{LeafBytes: 1, Fanout: 2, DocsPerLeaf: 1}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	sink["head.json"] = plan.Head
	paths := map[uint32]string{}

	eng, err := Open(context.Background(), &MapFetcher{Files: sink})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := eng.Search(context.Background(), "salmon", "en")
	if err != nil || len(rs) != 3 {
		t.Fatalf("fixture results: %v %v", rs, err)
	}
	eng.begin()
	for _, res := range rs {
		id := res.DocID
		lang, _ := eng.manifest.Language("en")
		_, d, err := eng.route(context.Background(), *lang.QueryStats, index.DocKey(id), tree{leaf: format.KindQueryStats, profile: "en"})
		if err != nil {
			t.Fatal(err)
		}
		paths[id] = d.Path()
	}
	eng.end(nil)
	return sink, paths
}

func TestQueryLoadingFiltersBeforeValues(t *testing.T) {
	files, paths := loadingGeneration(t)
	ctx := context.Background()
	base, err := Open(ctx, &MapFetcher{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	all, err := base.Search(ctx, `"salmon swim" salmon*`, "en")
	if err != nil || len(all) != 3 {
		t.Fatalf("baseline: %v %v", all, err)
	}
	wantScore := math.Log(1+0.5/3.5) * (2 + 2*(K1+1)/(2+K1))
	if math.Abs(all[0].Score-wantScore) > 1e-12 || !reflect.DeepEqual(all[0].Positions, []uint32{0, 1, 2}) {
		t.Fatalf("complete DF and phrase score: %+v, want %g", all[0], wantScore)
	}
	for _, text := range []string{"salmon", "sal*", `"salmon swim" salmon*`, ""} {
		t.Run(text, func(t *testing.T) {
			fetch := &MapFetcher{Files: files}
			eng, err := Open(ctx, fetch)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := eng.Query(ctx, Request{Text: text, Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"keep", "drop"}, All: []string{"keep"}, None: []string{"drop"}}}, Facets: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Results) != 1 || resp.Results[0].DocID != 0 || resp.Results[0].URL != "" {
				t.Fatalf("results: %+v", resp.Results)
			}
			if !reflect.DeepEqual(resp.Facets, map[string]map[string]int{"tag": {"keep": 1, "drop": 0}}) {
				t.Fatalf("facets: %v", resp.Facets)
			}
			if text == `"salmon swim" salmon*` && (resp.Results[0].Score != all[0].Score || !reflect.DeepEqual(resp.Results[0].Positions, all[0].Positions)) {
				t.Fatal("filter changed score or phrase positions")
			}
			for id, p := range paths {
				if id != resp.Results[0].DocID && fetch.Fetched(p) != 0 {
					t.Errorf("excluded document %d values fetched", id)
				}
			}
		})
	}
}

func TestQueryLoadingStreamsRuns(t *testing.T) {
	// Many surfaces can share a position. The counted hit remains one, so
	// allocations must not grow to materialise all expanded occurrences.
	tp := &format.TermPostings{Key: "salmon"}
	d := format.DocPosting{DocDelta: 7, WordCount: 10}
	for i := 0; i < 1024; i++ {
		tp.Surfaces = append(tp.Surfaces, fmt.Sprintf("salmon%d", i))
		d.Runs = append(d.Runs, format.Run{Weight: 24, Surface: uint32(i), Positions: []uint32{0, 2}})
	}
	tp.Docs = []format.DocPosting{d}
	leaf := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{*tp}}
	if err := leaf.Validate(); err != nil {
		t.Fatal(err)
	}
	m := &matcher{terms: map[string]*format.TermPostings{"salmon": tp}}
	w := analysis.QueryWord{Terms: []analysis.Term{{Key: "salmon"}}}
	allocs := testing.AllocsPerRun(10, func() {
		h := hits{}
		if err := m.exact(context.Background(), w, h); err != nil {
			t.Fatal(err)
		}
		x, ok := h[7].lookup(2)
		if len(h[7]) != 2 || !ok || x.value != 24 {
			t.Fatal(h)
		}
	})
	if allocs > 8 {
		t.Fatalf("matching allocated %.0f objects for two counted positions; want <=8", allocs)
	}
}

func TestQueryLoadingEmptyAndNegatedSelections(t *testing.T) {
	files, paths := loadingGeneration(t)
	for _, tc := range []struct {
		name, text string
		filters    []Filter
		want       []string
	}{
		{"unknown positive", "salmon", []Filter{{Field: "tag", All: []string{"missing"}}}, nil},
		{"unknown filter only", "", []Filter{{Field: "missing", Any: []string{"keep"}}}, nil},
		{"negation only", "", []Filter{{Field: "tag", None: []string{"drop"}}}, nil},
		{"text negation", "salmon", []Filter{{Field: "tag", None: []string{"drop"}}}, []string{"/a"}},
		{"contradiction", "", []Filter{{Field: "tag", All: []string{"keep"}, None: []string{"keep"}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &MapFetcher{Files: files}
			eng, err := Open(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := eng.Query(context.Background(), Request{Text: tc.text, Profile: "en", Filters: tc.filters})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range resp.Results {
				got = append(got, "/"+string(rune('a'+r.DocID)))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("URLs %v, want %v", got, tc.want)
			}
			surviving := map[uint32]bool{}
			for _, r := range resp.Results {
				surviving[r.DocID] = true
			}
			for id, p := range paths {
				if !surviving[id] && f.Fetched(p) != 0 {
					t.Errorf("excluded values loaded: %d", id)
				}
			}
		})
	}
}

func TestQueryLoadingValueFailureDoesNotCache(t *testing.T) {
	files, paths := loadingGeneration(t)
	ctx := context.Background()
	f := &MapFetcher{Files: files}
	eng, err := Open(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	// The registry assigns IDs in source-key order in this fixture.
	p := paths[0]
	saved := files[p]
	delete(files, p)
	req := Request{Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"keep"}}}}
	resp, err := eng.Query(ctx, req)
	if err == nil || len(resp.Results) != 0 {
		t.Fatalf("missing selected values: %v %v", resp, err)
	}
	if len(eng.cache) != 0 || eng.pending != nil {
		t.Fatal("failed query admitted objects")
	}
	files[p] = saved
	resp, err = eng.Query(ctx, req)
	if err != nil || len(resp.Results) != 1 {
		t.Fatalf("retry: %v %v", resp, err)
	}
}

func TestQueryLoadingRunSemantics(t *testing.T) {
	tp := &format.TermPostings{Key: "salmon", Surfaces: []string{"salmon", "salmón"}, Docs: []format.DocPosting{
		{DocDelta: 2, WordCount: 8, Runs: []format.Run{
			{Weight: 12, Positions: []uint32{0, 3}},
			{Weight: 24, Positions: []uint32{3, 2}},
			{Weight: 96, Flags: format.VariantFlag, Surface: 1, Positions: []uint32{0, 3, 2}},
		}},
		{DocDelta: 9, WordCount: 8, Runs: []format.Run{{Weight: 24, Positions: []uint32{1, 3}}}},
	}}
	leaf := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{*tp}}
	if err := leaf.Validate(); err != nil {
		t.Fatal(err)
	}
	m := &matcher{terms: map[string]*format.TermPostings{"salmon": tp}}
	h := hits{}
	if err := m.exact(context.Background(), analysis.QueryWord{Terms: []analysis.Term{{Key: "salmon"}}}, h); err != nil {
		t.Fatal(err)
	}
	want := hits{
		2:  {{position: 0, value: 12}, {position: 3, value: 24}, {position: 5, value: 24}},
		11: {{position: 1, value: 24}, {position: 4, value: 24}},
	}
	if !reflect.DeepEqual(h, want) {
		t.Fatalf("hits: %v, want %v", h, want)
	}
}
