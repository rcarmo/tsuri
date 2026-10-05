package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func facetNeed(t *testing.T, c *facetCursor) recordNeed {
	t.Helper()
	s, err := c.next(context.Background())
	if err != nil || s.Need == nil || s.Done || s.Counts != nil {
		t.Fatalf("need: %+v %v", s, err)
	}
	n := *s.Need
	a, err := c.next(context.Background())
	if err != nil || a.Need == nil || a.Need == s.Need || *a.Need != n || n.Token == 0 {
		t.Fatalf("unstable need: %+v %v", a, err)
	}
	a.Need.Token++
	b, err := c.next(context.Background())
	if err != nil || b.Need == nil || *b.Need != n {
		t.Fatal("need alias escaped")
	}
	return n
}
func facetTerminal(t *testing.T, c *facetCursor, n recordNeed, err error) {
	t.Helper()
	s, again := c.next(context.Background())
	if err == nil || again != err || s.Counts != nil || s.Done || s.Need != nil || c.supply(context.Background(), n, nil, nil) != err {
		t.Fatalf("terminal: %+v %v / %v", s, again, err)
	}
	if !c.done || c.in != nil || c.counts != nil || c.members.stack != nil || c.members.leaf != nil || c.members.ready != nil || c.members.load != nil || c.members.need != nil {
		t.Fatal("retained traversal state")
	}
}
func TestFacetCursorStreaming(t *testing.T) {
	for _, cache := range []int64{-1, 1, 0} {
		e, lang, files, ds := facetBaseline(t)
		e.opt.CacheBytes = cache
		c := newMembershipCursor(e, lang)
		var rows []facetRow
		var paths []string
		var last uint64
		for i := 0; i < 30; i++ {
			s, err := c.next(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if s.Done {
				break
			}
			if s.Need != nil {
				n := *s.Need
				if c.leaf != nil || len(c.stack) > 2 || n.Token <= last {
					t.Fatal("retained leaf or bad progress")
				}
				last = n.Token
				a, err := c.next(context.Background())
				if err != nil || a.Need == nil || a.Need == s.Need || *a.Need != n {
					t.Fatal("membership need changed")
				}
				paths = append(paths, n.Desc.Path())
				if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
					t.Fatal(err)
				}
			} else if s.Row != nil {
				rows = append(rows, facetRow{s.Row.Key(), s.Row.IDs()})
			} else {
				t.Fatal("no progress")
			}
		}
		wantPaths := []string{ds[0].Path(), ds[1].Path(), ds[2].Path(), ds[3].Path(), ds[4].Path()}
		if !reflect.DeepEqual(rows, facetExpectedRows()) || !reflect.DeepEqual(paths, wantPaths) || !c.done || c.stack != nil || c.leaf != nil {
			t.Fatalf("rows %v paths %v", rows, paths)
		}
		if e.request != c.request || e.pending == nil || len(e.fetcher.(*MapFetcher).Requests) != 0 {
			t.Fatal("staged traversal fetched or ended request")
		}
		e.end(nil)
	}
}
func TestFacetCursorCountsAndLateFailure(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		e, lang, files, ds := facetBaseline(t)
		c := newFacetCursor(e, lang, func(id uint32) bool { return id == 7 })
		for _, d := range ds {
			n := facetNeed(t, c)
			if n.Desc != d {
				t.Fatalf("need %v want %v", n.Desc, d)
			}
			b := files[d.Path()]
			if corrupt && d == ds[4] {
				b = append([]byte(nil), b...)
				b[len(b)-1] ^= 1
			}
			err := c.supply(context.Background(), n, b, nil)
			if corrupt && d == ds[4] {
				boundaryError(t, err, format.CodeDigest, d.Path())
				facetTerminal(t, c, n, err)
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if !corrupt {
			s, err := c.next(context.Background())
			want := map[string]map[string]int{"author": {"ada": 1, "zoe": 0}, "tag": {"a": 1, "b": 0, "y": 0, "z": 1}}
			if err != nil || !s.Done || s.Need != nil || !reflect.DeepEqual(s.Counts, want) {
				t.Fatalf("counts %+v %v", s, err)
			}
			a, err := c.next(context.Background())
			if err != nil || !a.Done || a.Counts != nil || c.in != nil || c.counts != nil {
				t.Fatal("counts returned twice or retained")
			}
		}
		if e.request != c.members.request || e.pending == nil || len(e.fetcher.(*MapFetcher).Requests) != 0 {
			t.Fatal("facet ended request or fetched")
		}
		e.end(nil)
	}
}
func TestFacetCursorSuppliesAndClose(t *testing.T) {
	for _, mode := range []string{"wrong", "duplicate", "stale", "close", "newer-close", "cancel", "replace"} {
		t.Run(mode, func(t *testing.T) {
			e, lang, files, ds := facetBaseline(t)
			defer e.end(nil)
			c := newFacetCursor(e, lang, func(uint32) bool { return true })
			n := facetNeed(t, c)
			ctx := context.Background()
			switch mode {
			case "wrong":
				n.Token++
			case "duplicate", "stale":
				if err := c.supply(ctx, n, files[n.Desc.Path()], nil); err != nil {
					t.Fatal(err)
				}
				if mode == "stale" {
					facetNeed(t, c)
				}
			case "newer-close", "replace":
				e.end(nil)
				e.begin()
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if mode == "close" || mode == "newer-close" {
				c.close()
				c.close()
			}
			owner := e.request
			err := c.supply(ctx, n, files[n.Desc.Path()], nil)
			code := CodeInconsistent
			if mode == "cancel" {
				code = CodeFetch
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			}
			boundaryError(t, err, code, ds[0].Path())
			facetTerminal(t, c, n, err)
			if e.request != owner || e.pending == nil {
				t.Fatal("ended newer request")
			}
		})
	}
}
func TestFacetCursorReadyCancellation(t *testing.T) {
	e, lang, files, ds := facetBaseline(t)
	defer e.end(nil)
	c := newFacetCursor(e, lang, func(uint32) bool { return true })
	var n recordNeed
	for _, d := range ds {
		n = facetNeed(t, c)
		if n.Desc != d {
			t.Fatal("order")
		}
		if err := c.supply(context.Background(), n, files[d.Path()], nil); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := c.next(ctx)
	if s.Counts != nil || s.Done || !errors.Is(err, context.Canceled) {
		t.Fatalf("%+v %v", s, err)
	}
	boundaryError(t, err, CodeFetch, ds[0].Path())
	facetTerminal(t, c, n, err)
}

func TestFacetReviewCallbackOwnership(t *testing.T) {
	for _, api := range []string{"visitor", "counts"} {
		for _, identity := range []string{"request", "transition", "dataOwner"} {
			t.Run(api+"/"+identity, func(t *testing.T) {
				e, lang, _, ds := facetBaseline(t)
				defer e.end(nil)
				calls := 0
				change := func() {
					calls++
					if calls != 1 {
						return
					}
					switch identity {
					case "request":
						e.end(nil)
						e.begin()
					case "transition":
						e.markTransition()
					case "dataOwner":
						e.dataOwner = &dataState{live: true}
					}
				}
				var err error
				if api == "visitor" {
					err = e.eachMembership(context.Background(), lang, func(format.FilterMembership) error { change(); return nil })
				} else {
					var counts map[string]map[string]int
					counts, err = e.filterCounts(context.Background(), lang, func(uint32) bool { change(); return true })
					if counts != nil {
						t.Fatal("partial counts")
					}
				}
				boundaryError(t, err, CodeInconsistent, ds[0].Path())
				if calls != 1 || e.request == nil || e.pending == nil {
					t.Fatalf("stale calls %d or ended work", calls)
				}
				boundaryPaths(t, e, []string{ds[0].Path(), ds[1].Path()})
			})
		}
	}
}
func TestFacetCursorContextOwnership(t *testing.T) {
	for _, identity := range []string{"request", "transition", "dataOwner"} {
		t.Run(identity, func(t *testing.T) {
			e, lang, files, ds := facetBaseline(t)
			defer e.end(nil)
			c := newFacetCursor(e, lang, func(uint32) bool { t.Fatal("stale predicate"); return true })
			n := facetNeed(t, c)
			if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
				t.Fatal(err)
			}
			ctx := reviewContext(1, func() {
				switch identity {
				case "request":
					e.end(nil)
					e.begin()
				case "transition":
					e.markTransition()
				case "dataOwner":
					e.dataOwner = &dataState{live: true}
				}
			})
			s, err := c.next(ctx)
			if s.Counts != nil || s.Need != nil || s.Done {
				t.Fatal("stale output")
			}
			boundaryError(t, err, CodeInconsistent, ds[0].Path())
			facetTerminal(t, c, n, err)
		})
	}
}
func TestFacetReviewCloseInPredicate(t *testing.T) {
	e, lang, files, ds := facetBaseline(t)
	defer e.end(nil)
	var c *facetCursor
	calls := 0
	c = newFacetCursor(e, lang, func(uint32) bool { calls++; c.close(); return true })
	for _, d := range ds[:2] {
		n := facetNeed(t, c)
		if n.Desc != d {
			t.Fatal("order")
		}
		if err := c.supply(context.Background(), n, files[d.Path()], nil); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("callback close panicked: %v", p)
		}
	}()
	s, err := c.next(context.Background())
	if s.Counts != nil || s.Done || s.Need != nil || calls != 1 {
		t.Fatalf("closed callback output %+v calls %d", s, calls)
	}
	boundaryError(t, err, CodeInconsistent, ds[0].Path())
	facetTerminal(t, c, recordNeed{}, err)
}
