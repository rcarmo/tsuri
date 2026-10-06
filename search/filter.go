package search

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
)

// Filter selects documents by one filter field (TSURI-009.18): their values
// include at least one of Any (when Any is non-empty), every value of All
// and none of None.
type Filter struct {
	Field string
	Any   []string
	All   []string
	None  []string
}

// Sort orders results by a sort field (TSURI-009.21).
type Sort struct {
	Field      string
	Descending bool
}

// Page selects a bounded window; a zero limit means 20 results.
type Page struct {
	Offset int
	Limit  int
}

// Request is a query with optional filters, sort, facets and result page.
type Request struct {
	Text    string
	Profile string
	Filters []Filter
	Sort    *Sort
	Facets  bool
	Page    *Page
}

// Response holds a request's results and, when requested, facet counts:
// for every filter field and value of the profile, the number of results
// with it.
type Response struct {
	Total   int
	Results []Result
	Facets  map[string]map[string]int
}

// Query runs a request (TSURI-009.18–009.22). A filter-only request, with
// no words and at least one non-empty Any or All, returns the documents
// that pass the filters with score 0; negation alone selects nothing.
func (e *Engine) Query(ctx context.Context, r Request) (Response, error) {
	return newQueryCursor(e, r, false).run(ctx)
}

// FilterValues gives each filter field and value of a profile with its
// count over all live documents of the profile (TSURI-009.22).
func (e *Engine) FilterValues(ctx context.Context, profile string) (map[string]map[string]int, error) {
	resp, err := newQueryCursor(e, Request{Profile: profile}, true).run(ctx)
	return resp.Facets, err
}

// filterCounts walks the profile's whole filter tree and counts, per field
// and value, the documents for which in holds.
func (e *Engine) filterCounts(ctx context.Context, lang format.LanguageRoot, in func(uint32) bool) (map[string]map[string]int, error) {
	return newFacetCursor(e, lang, in).run(ctx)
}

// eachMembership loads every filter leaf of lang in key order.
func (e *Engine) eachMembership(ctx context.Context, lang format.LanguageRoot, fn func(format.FilterMembership) error) error {
	c := newMembershipCursor(e, lang)
	defer c.close()
	for {
		s, err := c.advance(ctx, false)
		if err != nil {
			return err
		}
		if s.Done {
			return nil
		}
		if s.Need != nil {
			n := *s.Need
			b, fetchErr := e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
			if err := c.supply(ctx, n, b, fetchErr); err != nil {
				return err
			}
			continue
		}
		if err := fn(*s.Row); err != nil {
			return err
		}
		if !c.sameOwner() {
			return inconsistent(c.path(), "membership visitor request replaced")
		}
	}
}

// filterSets loads and caches the documents of single filter values.
type filterSets struct {
	e    *Engine
	lang format.LanguageRoot
	ids  map[string]map[uint32]bool
}

// docs returns the documents with field's value, routing to its one leaf.
func (f *filterSets) docs(ctx context.Context, field, value string) (map[uint32]bool, error) {
	s, err := newFilterDocsCursor(f, field, value).run(ctx)
	return s.IDs, err
}

// pass reports whether document id passes every filter.
func (f *filterSets) pass(ctx context.Context, filters []Filter, id uint32) (bool, error) {
	s, err := borrowFilterCursor(f, filters, id).run(ctx)
	return s.Pass, err
}

// order sorts results by s, or by score and URL without a sort.
func (e *Engine) order(results []Result, s *Sort) error {
	if s == nil {
		sort.SliceStable(results, func(i, j int) bool {
			if results[i].Score != results[j].Score {
				return results[i].Score > results[j].Score
			}
			return results[i].DocID < results[j].DocID
		})
		return nil
	}
	typ := e.manifest.Sorts[s.Field]
	type key struct {
		ok  bool
		num float64
		str string
	}
	keys := make([]key, len(results))
	for i, r := range results {
		for _, f := range r.sorts {
			if f.Field != s.Field {
				continue
			}
			want := format.SortTypeString
			if typ == format.SortNumber {
				want = format.SortTypeNumber
			}
			if typ == "" || f.Type != want {
				return inconsistent(e.manifest.Documents.Path(), "document %d sort %q does not have the manifest's type %q", r.DocID, s.Field, typ)
			}
			keys[i].ok, keys[i].str = true, f.Value
			if f.Type == format.SortTypeNumber {
				n, err := strconv.ParseFloat(f.Value, 64)
				if err != nil {
					return inconsistent(e.manifest.Documents.Path(), "document %d sort %q: %v", r.DocID, s.Field, err)
				}
				keys[i].num = n
			}
		}
	}
	idx := make([]int, len(results))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ka, kb := keys[idx[a]], keys[idx[b]]
		if ka.ok != kb.ok {
			return ka.ok
		}
		if ka.ok {
			c := 0
			if typ == format.SortNumber {
				switch {
				case ka.num < kb.num:
					c = -1
				case ka.num > kb.num:
					c = 1
				}
			} else {
				c = bytes.Compare([]byte(ka.str), []byte(kb.str))
			}
			if s.Descending {
				c = -c
			}
			if c != 0 {
				return c < 0
			}
		}
		return results[idx[a]].DocID < results[idx[b]].DocID
	})
	sorted := make([]Result, len(results))
	for i, j := range idx {
		sorted[i] = results[j]
	}
	copy(results, sorted)
	return nil
}

// checkSorts checks a document's sort values against the manifest types.
func (e *Engine) checkSorts(v format.DocValue, used map[string]bool) error {
	for _, f := range v.Sorts {
		want := ""
		switch f.Type {
		case format.SortTypeNumber:
			want = format.SortNumber
		case format.SortTypeString:
			want = format.SortString
		}
		if e.manifest.Sorts[f.Field] != want {
			return fmt.Errorf("%w: document %d sort %q is a %s, the manifest says %q", errInconsistent, v.DocID, f.Field, want, e.manifest.Sorts[f.Field])
		}
		used[f.Field] = true
	}
	return nil
}
