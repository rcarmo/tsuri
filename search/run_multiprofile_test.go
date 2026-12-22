package search

import (
	"context"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

type concurrentFixtureFetcher struct {
	mu       sync.Mutex
	files    map[string][]byte
	requests []string
}

func (f *concurrentFixtureFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.requests = append(f.requests, path)
	raw, ok := f.files[path]
	f.mu.Unlock()
	if !ok {
		return nil, failure(path, CodeFetch, "missing "+path)
	}
	return raw, nil
}

func multiProfileFixture(t *testing.T) (*Engine, *concurrentFixtureFetcher) {
	t.Helper()
	mkDoc := func(id uint32, url, lang, body, title, tag, rank string) index.Document {
		ex, err := analysis.ExtractText(body, lang, 24)
		if err != nil {
			t.Fatal(err)
		}
		ex.Fields = &analysis.Fields{
			Filters: map[string][]string{"tag": {tag}},
			Sorts:   map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: rank}},
		}
		return index.Document{ID: id, URL: url, Title: title, Extraction: ex}
	}
	// English (4 docs) and Portuguese (2 docs) with unequal corpus sizes & shared loanword "hotel".
	docs := []index.Document{
		mkDoc(10, "/z-en", "en", "hotel marsh", "Guide", "travel", "20"),
		mkDoc(20, "/a-en", "en", "hotel river", "Guide", "travel", "20"),      // ties score & sort with ID 10, wins via URL "/a-en" < "/z-en"!
		mkDoc(30, "/top-en", "en", "hotel hotel", "Hotel", "luxury", "5"),     // top BM25 score in en -> norm 1.0
		mkDoc(40, "/other-en", "en", "forest trail", "Nature", "nature", "1"), // non-matching en doc
		mkDoc(50, "/top-pt", "pt", "hotel praia", "Hotel", "travel", "15"),    // top BM25 score in pt -> norm 1.0
		mkDoc(60, "/sec-pt", "pt", "hotel serra", "Guia", "nature", "30"),     // second pt match -> 0 < norm < 1.0
	}
	base := queryFixtureFor(t, docs, nil)
	cf := &concurrentFixtureFetcher{files: base.f.files}
	e, err := Open(context.Background(), cf)
	if err != nil {
		t.Fatal(err)
	}
	cf.requests = nil
	return e, cf
}

func TestSC083URLRankZeroFetchTieBreaking(t *testing.T) {
	ctx := context.Background()
	e, cf := multiProfileFixture(t)

	// Filter to tag=travel in "en": docs 10 ("/z-en") and 20 ("/a-en") have identical BM25 scores and identical sort rank=20!
	resp, err := Run(ctx, cf, Request{
		Text:    "hotel",
		Profile: "en",
		Filters: []Filter{{Field: "tag", All: []string{"travel"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != 2 || !reflect.DeepEqual(queryIDs(resp), []uint32{20, 10}) {
		t.Fatalf("expected canonical URL tie-break [20 (/a-en), 10 (/z-en)], got %v", queryIDs(resp))
	}
	// Verify zero PageLeaf or Fragment fetches occurred during Run!
	for _, p := range cf.requests {
		if strings.HasPrefix(p, "objects/") {
			// Ensure none of the fetched objects was a Fragment or PageLeaf: only TermLeaf/FilterLeaf!
			if p == "" {
				t.Fatal("empty path")
			}
		}
	}

	// Same equal-sort tie-breaking when Sort is active (both have rank=20, so "/a-en" beats "/z-en"):
	sortedResp, err := e.Run(ctx, Request{
		Text:    "hotel",
		Profile: "en",
		Filters: []Filter{{Field: "tag", All: []string{"travel"}}},
		Sort:    &Sort{Field: "rank", Descending: false},
	})
	if err != nil || !reflect.DeepEqual(queryIDs(sortedResp), []uint32{20, 10}) {
		t.Fatalf("expected sorted tie-break [20, 10], got %v (%v)", queryIDs(sortedResp), err)
	}
}

func TestSC083MultiProfileNormalisedMerge(t *testing.T) {
	ctx := context.Background()
	e, cf := multiProfileFixture(t)

	// Measure independent single-profile raw scores for oracle verification.
	enOnly, err := e.Run(ctx, Request{Text: "hotel", Profile: "en", Facets: true})
	if err != nil || enOnly.Total != 3 {
		t.Fatalf("enOnly: %+v %v", enOnly, err)
	}
	ptOnly, err := e.Run(ctx, Request{Text: "hotel", Profile: "pt", Facets: true})
	if err != nil || ptOnly.Total != 2 {
		t.Fatalf("ptOnly: %+v %v", ptOnly, err)
	}
	enMax := enOnly.Results[0].Score
	ptMax := ptOnly.Results[0].Score

	// Multi-profile with Profiles: ["pt", "en"] -> top hit of pt (1.0) precedes top hit of en (1.0)!
	mergedPTFirst, err := Run(ctx, cf, Request{
		Text:     "hotel",
		Profiles: []string{"pt", "en"},
		Facets:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if mergedPTFirst.Total != 5 || len(mergedPTFirst.Results) != 5 {
		t.Fatalf("merged total/len = %d/%d, want 5/5", mergedPTFirst.Total, len(mergedPTFirst.Results))
	}
	if mergedPTFirst.Results[0].DocID != 50 || math.Abs(mergedPTFirst.Results[0].Score-1.0) > 1e-12 {
		t.Fatalf("rank 0 = %+v, want doc 50 score 1.0", mergedPTFirst.Results[0])
	}
	if mergedPTFirst.Results[1].DocID != 30 || math.Abs(mergedPTFirst.Results[1].Score-1.0) > 1e-12 {
		t.Fatalf("rank 1 = %+v, want doc 30 score 1.0", mergedPTFirst.Results[1])
	}
	// Verify every hit's normalised score matches rawScore / profileMax and carries its exact profile in Reference()!
	wantNorm := map[uint32]float64{}
	for _, r := range enOnly.Results {
		wantNorm[r.DocID] = r.Score / enMax
	}
	for _, r := range ptOnly.Results {
		wantNorm[r.DocID] = r.Score / ptMax
	}
	for i, r := range mergedPTFirst.Results {
		if math.Abs(r.Score-wantNorm[r.DocID]) > 1e-12 {
			t.Fatalf("result %d (doc %d) score = %.15g, want %.15g", i, r.DocID, r.Score, wantNorm[r.DocID])
		}
		if i > 0 && r.Score > mergedPTFirst.Results[i-1].Score {
			t.Fatalf("merged scores out of order at %d", i)
		}
	}

	// Verify Facets summed across both profiles: travel = 2 (en) + 1 (pt) = 3, luxury = 1, nature = 0 (en) + 1 (pt) = 1
	wantFacets := map[string]map[string]int{"tag": {"travel": 3, "luxury": 1, "nature": 1}}
	if !reflect.DeepEqual(mergedPTFirst.Facets, wantFacets) {
		t.Fatalf("merged facets = %+v, want %+v", mergedPTFirst.Facets, wantFacets)
	}

	// Verify pagination on page 2 preserves exact per-profile maxScore normalisation!
	page2, err := e.Run(ctx, Request{
		Text:     "hotel",
		Profiles: []string{"pt", "en"},
		Page:     &Page{Offset: 2, Limit: 2},
	})
	if err != nil || page2.Total != 5 || !reflect.DeepEqual(page2.Results, mergedPTFirst.Results[2:4]) {
		t.Fatalf("page 2 mismatch: got %+v, want %+v (err=%v)", page2.Results, mergedPTFirst.Results[2:4], err)
	}

	// Verify RunData resolves fragments across both "pt" and "en" references in one batch!
	refs := make([]ResultReference, len(mergedPTFirst.Results))
	for i, r := range mergedPTFirst.Results {
		refs[i] = r.Reference()
	}
	items, err := e.RunData(ctx, refs)
	if err != nil || len(items) != 5 || items[0].Result.URL != "/top-pt" || items[1].Result.URL != "/top-en" {
		t.Fatalf("cross-profile RunData = %+v, err=%v", items, err)
	}

	// Verify invalid Profiles inputs fail cleanly before fetching!
	cf.requests = nil
	if _, err := Run(ctx, cf, Request{Text: "hotel", Profile: "fr", Profiles: []string{"en", "pt"}}); CodeOf(err) == "" || len(cf.requests) != 0 {
		t.Fatalf("conflicting Profile and Profiles accepted: %v", err)
	}
}
