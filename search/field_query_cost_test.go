package search

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

func BenchmarkFieldQuery10k(b *testing.B) {
	ctx := context.Background()
	sink := build.MemorySink{}
	extraction, err := analysis.ExtractHTML("fixture", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	if err != nil {
		b.Fatal(err)
	}
	changes := make([]build.Change, 10000)
	for i := range changes {
		changes[i] = build.Change{Upsert: &build.Upsert{SourceKey: fmt.Sprintf("doc-%05d", i), URL: fmt.Sprintf("/%d", i), Title: "heron title", Extraction: extraction}}
	}
	p, err := build.Prepare(ctx, state.New("field-query-cost", state.Options{}), changes, sink, build.WithSearchableFields(nil))
	if err != nil {
		b.Fatal(err)
	}
	sink["head.json"] = p.Head
	e, err := Open(ctx, &MapFetcher{Files: sink})
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		page *Page
	}{{"all", nil}, {"page20", &Page{Limit: 20}}} {
		b.Run(tc.name, func(b *testing.B) {
			request := Request{Text: "heron", Profile: "en", Page: tc.page}
			warm, err := e.Query(ctx, request)
			if err != nil || warm.Total != 10000 {
				b.Fatalf("warm: %d %v", warm.Total, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				response, err := e.Query(ctx, request)
				if err != nil || response.Total != 10000 || (tc.page != nil && len(response.Results) != 20) {
					b.Fatalf("field query: total%d results%d %v", response.Total, len(response.Results), err)
				}
				for _, hit := range response.Results {
					if hit.URL != "" || len(hit.Locations) != 2 {
						b.Fatal("noncompact/missing locations")
					}
				}
			}
		})
	}
}
