package search

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func pageRequest(t *testing.T, text string, offset, limit int) Request {
	t.Helper()
	b, err := json.Marshal(map[string]any{"Text": text, "Profile": "en", "Page": map[string]int{"Offset": offset, "Limit": limit}, "Facets": true})
	if err != nil {
		t.Fatal(err)
	}
	var req Request
	if err = json.Unmarshal(b, &req); err != nil {
		t.Fatal(err)
	}
	return req
}
func TestEnginePageSelectsBeforeOccurrences(t *testing.T) {
	e, _ := queryCursorFixture(t)
	resp, err := e.Query(context.Background(), pageRequest(t, "salmon", 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != 3 || len(resp.Results) != 1 || resp.Results[0].DocID != 1 {
		t.Fatalf("page %+v", resp)
	}
	if !reflect.DeepEqual(resp.Results[0].Positions, []uint32{0, 2}) || cap(resp.Results[0].Positions) != 2 {
		t.Fatal(resp.Results)
	}
	if !reflect.DeepEqual(resp.Facets, map[string]map[string]int{"tag": {"keep": 1, "drop": 2}}) {
		t.Fatalf("whole-match facets %v", resp.Facets)
	}
	r, _, err := e.Data(context.Background(), resp.Results[0].Reference())
	if err != nil || r.URL != "/b" {
		t.Fatalf("lazy page %v %v", r, err)
	}
}
func TestEnginePageTypedSortAndFilterOnly(t *testing.T) {
	e, err := Open(context.Background(), &MapFetcher{Files: fieldGeneration(t)})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"salmon", ""} {
		req := pageRequest(t, text, 0, 1)
		req.Sort = &Sort{Field: "rank", Descending: true}
		req.Filters = []Filter{{Field: "tag", Any: []string{"fish", "river"}}}
		resp, err := e.Query(context.Background(), req)
		want := 2
		if text == "" {
			want = 3
		}
		if err != nil || resp.Total != want || len(resp.Results) != 1 || resp.Results[0].DocID != 1 {
			t.Fatalf("typed page %+v %v", resp, err)
		}
	}
}
func TestEnginePageInvalidBounds(t *testing.T) {
	for _, p := range []Page{{Offset: -1}, {Limit: -1}, {Limit: 1001}} {
		e, f := queryCursorFixture(t)
		resp, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en", Page: &p})
		if err == nil || len(resp.Results) != 0 || len(f.Requests) != 0 {
			t.Fatalf("invalid page %+v: %+v %v requests=%v", p, resp, err, f.Requests)
		}
	}
}

type pageCheckContext struct {
	context.Context
	check func() error
}

func (c *pageCheckContext) Err() error { return c.check() }

func TestEnginePageBoundsCandidateStorage(t *testing.T) {
	f := &MapFetcher{Files: fieldGeneration(t)}
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	c := newQueryCursor(e, Request{Text: "salmon", Profile: "en", Sort: &Sort{Field: "rank"}, Page: &Page{Limit: 1}, Facets: true}, false)
	ctx := &pageCheckContext{Context: context.Background(), check: func() error {
		if len(c.results) > 1 || cap(c.results) > 1 {
			t.Fatalf("page retains %d candidates, capacity %d", len(c.results), cap(c.results))
		}
		return nil
	}}
	for i := 0; i < 150; i++ {
		step, err := c.next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.results) > 1 || cap(c.results) > 1 {
			t.Fatalf("page retains %d candidates, capacity %d", len(c.results), cap(c.results))
		}
		if step.Done {
			if step.Response.Total != 2 || len(step.Response.Results) != 1 {
				t.Fatal(step.Response)
			}
			return
		}
		n := step.Need
		p := ""
		if n.Record != nil {
			p = n.Record.Desc.Path()
		} else {
			p = n.Metadata.Path
		}
		if err := c.supply(ctx, n, f.Files[p], nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("page did not finish")
}

func TestEnginePageCancellationReleasesSelector(t *testing.T) {
	e, f := queryCursorFixture(t)
	c := newQueryCursor(e, Request{Text: "salmon", Profile: "en", Page: &Page{Limit: 1}}, false)
	called := false
	ctx := &pageCheckContext{Context: context.Background(), check: func() error {
		if c.phase == 9 {
			called = true
			return context.Canceled
		}
		return nil
	}}
	for i := 0; i < 150; i++ {
		s, err := c.next(ctx)
		if err != nil {
			if !called || c.selector != nil || c.ranked != nil || e.request != nil || len(e.pending) != 0 || len(e.cache) != 0 {
				t.Fatalf("cancellation leaked selector: %v", err)
			}
			return
		}
		if s.Done {
			t.Fatal("cancelled page completed")
		}
		p := ""
		if s.Need.Record != nil {
			p = s.Need.Record.Desc.Path()
		} else {
			p = s.Need.Metadata.Path
		}
		if err := c.supply(ctx, s.Need, f.Files[p], nil); err != nil {
			if !called || c.selector != nil || c.ranked != nil || e.request != nil || len(e.pending) != 0 || len(e.cache) != 0 {
				t.Fatal("cancellation leaked state")
			}
			return
		}
	}
	t.Fatal("no cancellation")
}

func TestEnginePagePastEnd(t *testing.T) {
	e, _ := queryCursorFixture(t)
	resp, err := e.Query(context.Background(), pageRequest(t, "salmon", 9, 1))
	if err != nil || resp.Results != nil || resp.Total != 3 {
		t.Fatalf("past end %+v %v", resp, err)
	}
}
