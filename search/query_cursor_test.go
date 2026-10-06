package search

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func queryCursorFixture(t *testing.T) (*Engine, *MapFetcher) {
	t.Helper()
	files, _ := loadingGeneration(t)
	f := &MapFetcher{Files: files}
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	f.Requests = nil
	return e, f
}
func queryCursorNeed(t *testing.T, c *queryCursor) *dataNeed {
	t.Helper()
	s, err := c.next(context.Background())
	if err != nil || s.Need == nil || s.Done || !reflect.DeepEqual(s.Response, Response{}) {
		t.Fatalf("need %+v %v", s, err)
	}
	n := cloneDataNeed(s.Need)
	a, err := c.next(context.Background())
	if err != nil || a.Need == nil || a.Need == s.Need || !sameDataNeed(n, a.Need) {
		t.Fatal("unstable need")
	}
	if a.Need.Record != nil {
		a.Need.Record.Token++
	} else {
		a.Need.Metadata.Token++
	}
	b, err := c.next(context.Background())
	if err != nil || !sameDataNeed(n, b.Need) {
		t.Fatal("aliased need")
	}
	return n
}
func querySupply(t *testing.T, c *queryCursor, f *MapFetcher, n *dataNeed) {
	t.Helper()
	p := ""
	if n.Record != nil {
		p = n.Record.Desc.Path()
	} else {
		p = n.Metadata.Path
	}
	if err := c.supply(context.Background(), n, f.Files[p], nil); err != nil {
		t.Fatal(err)
	}
}
func queryDrive(t *testing.T, c *queryCursor, f *MapFetcher) Response {
	t.Helper()
	var last uint64
	for i := 0; i < 150; i++ {
		s, err := c.next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if s.Done {
			if len(f.Requests) != 0 || c.e.request != nil || c.e.pending != nil || c.e.dataOwner != nil {
				t.Fatal("cursor fetched or leaked transaction")
			}
			a, err := c.next(context.Background())
			if err != nil || !a.Done || !reflect.DeepEqual(a.Response, Response{}) {
				t.Fatal("output repeated")
			}
			c.close()
			return s.Response
		}
		if s.Need == nil || !reflect.DeepEqual(s.Response, Response{}) {
			t.Fatal("no progress or partial output")
		}
		n := queryCursorNeed(t, c)
		if n.Record != nil {
			if n.Record.Token <= last {
				t.Fatal("nonmonotonic record token")
			}
			last = n.Record.Token
		}
		querySupply(t, c, f, n)
	}
	t.Fatal("query did not finish")
	return Response{}
}
func queryTerminal(t *testing.T, c *queryCursor, n *dataNeed, err error) {
	t.Helper()
	s, again := c.next(context.Background())
	if err == nil || again != err || s.Done || s.Need != nil || !reflect.DeepEqual(s.Response, Response{}) || c.supply(context.Background(), n, nil, nil) != err {
		t.Fatalf("terminal %+v %v / %v", s, again, err)
	}
	if c.need != nil || c.snapshot != nil || c.route != nil || c.predicate != nil || c.match != nil || c.facets != nil || c.results != nil || c.counts != nil {
		t.Fatal("retained query work")
	}
}
func TestQueryCursorModes(t *testing.T) {
	for _, cache := range []int64{-1, 1, 0} {
		for _, mode := range []string{"text", "selected", "values"} {
			e, f := queryCursorFixture(t)
			e.opt.CacheBytes = cache
			req := Request{Profile: "en", Facets: true, Filters: []Filter{{Field: "tag", Any: []string{"keep"}}}}
			if mode == "text" {
				req.Text = "salmon"
			}
			c := newQueryCursor(e, req, mode == "values")
			req.Filters[0].Any[0] = "drop"
			req.Filters[0].Field = "changed"
			resp := queryDrive(t, c, f)
			want := map[string]map[string]int{"tag": {"drop": 0, "keep": 1}}
			if mode == "values" {
				want = map[string]map[string]int{"tag": {"drop": 2, "keep": 1}}
				if resp.Results != nil {
					t.Fatal(resp)
				}
			} else {
				if len(resp.Results) != 1 || resp.Results[0].DocID != 0 || resp.Results[0].URL != "" {
					t.Fatal(resp)
				}
				r := resp.Results[0]
				if mode == "text" {
					if r.Score <= 0 || !reflect.DeepEqual(r.Positions, []uint32{0, 2}) || !reflect.DeepEqual(r.Weights, []float64{24, 24}) {
						t.Fatal(r)
					}
				} else if r.Score != 0 || len(r.Positions) != 0 {
					t.Fatal(r)
				}
			}
			if !reflect.DeepEqual(resp.Facets, want) {
				t.Fatalf("facets %v want %v", resp.Facets, want)
			}
		}
	}
}
func TestQueryCursorRefresh(t *testing.T) {
	e, f := queryCursorFixture(t)
	now := time.Unix(100, 0)
	e.opt.Now = func() time.Time { return now }
	e.opt.SnapshotLifetime = time.Second
	e.opened = now.Add(-2 * time.Second)
	c := newQueryCursor(e, Request{Profile: "missing", Facets: true}, false)
	n := queryCursorNeed(t, c)
	if n.Metadata == nil || n.Metadata.Path != "head.json" {
		t.Fatal(n)
	}
	querySupply(t, c, f, n)
	resp := queryDrive(t, c, f)
	if resp.Results != nil || resp.Facets == nil || len(resp.Facets) != 0 {
		t.Fatal(resp)
	}
}
func TestQueryCursorBadSupply(t *testing.T) {
	for _, mode := range []string{"wrong-token", "wrong-owner", "wrong-kind", "duplicate", "stale", "closed"} {
		t.Run(mode, func(t *testing.T) {
			e, f := queryCursorFixture(t)
			c := newQueryCursor(e, Request{Text: "salmon", Profile: "en"}, false)
			n := queryCursorNeed(t, c)
			switch mode {
			case "wrong-token":
				n.Record.Token++
			case "wrong-owner":
				n.owner = &dataState{live: true}
			case "wrong-kind":
				n.Record = nil
			case "duplicate", "stale":
				querySupply(t, c, f, n)
				if mode == "stale" {
					queryCursorNeed(t, c)
				}
			case "closed":
				c.close()
			}
			err := c.supply(context.Background(), n, nil, nil)
			if CodeOf(err) != CodeInconsistent {
				t.Fatal(err)
			}
			queryTerminal(t, c, n, err)
			if e.request != nil || e.pending != nil || len(e.cache) != 0 {
				t.Fatal("failure committed cache")
			}
		})
	}
}
func TestQueryCursorSupersession(t *testing.T) {
	for _, replacement := range []string{"query", "data"} {
		t.Run(replacement, func(t *testing.T) {
			e, f := queryCursorFixture(t)
			old := newQueryCursor(e, Request{Text: "salmon", Profile: "en"}, false)
			n := queryCursorNeed(t, old)
			var owner *dataState
			var closeNew func()
			if replacement == "query" {
				newer := newQueryCursor(e, Request{Profile: "missing"}, false)
				owner = newer.owner
				closeNew = newer.close
			} else {
				newer := newDataCursor(e, dataResolve, ResultReference{}, Result{})
				owner = newer.owner
				closeNew = newer.close
			}
			err := old.supply(context.Background(), n, f.Files[n.Record.Desc.Path()], nil)
			if CodeOf(err) != CodeInconsistent {
				t.Fatal(err)
			}
			queryTerminal(t, old, n, err)
			if e.dataOwner != owner || !owner.live || e.request == nil || !e.request.abandoned {
				t.Fatal("old cleanup damaged newer owner")
			}
			closeNew()
			if e.request != nil || e.pending != nil {
				t.Fatal("abandoned request not reaped")
			}
		})
	}
	// Query can replace data before the latter starts a record transaction.
	e, f := queryCursorFixture(t)
	old := newDataCursor(e, dataResolve, ResultReference{}, Result{})
	newer := newQueryCursor(e, Request{Profile: "missing"}, false)
	old.close()
	resp := queryDrive(t, newer, f)
	if !reflect.DeepEqual(resp, Response{}) {
		t.Fatal(resp)
	}
}
func TestQueryCursorContextCloseAndReentry(t *testing.T) {
	for _, operation := range []string{"advance", "supply"} {
		for _, action := range []string{"close", "reenter"} {
			t.Run(operation+"/"+action, func(t *testing.T) {
				e, f := queryCursorFixture(t)
				c := newQueryCursor(e, Request{Text: "salmon", Profile: "en"}, false)
				var n *dataNeed
				if operation == "supply" {
					n = queryCursorNeed(t, c)
				}
				var nested error
				ctx := reviewContext(1, func() {
					if action == "close" {
						c.close()
					} else {
						_, nested = c.next(context.Background())
					}
				})
				var err error
				if operation == "advance" {
					s, e := c.next(ctx)
					err = e
					if s.Done || s.Need != nil || !reflect.DeepEqual(s.Response, Response{}) {
						t.Fatal("partial output")
					}
				} else {
					err = c.supply(ctx, n, f.Files[n.Record.Desc.Path()], nil)
				}
				if CodeOf(err) != CodeInconsistent {
					t.Fatal(err)
				}
				if action == "reenter" && nested != err {
					t.Fatal("nested error changed")
				}
				queryTerminal(t, c, n, err)
				if e.request != nil || e.pending != nil || len(e.cache) != 0 {
					t.Fatal("closed operation admitted records")
				}
			})
		}
	}
}
