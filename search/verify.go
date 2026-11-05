package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/fxamacker/cbor/v2"
)

// auditFetcher records paths only. Objects and asset bytes remain operation-local.
type auditFetcher struct {
	source Fetcher
	paths  map[string]bool
}

func (f *auditFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, wrap(path, err)
	}
	raw, err := f.source.Fetch(ctx, path, limit)
	if err != nil {
		return nil, wrap(path, err)
	}
	if int64(len(raw)) > limit {
		return nil, failure(path, format.CodeSize, "audit response exceeds limit")
	}
	if err = ctx.Err(); err != nil {
		return nil, wrap(path, err)
	}
	f.paths[path] = true
	return raw, nil
}

type generationAudit struct {
	e         *Engine
	fetch     *auditFetcher
	seen      map[format.Digest]format.Descriptor
	ids       map[uint32]bool
	urls      map[string]bool
	sortTypes map[string]uint8
}

func (a *generationAudit) inconsistent(message string) error {
	return failure(a.e.head.Manifest.Path, CodeInconsistent, message)
}
func (a *generationAudit) raw(ctx context.Context, d format.Descriptor) ([]byte, error) {
	if old, ok := a.seen[d.Digest]; ok && old != d {
		return nil, failure(d.Path(), format.CodeDescriptor, "conflicting audit descriptor")
	}
	a.seen[d.Digest] = d
	return a.fetch.Fetch(ctx, d.Path(), int64(d.StoredSize))
}
func (a *generationAudit) collection(ctx context.Context, c tree.Collection, root format.Root, visit func(any) error) error {
	path := a.e.head.Manifest.Path
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { path = d.Path(); return a.raw(ctx, d) }
	err := tree.VerifyCanonical(ctx, fetch, c, root, func(item tree.Item) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		value, err := c.Value(item)
		if err != nil {
			return err
		}
		return visit(value)
	})
	if err != nil {
		var existing *Error
		if errors.As(err, &existing) {
			return existing
		}
		return wrap(path, err)
	}
	return nil
}
func (a *generationAudit) asset(ctx context.Context, asset format.Asset) error {
	raw, err := a.fetch.Fetch(ctx, asset.Path, int64(asset.Size))
	if err != nil {
		return err
	}
	if uint64(len(raw)) != uint64(asset.Size) || fmt.Sprintf("%x", sha256.Sum256(raw)) != string(asset.Digest) {
		return failure(asset.Path, format.CodeDigest, "asset size or digest differs")
	}
	return nil
}
func (a *generationAudit) profile(ctx context.Context, p format.Profile) error {
	stats := map[uint32][]format.FieldWords{}
	err := a.collection(ctx, tree.Collection{Role: format.RoleStats, FieldCount: uint32(len(p.Fields)), Context: format.Context{Profile: p.Name}}, p.Stats, func(value any) error {
		row := value.(format.StatRow)
		if a.ids[row.DocDelta] {
			return a.inconsistent("document ID belongs to multiple profiles")
		}
		a.ids[row.DocDelta] = true
		stats[row.DocDelta] = row.Fields
		return nil
	})
	if err != nil {
		return err
	}
	if uint64(len(stats)) != uint64(p.Documents) {
		return a.inconsistent("statistics membership differs from profile documents")
	}
	// Each entry has already been checked against its descendants by the shared
	// contextual reader. Compare the manifest totals with the verified root sums.
	for i, field := range p.Fields {
		var documents, words uint64
		for _, entry := range p.Stats.Entries {
			// Check before adding: the expected totals are upper bounds, so this
			// also rejects overflow without wrapping a forged aggregate sum.
			if entry.Aggregate[2*i] > uint64(field.Documents)-documents || entry.Aggregate[2*i+1] > field.TotalWords-words {
				return a.inconsistent("field totals differ from statistics")
			}
			documents += entry.Aggregate[2*i]
			words += entry.Aggregate[2*i+1]
		}
		if documents != uint64(field.Documents) || words != field.TotalWords {
			return a.inconsistent("field totals differ from statistics")
		}
	}
	values := map[uint32]bool{}
	err = a.collection(ctx, tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: p.Name}}, p.Values, func(value any) error {
		row := value.(format.ValueRow)
		words, ok := stats[row.DocDelta]
		if !ok {
			return a.inconsistent("values ID has no statistics")
		}
		if a.urls[row.URL] {
			return a.inconsistent("duplicate live document URL")
		}
		a.urls[row.URL] = true
		values[row.DocDelta] = true
		if page, ok := p.PageOf(row.DocDelta); !ok || page != row.Fragment {
			return a.inconsistent("page table differs from values")
		}
		raw, err := a.raw(ctx, row.Fragment)
		if err != nil {
			return err
		}
		rec, err := format.DecodeRecord(raw, row.Fragment, format.Context{})
		if err != nil {
			return wrap(row.Fragment.Path(), err)
		}
		f, ok := rec.(*format.Fragment)
		if !ok || f.DocID != row.DocDelta || f.URL != row.URL {
			return failure(row.Fragment.Path(), CodeInconsistent, "fragment identity differs from values")
		}
		for _, w := range words {
			if w.Field == 0 && uint64(w.Words) != uint64(len(f.Spans)) {
				return failure(row.Fragment.Path(), CodeInconsistent, "fragment body length differs from statistics")
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(values) != len(stats) {
		return a.inconsistent("statistics and values IDs differ")
	}
	fieldIndices := make(map[string]int, len(p.Fields))
	for i, f := range p.Fields {
		fieldIndices[f.Name] = i
	}
	{
		err = a.collection(ctx, tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: p.Name}}, p.Terms, func(value any) error {
			term := value.(format.Term)
			fieldIndex, known := fieldIndices[term.Field]
			if !known {
				return a.inconsistent("term field is not configured")
			}
			field := p.Fields[fieldIndex]
			count := uint64(0)
			inlineSize := 2 + auditCBORWidth(term.DF)
			var previous uint32
			check := func(row format.Posting) error {
				count++
				if count > uint64(term.DF) {
					return a.inconsistent("posting count exceeds DF")
				}
				words, ok := stats[row.DocDelta]
				if !ok {
					return a.inconsistent("posting ID has no statistics")
				}
				found := false
				for _, w := range words {
					if int(w.Field) == fieldIndex && w.Words == row.WordCount {
						found = true
						break
					}
				}
				if !found {
					return a.inconsistent("posting field length differs from statistics")
				}
				// Measure the canonical inline body without retaining the whole posting set.
				if inlineSize <= tree.InlineLimit {
					delta := row
					delta.DocDelta = row.DocDelta - previous
					raw, err := cbor.Marshal(delta)
					if err != nil {
						return err
					}
					inlineSize += len(raw)
				}
				previous = row.DocDelta
				return nil
			}
			if term.Body.Chunked {
				err := a.collection(ctx, tree.Collection{Role: format.RolePostings, Context: format.Context{Profile: p.Name, Field: field.Name, Key: term.Key}}, term.Body.Root, func(v any) error { return check(v.(format.Posting)) })
				if err != nil {
					return err
				}
				if inlineSize <= tree.InlineLimit {
					return a.inconsistent("chunked postings fit inline")
				}
			} else {
				var id uint32
				for _, row := range term.Body.Postings {
					if err := ctx.Err(); err != nil {
						return err
					}
					id += row.DocDelta
					row.DocDelta = id
					if err := check(row); err != nil {
						return err
					}
				}
				if inlineSize > tree.InlineLimit {
					return a.inconsistent("inline postings exceed limit")
				}
			}
			if count != uint64(term.DF) {
				return a.inconsistent("posting count differs from DF")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	err = a.collection(ctx, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: p.Name}}, p.Filters, func(value any) error {
		membership := value.(format.Membership)
		count := uint64(0)
		size := 2 + auditCBORWidth(membership.Count)
		var previous uint32
		check := func(id uint32) error {
			count++
			if count > uint64(membership.Count) {
				return a.inconsistent("member count exceeds declaration")
			}
			if !values[id] {
				return a.inconsistent("filter member has no values")
			}
			if size <= tree.InlineLimit {
				size += auditCBORWidth(id - previous)
			}
			previous = id
			return nil
		}
		if membership.Body.Chunked {
			err := a.collection(ctx, tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: p.Name, Field: membership.Field, Value: membership.Value}}, membership.Body.Root, func(v any) error { return check(v.(uint32)) })
			if err != nil {
				return err
			}
			if size <= tree.InlineLimit {
				return a.inconsistent("chunked members fit inline")
			}
		} else {
			var id uint32
			for _, delta := range membership.Body.Docs {
				if err := ctx.Err(); err != nil {
					return err
				}
				id += delta
				if err := check(id); err != nil {
					return err
				}
			}
			if size > tree.InlineLimit {
				return a.inconsistent("inline members exceed limit")
			}
		}
		if count != uint64(membership.Count) {
			return a.inconsistent("member count differs from declaration")
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, root := range p.Sorts {
		if kind, ok := a.sortTypes[root.Field]; ok && kind != root.Type {
			return a.inconsistent("sort type differs across profiles")
		}
		a.sortTypes[root.Field] = root.Type
		err = a.collection(ctx, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: p.Name, Field: root.Field}}, root.Root, func(v any) error {
			if !values[v.(format.SortRow).DocDelta] {
				return a.inconsistent("sort row has no values")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
func auditCBORWidth(n uint32) int {
	switch {
	case n < 24:
		return 1
	case n <= 255:
		return 2
	case n <= 65535:
		return 3
	default:
		return 5
	}
}
func verifyGeneration(ctx context.Context, f Fetcher, ref *format.FileRef) ([]string, error) {
	if f == nil {
		return nil, failure("head.json", format.CodeInvalid, "missing audit fetcher")
	}
	tracking := &auditFetcher{source: f, paths: map[string]bool{}}
	var e *Engine
	var err error
	if ref == nil {
		e, err = Open(ctx, tracking)
	} else {
		e, err = OpenManifest(ctx, tracking, *ref)
	}
	if err != nil {
		return nil, err
	}
	a := &generationAudit{e: e, fetch: tracking, seen: map[format.Digest]format.Descriptor{}, ids: map[uint32]bool{}, urls: map[string]bool{}, sortTypes: map[string]uint8{}}
	for _, asset := range e.manifest.Assets {
		if err = a.asset(ctx, asset); err != nil {
			return nil, err
		}
	}
	for _, p := range e.manifest.Profiles {
		if err = a.profile(ctx, p); err != nil {
			return nil, err
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, wrap(e.head.Manifest.Path, err)
	}
	paths := make([]string, 0, len(tracking.paths))
	for path := range tracking.paths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

// Verify audits all public dependencies and returns sorted unique reachable paths.
func Verify(ctx context.Context, f Fetcher) ([]string, error) { return verifyGeneration(ctx, f, nil) }

// VerifyManifest audits an explicit manifest without reading head.json.
func VerifyManifest(ctx context.Context, f Fetcher, ref format.FileRef) ([]string, error) {
	return verifyGeneration(ctx, f, &ref)
}
