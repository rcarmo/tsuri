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
	if e.manifest.Schema != format.ColumnManifestSchema {
		return e.docValue(ctx, id)
	}
	l, ok := e.manifest.Language(profile)
	if !ok || l.QueryValues == nil {
		return format.DocValue{}, inconsistent(e.head.Manifest.Path, "no query root for %s", profile)
	}
	rec, d, err := e.route(ctx, *l.QueryValues, index.DocKey(id), tree{leaf: format.KindQueryValues, profile: profile})
	if err != nil {
		return format.DocValue{}, err
	}
	if rec != nil {
		q := rec.(*format.QueryValues)
		i := columnRow(q.Docs, id)
		if i >= 0 {
			return format.DocValue{DocID: id, Language: profile, URL: q.URLs[i], WordCount: q.WordCounts[i]}, nil
		}
	}
	return format.DocValue{}, inconsistent(d.Path(), "no query values for document %d", id)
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
	if rec != nil {
		r := rec.(*format.FragmentRefs)
		i := columnRow(r.Docs, id)
		if i >= 0 {
			return format.Descriptor{Kind: format.KindFragment, Digest: r.Digests[i], StoredSize: r.StoredSizes[i], DecodedSize: r.DecodedSizes[i]}, nil
		}
	}
	return format.Descriptor{}, inconsistent(d.Path(), "no fragment reference for document %d", id)
}

func (e *Engine) loadSort(ctx context.Context, results []Result, profile string, s *Sort) error {
	if s == nil || e.manifest.Schema != format.ColumnManifestSchema {
		return nil
	}
	l, _ := e.manifest.Language(profile)
	root, ok := l.SortValues[s.Field]
	if !ok {
		return nil
	}
	for i := range results {
		rec, _, err := e.route(ctx, root, index.DocKey(results[i].DocID), tree{leaf: format.KindSortValues, profile: profile, field: s.Field})
		if err != nil {
			return err
		}
		if rec == nil {
			continue
		}
		v := rec.(*format.SortValues)
		row := columnRow(v.Docs, results[i].DocID)
		if row >= 0 {
			results[i].sorts = []format.SortField{{Field: s.Field, Type: v.Type, Value: v.Values[row]}}
		}
	}
	return nil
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
