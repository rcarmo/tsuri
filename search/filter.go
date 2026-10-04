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

// Request is a query with optional filters, sort and facets.
type Request struct {
	Text    string
	Profile string
	Filters []Filter
	Sort    *Sort
	Facets  bool
}

// Response holds a request's results and, when requested, facet counts:
// for every filter field and value of the profile, the number of results
// with it.
type Response struct {
	Results []Result
	Facets  map[string]map[string]int
}

// Query runs a request (TSURI-009.18–009.22). A filter-only request, with
// no words and at least one non-empty Any or All, returns the documents
// that pass the filters with score 0; negation alone selects nothing.
func (e *Engine) Query(ctx context.Context, r Request) (resp Response, err error) {
	if err := e.refresh(ctx); err != nil {
		return Response{}, err
	}
	e.begin()
	defer func() {
		if err != nil {
			resp = Response{}
		}
		e.end(err)
	}()
	lang, ok := e.manifest.Language(r.Profile)
	if !ok {
		if r.Facets {
			resp.Facets = map[string]map[string]int{}
		}
		return resp, nil
	}
	fs := &filterSets{e: e, lang: lang, ids: map[string]map[uint32]bool{}}
	var results []Result
	if clauses := parseQuery(r.Text, r.Profile); len(clauses) > 0 {
		if results, err = e.matchWords(ctx, lang, clauses); err != nil {
			return resp, err
		}
	} else if results, err = fs.selected(ctx, r.Filters); err != nil {
		return resp, err
	}
	kept := results[:0]
	for _, res := range results {
		pass, err := fs.pass(ctx, r.Filters, res.DocID)
		if err != nil {
			return resp, err
		}
		if pass {
			kept = append(kept, res)
		}
	}
	results = kept
	if err := e.order(results, r.Sort); err != nil {
		return resp, err
	}
	for i := range results {
		results[i].generation = e.head.Manifest.Digest
	}
	if len(results) > 0 {
		resp.Results = results
	}
	if r.Facets {
		in := make(map[uint32]bool, len(results))
		for _, res := range results {
			in[res.DocID] = true
		}
		counts, err := e.filterCounts(ctx, lang, func(id uint32) bool { return in[id] })
		if err != nil {
			return resp, err
		}
		resp.Facets = counts
	}
	return resp, nil
}

// FilterValues gives each filter field and value of a profile with its
// count over all live documents of the profile (TSURI-009.22).
func (e *Engine) FilterValues(ctx context.Context, profile string) (counts map[string]map[string]int, err error) {
	if err := e.refresh(ctx); err != nil {
		return nil, err
	}
	e.begin()
	defer func() {
		if err != nil {
			counts = nil
		}
		e.end(err)
	}()
	lang, ok := e.manifest.Language(profile)
	if !ok {
		return map[string]map[string]int{}, nil
	}
	return e.filterCounts(ctx, lang, func(uint32) bool { return true })
}

// filterCounts walks the profile's whole filter tree and counts, per field
// and value, the documents for which in holds.
func (e *Engine) filterCounts(ctx context.Context, lang format.LanguageRoot, in func(uint32) bool) (map[string]map[string]int, error) {
	counts := map[string]map[string]int{}
	err := e.eachMembership(ctx, lang, func(m format.FilterMembership) error {
		n := 0
		for _, id := range m.IDs() {
			if in(id) {
				n++
			}
		}
		if counts[m.Field] == nil {
			counts[m.Field] = map[string]int{}
		}
		counts[m.Field][m.Value] = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// eachMembership loads every filter leaf of lang in key order.
func (e *Engine) eachMembership(ctx context.Context, lang format.LanguageRoot, fn func(format.FilterMembership) error) error {
	if lang.Filters == nil {
		return nil
	}
	t := tree{leaf: format.KindFilters, profile: lang.Profile}
	var walk func(d format.Descriptor, parent *format.DirEntry, depth int) error
	walk = func(d format.Descriptor, parent *format.DirEntry, depth int) error {
		if depth > 16 {
			return inconsistent(d.Path(), "directory deeper than 16 levels")
		}
		r, err := e.load(ctx, d, e.checkDir(t, parent))
		if err != nil {
			return err
		}
		for _, en := range r.(*format.Directory).Entries {
			en := en
			if en.Kind == format.KindDirectory {
				if err := walk(en.Descriptor(), &en, depth+1); err != nil {
					return err
				}
				continue
			}
			leaf, err := e.load(ctx, en.Descriptor(), e.checkLeaf(t, en))
			if err != nil {
				return err
			}
			for _, m := range leaf.(*format.FilterLeaf).Memberships {
				if err := fn(m); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(*lang.Filters, nil, 0)
}

// filterSets loads and caches the documents of single filter values.
type filterSets struct {
	e    *Engine
	lang format.LanguageRoot
	ids  map[string]map[uint32]bool
}

// docs returns the documents with field's value, routing to its one leaf.
func (f *filterSets) docs(ctx context.Context, field, value string) (map[uint32]bool, error) {
	key := format.FilterKey(field, value)
	if s, ok := f.ids[key]; ok {
		return s, nil
	}
	s := map[uint32]bool{}
	if f.lang.Filters != nil {
		r, _, err := f.e.route(ctx, *f.lang.Filters, key, tree{leaf: format.KindFilters, profile: f.lang.Profile})
		if err != nil {
			return nil, err
		}
		if r != nil {
			ms := r.(*format.FilterLeaf).Memberships
			i := sort.Search(len(ms), func(i int) bool { return ms[i].Key() >= key })
			if i < len(ms) && ms[i].Key() == key {
				for _, id := range ms[i].IDs() {
					s[id] = true
				}
			}
		}
	}
	f.ids[key] = s
	return s, nil
}

// pass reports whether document id passes every filter.
func (f *filterSets) pass(ctx context.Context, filters []Filter, id uint32) (bool, error) {
	for _, flt := range filters {
		if len(flt.Any) > 0 {
			hit := false
			for _, v := range flt.Any {
				s, err := f.docs(ctx, flt.Field, v)
				if err != nil {
					return false, err
				}
				if s[id] {
					hit = true
					break
				}
			}
			if !hit {
				return false, nil
			}
		}
		for _, v := range flt.All {
			s, err := f.docs(ctx, flt.Field, v)
			if err != nil {
				return false, err
			}
			if !s[id] {
				return false, nil
			}
		}
		for _, v := range flt.None {
			s, err := f.docs(ctx, flt.Field, v)
			if err != nil {
				return false, err
			}
			if s[id] {
				return false, nil
			}
		}
	}
	return true, nil
}

// selected returns, for a request without words, the candidates named by
// the filters' Any and All values with their document values. Without any
// Any or All value it selects nothing.
func (f *filterSets) selected(ctx context.Context, filters []Filter) ([]Result, error) {
	cand := map[uint32]bool{}
	for _, flt := range filters {
		for _, v := range append(append([]string(nil), flt.Any...), flt.All...) {
			s, err := f.docs(ctx, flt.Field, v)
			if err != nil {
				return nil, err
			}
			for id := range s {
				cand[id] = true
			}
		}
	}
	ids := make([]uint32, 0, len(cand))
	for id := range cand {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []Result
	for _, id := range ids {
		v, err := f.e.docValue(ctx, id)
		if err != nil {
			return nil, err
		}
		if v.Language != f.lang.Profile {
			return nil, inconsistent(f.e.manifest.Documents.Path(), "filter document %d has values in profile %s, not %s", id, v.Language, f.lang.Profile)
		}
		r := Result{DocID: id}
		r.setValues(v)
		out = append(out, r)
	}
	return out, nil
}

// order sorts results by s, or by score and URL without a sort.
func (e *Engine) order(results []Result, s *Sort) error {
	if s == nil {
		sort.SliceStable(results, func(i, j int) bool {
			if results[i].Score != results[j].Score {
				return results[i].Score > results[j].Score
			}
			return results[i].URL < results[j].URL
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
		return results[idx[a]].URL < results[idx[b]].URL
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
