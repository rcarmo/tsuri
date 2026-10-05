package search

import (
	"context"
	"fmt"
	"testing"
)

func TestFacetReviewContextClose(t *testing.T) {
	for _, operation := range []string{"advance", "supply"} {
		for _, check := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d", operation, check), func(t *testing.T) {
				e, lang, files, ds := facetBaseline(t)
				defer e.end(nil)
				e.opt.CacheBytes = 0
				c := newFacetCursor(e, lang, func(uint32) bool { t.Fatal("closed predicate called"); return true })
				var n recordNeed
				if operation == "supply" {
					n = facetNeed(t, c)
				}
				closed := false
				ctx := reviewContext(check, func() { closed = true; c.close() })
				var err error
				if operation == "advance" {
					var s facetStep
					s, err = c.next(ctx)
					if s.Done || s.Need != nil || s.Counts != nil {
						t.Errorf("closed work returned %+v", s)
					}
				} else {
					err = c.supply(ctx, n, files[n.Desc.Path()], nil)
				}
				if !closed {
					t.Fatalf("close callback at check %d did not run", check)
				}
				if len(e.pending) != 0 || c.members.ready != nil {
					t.Error("closed supply admitted a record")
				}
				boundaryError(t, err, CodeInconsistent, ds[0].Path())
				facetTerminal(t, c, n, err)
				if e.request == nil || e.pending == nil {
					t.Fatal("close ended outer request")
				}
			})
		}
	}
}

func TestFacetReviewSupplyReentry(t *testing.T) {
	for _, check := range []int{1, 2} {
		t.Run(fmt.Sprint(check), func(t *testing.T) {
			e, lang, files, ds := facetBaseline(t)
			defer e.end(nil)
			e.opt.CacheBytes = 0
			c := newFacetCursor(e, lang, func(uint32) bool { return true })
			n := facetNeed(t, c)
			var nested error
			ctx := reviewContext(check, func() { nested = c.supply(context.Background(), n, files[n.Desc.Path()], nil) })
			err := c.supply(ctx, n, files[n.Desc.Path()], nil)
			if nested == nil || err != nested {
				t.Errorf("outer %v did not preserve nested %v", err, nested)
			}
			if len(e.pending) != 0 || c.members.ready != nil {
				t.Error("reentrant supply admitted a record")
			}
			boundaryError(t, err, CodeInconsistent, ds[0].Path())
			facetTerminal(t, c, n, err)
		})
	}
}

func TestFacetReviewPredicateReentry(t *testing.T) {
	e, lang, files, ds := facetBaseline(t)
	defer e.end(nil)
	var c *facetCursor
	calls := 0
	var nested error
	c = newFacetCursor(e, lang, func(uint32) bool {
		calls++
		if calls == 1 {
			_, nested = c.next(context.Background())
		}
		return true
	})
	var n recordNeed
	for _, d := range ds[:2] {
		n = facetNeed(t, c)
		if n.Desc != d {
			t.Fatal("route order")
		}
		if err := c.supply(context.Background(), n, files[d.Path()], nil); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("reentrant predicate panic: %v", p)
		}
	}()
	s, err := c.next(context.Background())
	if calls != 1 || s.Done || s.Need != nil || s.Counts != nil || nested == nil || nested != err {
		t.Errorf("reentry: calls=%d step=%+v outer=%v nested=%v", calls, s, err, nested)
	}
	boundaryError(t, err, CodeInconsistent, ds[0].Path())
	facetTerminal(t, c, n, err)
}
