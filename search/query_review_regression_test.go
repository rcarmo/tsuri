package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func queryReviewWait(t *testing.T, c *queryCursor, f *MapFetcher, ready func(*dataNeed) bool) *dataNeed {
	t.Helper()
	for i := 0; i < 150; i++ {
		n := queryCursorNeed(t, c)
		if ready(n) {
			return n
		}
		querySupply(t, c, f, n)
	}
	t.Fatal("stage not reached")
	return nil
}
func TestQueryReviewChildClose(t *testing.T) {
	for _, stage := range []string{"matcher", "predicate", "route"} {
		for _, check := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d", stage, check), func(t *testing.T) {
				e, f := queryCursorFixture(t)
				req := Request{Profile: "en", Text: "salmon"}
				if stage == "predicate" || stage == "route" {
					req.Text = ""
					req.Filters = []Filter{{Field: "tag", Any: []string{"keep"}}}
				}
				c := newQueryCursor(e, req, false)
				n := queryReviewWait(t, c, f, func(n *dataNeed) bool {
					return n.Record != nil && (stage == "matcher" && c.match != nil || stage == "predicate" && c.predicate != nil || stage == "route" && c.route != nil)
				})
				closed := false
				ctx := reviewContext(check, func() {
					closed = true
					switch stage {
					case "matcher":
						c.match.close()
					case "predicate":
						c.predicate.close()
					case "route":
						c.route.close()
					}
				})
				err := c.supply(ctx, n, f.Files[n.Record.Desc.Path()], nil)
				if !closed {
					t.Fatal("close callback not reached")
				}
				if err == nil {
					s, advanceErr := c.next(context.Background())
					t.Errorf("closed child accepted: next=%+v error=%v", s, advanceErr)
				}
				if e.request != nil || e.pending != nil || len(e.cache) != 0 {
					t.Error("aborted query did not roll back")
				}
				if CodeOf(err) != CodeInconsistent {
					t.Fatalf("error %v want inconsistent", err)
				}
				queryTerminal(t, c, n, err)
			})
		}
	}
}
func TestQueryReviewCancellationRoot(t *testing.T) {
	for _, stage := range []string{"matcher", "predicate", "values", "sort", "facets"} {
		t.Run(stage, func(t *testing.T) {
			var e *Engine
			var f *MapFetcher
			if stage == "sort" {
				f = &MapFetcher{Files: fieldGeneration(t)}
				var err error
				e, err = Open(context.Background(), f)
				if err != nil {
					t.Fatal(err)
				}
				f.Requests = nil
			} else {
				e, f = queryCursorFixture(t)
			}
			req := Request{Profile: "en", Text: "salmon"}
			if stage == "predicate" || stage == "values" {
				req.Text = ""
				req.Filters = []Filter{{Field: "tag", Any: []string{"keep"}}}
			}
			if stage == "sort" {
				req.Text = "salmon"
				req.Sort = &Sort{Field: "rank"}
			}
			if stage == "facets" {
				req.Facets = true
			}
			c := newQueryCursor(e, req, false)
			lang, _ := e.manifest.Language("en")
			var root format.Descriptor
			switch stage {
			case "matcher":
				root = lang.Postings
			case "predicate", "facets":
				root = *lang.Filters
			case "values":
				root = *lang.QueryStats
			case "sort":
				root = lang.SortValues["rank"]
			}
			n := queryReviewWait(t, c, f, func(n *dataNeed) bool {
				if n.Record == nil || n.Record.Desc == root {
					return false
				}
				switch stage {
				case "matcher":
					return c.match != nil
				case "predicate":
					return c.predicate != nil
				case "values":
					return c.phase == 5 && c.route != nil
				case "sort":
					return c.phase == 6 && c.route != nil
				case "facets":
					return c.facets != nil
				}
				return false
			})
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			s, err := c.next(ctx)
			if !errors.Is(err, context.Canceled) || s.Done || s.Need != nil || !reflect.DeepEqual(s.Response, Response{}) {
				t.Fatalf("cancel %+v %v", s, err)
			}
			boundaryError(t, err, CodeFetch, root.Path())
			queryTerminal(t, c, n, err)
			if e.request != nil || e.pending != nil || len(e.cache) != 0 {
				t.Fatal("cancel did not roll back")
			}
		})
	}
}
