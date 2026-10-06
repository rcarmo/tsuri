package search

import (
	"context"
	"fmt"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

// queryValuesWindow borrows one validated leaf for increasing candidate IDs.
// It never owns a cache transaction or keeps a previous leaf.
type queryValuesWindow struct {
	values   *format.QueryValues
	stats    *format.QueryStats
	desc     format.Descriptor
	path     string
	row      int
	id, high uint32
}

func newQueryValuesWindow(q *format.QueryValues, d format.Descriptor) *queryValuesWindow {
	w := &queryValuesWindow{values: q, desc: d, path: d.Path(), id: q.Docs[0]}
	for _, delta := range q.Docs {
		w.high += delta
	}
	return w
}

func (w *queryValuesWindow) value(want uint32) (format.DocValue, error) {
	docs, profile, words := w.valuesDocs()
	for w.row+1 < len(docs) && w.id < want {
		w.row++
		w.id += docs[w.row]
	}
	if w.id != want {
		return format.DocValue{}, inconsistent(w.path, "no query values for document %d", want)
	}
	v := format.DocValue{DocID: want, Language: profile, WordCount: words[w.row]}
	if w.values != nil {
		v.URL = w.values.URLs[w.row]
	}
	return v, nil
}

func (w *queryValuesWindow) valuesDocs() ([]uint32, string, []uint32) {
	if w.stats != nil {
		return w.stats.Docs, w.stats.Profile, w.stats.WordCounts
	}
	return w.values.Docs, w.values.Profile, w.values.WordCounts
}

func newQueryStatsWindow(q *format.QueryStats, d format.Descriptor) *queryValuesWindow {
	w := &queryValuesWindow{stats: q, desc: d, path: d.Path(), id: q.Docs[0]}
	for _, delta := range q.Docs {
		w.high += delta
	}
	return w
}

func (e *Engine) queryStatsRoute(profile string) (format.Descriptor, tree, error) {
	if e.manifest.Schema != format.QueryManifestSchema {
		return e.queryRoute(profile)
	}
	l, ok := e.manifest.Language(profile)
	if !ok || l.QueryStats == nil {
		return format.Descriptor{}, tree{}, inconsistent(e.head.Manifest.Path, "no stats root for %s", profile)
	}
	return *l.QueryStats, tree{leaf: format.KindQueryStats, profile: profile}, nil
}

func columnRow(deltas []uint32, want uint32) int {
	var id uint32
	for i, delta := range deltas {
		id += delta
		if id == want {
			return i
		}
		if id > want {
			break
		}
	}
	return -1
}

func (e *Engine) queryValue(ctx context.Context, profile string, id uint32) (format.DocValue, error) {
	root, tr, err := e.queryRoute(profile)
	if err != nil {
		return format.DocValue{}, err
	}
	rec, d, err := e.route(ctx, root, index.DocKey(id), tr)
	if err != nil {
		return format.DocValue{}, err
	}
	return e.queryRow(rec, d, profile, id)
}

func (e *Engine) fragmentRef(ctx context.Context, profile string, id uint32) (format.Descriptor, error) {
	l, ok := e.manifest.Language(profile)
	if !ok || l.FragmentRefs == nil {
		return format.Descriptor{}, inconsistent(e.head.Manifest.Path, "no reference root for %s", profile)
	}
	rec, d, err := e.route(ctx, *l.FragmentRefs, index.DocKey(id), tree{leaf: format.KindFragmentRefs, profile: profile})
	if err != nil {
		return format.Descriptor{}, err
	}
	return fragmentRow(rec, d, id)
}

func (e *Engine) sortRoute(profile string, s *Sort) (format.Descriptor, tree, bool) {
	if s == nil || !format.IsColumnManifest(e.manifest.Schema) {
		return format.Descriptor{}, tree{}, false
	}
	l, _ := e.manifest.Language(profile)
	root, ok := l.SortValues[s.Field]
	return root, tree{leaf: format.KindSortValues, profile: profile, field: s.Field}, ok
}

func applySortRow(result *Result, rec format.Record, field string) {
	if rec == nil {
		return
	}
	v := rec.(*format.SortValues)
	row := columnRow(v.Docs, result.DocID)
	if row >= 0 {
		result.sorts = []format.SortField{{Field: field, Type: v.Type, Value: v.Values[row]}}
	}
}

func (e *Engine) checkColumn(t tree, r format.Record) (string, string, error) {
	var profile string
	var deltas []uint32
	switch v := r.(type) {
	case *format.QueryValues:
		profile, deltas = v.Profile, v.Docs
	case *format.QueryStats:
		profile, deltas = v.Profile, v.Docs
	case *format.FragmentRefs:
		profile, deltas = v.Profile, v.Docs
	case *format.SortValues:
		profile, deltas = v.Profile, v.Docs
		typ := format.SortString
		if v.Type == format.SortTypeNumber {
			typ = format.SortNumber
		}
		if v.Field != t.field || e.manifest.Sorts[v.Field] != typ {
			return "", "", fmt.Errorf("%w: sort column has unexpected field or type", errInconsistent)
		}
	default:
		return "", "", fmt.Errorf("%w: expected column record", errInconsistent)
	}
	if profile != t.profile {
		return "", "", fmt.Errorf("%w: column profile %s, expected %s", errInconsistent, profile, t.profile)
	}
	var last uint32
	for _, d := range deltas {
		last += d
	}
	return index.DocKey(deltas[0]), index.DocKey(last), nil
}
