package search

import (
	"context"
	"testing"
)

func TestFilterOnlyQueryStatsAvoidLazyValues(t *testing.T) {
	files, _ := loadingGeneration(t)
	ctx := context.Background()
	f := &MapFetcher{Files: files}
	e, err := Open(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	l, _ := e.manifest.Language("en")
	// Removing the whole lazy root proves filter-only matching does not read it.
	saved := files[l.QueryValues.Path()]
	delete(files, l.QueryValues.Path())
	req := Request{Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"keep"}}}, Facets: true, Page: &Page{Limit: 1}}
	resp, err := e.Query(ctx, req)
	if err != nil || resp.Total != 1 || len(resp.Results) != 1 {
		t.Fatalf("query %v %v", resp, err)
	}
	if resp.Results[0].URL != "" {
		t.Fatal("eager URL")
	}
	if f.Fetched(l.QueryValues.Path()) != 0 || f.Fetched(l.FragmentRefs.Path()) != 0 {
		t.Fatal("loaded lazy root")
	}
	if f.Fetched(l.QueryStats.Path()) == 0 {
		t.Fatal("no stats read")
	}
	if _, _, err := e.Data(ctx, resp.Results[0].Reference()); err == nil {
		t.Fatal("lazy data ignored missing page values")
	}
	files[l.QueryValues.Path()] = saved
	if _, _, err := e.Data(ctx, resp.Results[0].Reference()); err != nil {
		t.Fatal(err)
	}
	paths, err := e.verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range paths {
		if p == l.QueryStats.Path() {
			found = true
		}
	}
	if !found {
		t.Fatal("verify omitted stats root")
	}
}
