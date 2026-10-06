package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

// verifyColumns walks the entire column closure, including tables never needed by
// an ordinary query. No newly fetched record is accepted on a partial failure.
func (e *Engine) verifyColumns(ctx context.Context) (paths []string, err error) {
	e.begin()
	defer func() {
		e.end(err)
		if err != nil {
			paths = nil
		}
	}()
	paths = []string{"head.json", e.head.Manifest.Path}
	values := map[uint32]format.DocValue{}
	owners := map[uint32]string{}
	refs := map[uint32]format.Descriptor{}
	filters := map[uint32]map[string]bool{}
	usedSorts := map[string]bool{}
	var walk func(format.Descriptor, tree, *format.DirEntry, int, func(format.Record, string) error) error
	walk = func(d format.Descriptor, t tree, parent *format.DirEntry, depth int, visit func(format.Record, string) error) error {
		if depth > 32 {
			return inconsistent(d.Path(), "directory deeper than 32 levels")
		}
		r, err := e.load(ctx, d, e.checkDir(t, parent))
		if err != nil {
			return err
		}
		paths = append(paths, d.Path())
		for _, en := range r.(*format.Directory).Entries {
			if en.Kind == format.KindDirectory {
				if err := walk(en.Descriptor(), t, &en, depth+1, visit); err != nil {
					return err
				}
			} else {
				leaf, err := e.load(ctx, en.Descriptor(), e.checkLeaf(t, en))
				if err != nil {
					return err
				}
				paths = append(paths, en.Descriptor().Path())
				if err := visit(leaf, en.Descriptor().Path()); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, l := range e.manifest.Languages {
		var count uint64
		var words uint64
		err = walk(*l.QueryValues, tree{leaf: format.KindQueryValues, profile: l.Profile}, nil, 0, func(r format.Record, p string) error {
			q := r.(*format.QueryValues)
			for i, id := range format.ColumnIDs(q.Docs) {
				if _, dup := values[id]; dup {
					return inconsistent(p, "document %d has query values in multiple leaves or profiles", id)
				}
				values[id] = format.DocValue{DocID: id, Language: l.Profile, URL: q.URLs[i], WordCount: q.WordCounts[i]}
				owners[id] = l.Profile
				count++
				words += uint64(q.WordCounts[i])
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if count != uint64(l.Documents) || words != l.TotalWords {
			return nil, inconsistent(e.head.Manifest.Path, "profile %s declares %d documents and %d words, query values hold %d and %d", l.Profile, l.Documents, l.TotalWords, count, words)
		}
		if l.QueryStats != nil {
			seen := map[uint32]bool{}
			err = walk(*l.QueryStats, tree{leaf: format.KindQueryStats, profile: l.Profile}, nil, 0, func(r format.Record, p string) error {
				q := r.(*format.QueryStats)
				for i, id := range format.ColumnIDs(q.Docs) {
					v, ok := values[id]
					if !ok || v.Language != l.Profile || v.WordCount != q.WordCounts[i] || seen[id] {
						return inconsistent(p, "query stats disagree with values for document %d", id)
					}
					seen[id] = true
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			if uint64(len(seen)) != uint64(l.Documents) {
				return nil, inconsistent(e.head.Manifest.Path, "query stats membership differs from profile %s", l.Profile)
			}
		}
		err = walk(*l.FragmentRefs, tree{leaf: format.KindFragmentRefs, profile: l.Profile}, nil, 0, func(r format.Record, p string) error {
			f := r.(*format.FragmentRefs)
			for i, id := range format.ColumnIDs(f.Docs) {
				if owner, ok := owners[id]; !ok || owner != l.Profile {
					return inconsistent(p, "reference document %d has no query values in profile %s", id, l.Profile)
				}
				if _, dup := refs[id]; dup {
					return inconsistent(p, "document %d has duplicate fragment references", id)
				}
				refs[id] = format.Descriptor{Kind: format.KindFragment, Digest: f.Digests[i], StoredSize: f.StoredSizes[i], DecodedSize: f.DecodedSizes[i]}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if l.Postings != (format.Descriptor{}) {
			checkPosting := func(leaf *format.PostingsLeaf, p string) error {
				for _, term := range leaf.Terms {
					var id uint32
					for _, posting := range term.Docs {
						id += posting.DocDelta
						v, ok := values[id]
						if !ok || v.Language != l.Profile || v.WordCount != posting.WordCount {
							return inconsistent(p, "postings document %d (%d words) disagrees with query values", id, posting.WordCount)
						}
					}
				}
				return nil
			}
			err = walk(l.Postings, tree{leaf: format.KindPostings, profile: l.Profile}, nil, 0, func(r format.Record, p string) error {
				if leaf, ok := r.(*format.PostingsLeaf); ok {
					return checkPosting(leaf, p)
				}
				root, ok := r.(*format.PostingsRoot)
				if !ok {
					return inconsistent(p, "unexpected postings record")
				}
				var count uint64
				if err := walk(root.Blocks.Descriptor(), tree{leaf: format.KindPostings, profile: l.Profile, hotKey: root.Key}, nil, 0, func(r format.Record, p string) error {
					leaf := r.(*format.PostingsLeaf)
					count += uint64(len(leaf.Terms[0].Docs))
					if count > uint64(root.DF) {
						return inconsistent(p, "hot blocks exceed wrapper DF")
					}
					return checkPosting(leaf, p)
				}); err != nil {
					return err
				}
				if count != uint64(root.DF) {
					return inconsistent(p, "hot blocks do not equal wrapper DF")
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
		if l.Filters != nil {
			err = walk(*l.Filters, tree{leaf: format.KindFilters, profile: l.Profile}, nil, 0, func(r format.Record, p string) error {
				for _, m := range r.(*format.FilterLeaf).Memberships {
					for _, id := range m.IDs() {
						if owner, ok := owners[id]; !ok || owner != l.Profile {
							return inconsistent(p, "filter document %d has no query values in profile %s", id, l.Profile)
						}
						if filters[id] == nil {
							filters[id] = map[string]bool{}
						}
						if filters[id][m.Key()] {
							return inconsistent(p, "duplicate filter membership for document %d", id)
						}
						filters[id][m.Key()] = true
					}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
		fields := make([]string, 0, len(l.SortValues))
		for field := range l.SortValues {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		for _, field := range fields {
			seen := map[uint32]bool{}
			err = walk(l.SortValues[field], tree{leaf: format.KindSortValues, profile: l.Profile, field: field}, nil, 0, func(r format.Record, p string) error {
				s := r.(*format.SortValues)
				typ := format.SortString
				if s.Type == format.SortTypeNumber {
					typ = format.SortNumber
				}
				if e.manifest.Sorts[field] != typ {
					return inconsistent(p, "sort %s type disagrees with manifest", field)
				}
				for _, id := range format.ColumnIDs(s.Docs) {
					if owner, ok := owners[id]; !ok || owner != l.Profile || seen[id] {
						return inconsistent(p, "sort %s has duplicate or foreign document %d", field, id)
					}
					seen[id] = true
				}
				usedSorts[field] = true
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	for field := range e.manifest.Sorts {
		if !usedSorts[field] {
			return nil, inconsistent(e.head.Manifest.Path, "manifest sort field %q is used by no document", field)
		}
	}
	ids := make([]uint32, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		v := values[id]
		d, ok := refs[id]
		if !ok {
			return nil, inconsistent(e.head.Manifest.Path, "document %d lacks fragment reference", id)
		}
		_, err = e.load(ctx, d, func(r format.Record) error {
			f, ok := r.(*format.Fragment)
			if !ok || f.DocID != id || f.URL != v.URL || uint64(len(f.Spans)) != uint64(v.WordCount) {
				return fmt.Errorf("%w: fragment does not match document %d URL or length", errInconsistent, id)
			}
			n := 0
			for _, filter := range f.Filters {
				for _, value := range filter.Values {
					if !filters[id][format.FilterKey(filter.Field, value)] {
						return fmt.Errorf("%w: fragment document %d lists filter without membership", errInconsistent, id)
					}
					n++
				}
			}
			if n != len(filters[id]) {
				return fmt.Errorf("%w: fragment document %d filter memberships differ", errInconsistent, id)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		paths = append(paths, d.Path())
	}
	for _, r := range e.manifest.Client {
		b, fetchErr := e.fetcher.Fetch(ctx, r.Path, int64(r.Size))
		if fetchErr != nil {
			return nil, wrap(r.Path, fetchErr)
		}
		sum := sha256.Sum256(b)
		if uint64(len(b)) != uint64(r.Size) || hex.EncodeToString(sum[:]) != r.Digest {
			return nil, &Error{Path: r.Path, Code: format.CodeDigest, Err: errors.New("client asset does not match the manifest")}
		}
		paths = append(paths, r.Path)
	}
	sort.Strings(paths)
	// Directories can be shared by identical trees; the closure is a set.
	out := paths[:0]
	for _, p := range paths {
		if len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out, nil
}
