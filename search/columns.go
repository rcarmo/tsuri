package search

import (
	"context"
	"fmt"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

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
	if s == nil || e.manifest.Schema != format.ColumnManifestSchema {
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
