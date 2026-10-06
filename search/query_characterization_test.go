package search

import (
	"context"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func TestQueryCharacterizationEmptyAndFilterOnly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		req    Request
		urls   []string
		facets map[string]map[string]int
	}{
		{"missing", Request{Text: "salmon", Profile: "missing"}, nil, nil},
		{"missing-facets", Request{Text: "salmon", Profile: "missing", Facets: true}, nil, map[string]map[string]int{}},
		{"negative-only", Request{Profile: "en", Filters: []Filter{{Field: "tag", None: []string{"drop"}}}, Facets: true}, nil, map[string]map[string]int{"tag": {"drop": 0, "keep": 0}}},
		{"selected", Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"keep"}}}, Facets: true}, []string{"/a"}, map[string]map[string]int{"tag": {"drop": 0, "keep": 1}}},
		{"all", Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"drop", "keep"}}}}, []string{"/a", "/b", "/c"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, _ := loadingGeneration(t)
			e, err := Open(context.Background(), &MapFetcher{Files: files})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := e.Query(context.Background(), tc.req)
			if err != nil {
				t.Fatal(err)
			}
			var urls []string
			for _, r := range resp.Results {
				resolved, err := e.ResolveReference(context.Background(), r.Reference())
				if err != nil {
					t.Fatal(err)
				}
				urls = append(urls, resolved.URL)
				if r.Score != 0 || len(r.Positions) != 0 || len(r.Weights) != 0 || r.generation != e.head.Manifest.Digest {
					t.Fatalf("result %+v", r)
				}
			}
			if !reflect.DeepEqual(urls, tc.urls) || !reflect.DeepEqual(resp.Facets, tc.facets) {
				t.Fatalf("got %+v want urls=%v facets=%v", resp, tc.urls, tc.facets)
			}
			if len(tc.urls) == 0 && resp.Results != nil {
				t.Fatal("empty results must be nil")
			}
			if e.request != nil || e.pending != nil {
				t.Fatal("transaction not ended")
			}
			counts, err := e.FilterValues(context.Background(), "en")
			if err != nil || !reflect.DeepEqual(counts, map[string]map[string]int{"tag": {"drop": 2, "keep": 1}}) {
				t.Fatalf("FilterValues %v %v", counts, err)
			}
			counts, err = e.FilterValues(context.Background(), "missing")
			if err != nil || counts == nil || len(counts) != 0 || e.request != nil || e.pending != nil {
				t.Fatalf("missing FilterValues %v %v", counts, err)
			}
		})
	}
}

func TestQueryCharacterizationTextHydration(t *testing.T) {
	files, paths := loadingGeneration(t)
	fetch := &MapFetcher{Files: files}
	e, err := Open(context.Background(), fetch)
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Text: "salmon", Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"keep"}}}, Facets: true}
	resp, err := e.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 {
		t.Fatal(resp)
	}
	r := resp.Results[0]
	if r.URL != "" || r.DocID != 0 || r.Score <= 0 || !reflect.DeepEqual(r.Positions, []uint32{0, 2}) || !reflect.DeepEqual(r.Weights, []float64{24, 24}) || r.wordCount != 3 || r.profile != "en" {
		t.Fatalf("result %+v", r)
	}
	if !reflect.DeepEqual(resp.Facets, map[string]map[string]int{"tag": {"drop": 0, "keep": 1}}) {
		t.Fatal(resp.Facets)
	}
	for id, p := range paths {
		if id != r.DocID && fetch.Fetched(p) != 0 {
			t.Errorf("excluded values loaded %s", p)
		}
	}
	if e.request != nil || e.pending != nil || len(e.cache) == 0 {
		t.Fatal("successful query did not commit")
	}
	if req.Filters[0].Any[0] != "keep" || req.Profile != "en" || req.Text != "salmon" {
		t.Fatal("input changed")
	}
}

func TestQueryCharacterizationLateFacetFailure(t *testing.T) {
	for _, allValues := range []bool{false, true} {
		files, valuePaths := loadingGeneration(t)
		fetch := &MapFetcher{Files: files}
		e, err := Open(context.Background(), fetch)
		if err != nil {
			t.Fatal(err)
		}
		// Inspect encoded routing without seeding the engine's decoded cache.
		lang, _ := e.manifest.Language("en")
		if lang.Filters == nil {
			t.Fatal("no filters")
		}
		d := *lang.Filters
		for depth := 0; d.Kind == format.KindDirectory && depth < 20; depth++ {
			rec, err := format.DecodeRecord(d, files[d.Path()])
			if err != nil {
				t.Fatal(err)
			}
			d = rec.(*format.Directory).Entries[0].Descriptor()
		}
		if d.Kind != format.KindFilters {
			t.Fatal("no filter leaf")
		}
		badPath := d.Path()
		files[badPath] = []byte("bad")
		if allValues {
			counts, err := e.FilterValues(context.Background(), "en")
			if counts != nil || err == nil {
				t.Fatalf("counts %v error %v", counts, err)
			}
		} else {
			resp, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en", Facets: true})
			if err == nil || !reflect.DeepEqual(resp, Response{}) {
				t.Fatalf("partial response %+v %v", resp, err)
			}
			valueReads := 0
			for _, p := range valuePaths {
				valueReads += fetch.Fetched(p)
			}
			if valueReads != 0 {
				t.Fatal("compact query loaded display values before facet failure")
			}
		}
		if e.request != nil || e.pending != nil || len(e.cache) != 0 {
			t.Fatalf("failure admitted cache: request=%p pending=%d resident=%d", e.request, len(e.pending), len(e.cache))
		}
		if fetch.Fetched(badPath) != 1 {
			t.Fatal("corrupt leaf not requested exactly once")
		}
	}
}

func TestQueryCharacterizationRefreshBeforeBegin(t *testing.T) {
	for _, allValues := range []bool{false, true} {
		files, _ := loadingGeneration(t)
		now := time.Unix(100, 0)
		e, err := OpenWith(context.Background(), &MapFetcher{Files: files}, Options{SnapshotLifetime: time.Second, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		e.begin()
		request, transition := e.request, e.transition
		files["head.json"] = []byte("{")
		now = now.Add(2 * time.Second)
		if allValues {
			counts, err := e.FilterValues(context.Background(), "en")
			if counts != nil || err == nil {
				t.Fatalf("refresh counts %v %v", counts, err)
			}
		} else {
			resp, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en"})
			if err == nil || !reflect.DeepEqual(resp, Response{}) {
				t.Fatalf("refresh response %+v %v", resp, err)
			}
		}
		if e.request != request || e.transition != transition || e.pending == nil {
			t.Fatal("failed refresh began or ended transaction")
		}
		e.end(nil)
	}
}
