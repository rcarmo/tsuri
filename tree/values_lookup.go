package tree

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

// ValuesLookup retains one fully validated values leaf for repeated point
// lookups during a native audit. It is operation-local and single-owner;
// its root and fetched objects must remain immutable.
type ValuesLookup struct {
	loader *loader
	root   format.Root
	entry  format.Entry
	rows   []format.ValueRow
}

func NewValuesLookup(ctx context.Context, fetch Fetch, c Collection, root format.Root) (*ValuesLookup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.Role != format.RoleValues {
		return nil, fail(format.CodeInvalid, "values lookup role")
	}
	if err := checkRoot(c, root); err != nil {
		return nil, err
	}
	return &ValuesLookup{loader: newLoader(ctx, fetch, c), root: root}, nil
}

// Lookup returns an owned row; absent IDs and cancellation match Lookup.
func (s *ValuesLookup) Lookup(ctx context.Context, id uint32) (format.ValueRow, bool, error) {
	if err := ctx.Err(); err != nil {
		return format.ValueRow{}, false, err
	}
	if len(s.loader.seen) >= 64 {
		s.loader = newLoader(ctx, s.loader.fetch, s.loader.collection)
	} else {
		s.loader.ctx = ctx
	}
	entries := s.root.Entries
	key := format.IDKey(id)
	for level := s.root.Level; level > 0; level-- {
		i := sort.Search(len(entries), func(i int) bool { return format.Compare(entries[i].High, key) >= 0 })
		if i == len(entries) || format.Compare(key, entries[i].Low) < 0 {
			return format.ValueRow{}, false, nil
		}
		entry := entries[i]
		if level > 1 {
			var err error
			entries, err = s.loader.node(entry, level-1)
			if err != nil {
				return format.ValueRow{}, false, err
			}
			continue
		}
		if s.rows == nil || !sameEntry(s.entry, entry) {
			items, err := s.loader.rows(entry)
			if err != nil {
				return format.ValueRow{}, false, err
			}
			rows := make([]format.ValueRow, len(items))
			for i, item := range items {
				if err := ctx.Err(); err != nil {
					return format.ValueRow{}, false, err
				}
				v, err := s.loader.collection.Value(item)
				if err != nil {
					return format.ValueRow{}, false, err
				}
				rows[i] = v.(format.ValueRow)
			}
			s.entry, s.rows = entry, rows
		}
		j := sort.Search(len(s.rows), func(j int) bool { return s.rows[j].DocDelta >= id })
		if j == len(s.rows) || s.rows[j].DocDelta != id {
			return format.ValueRow{}, false, nil
		}
		return s.rows[j], true, nil
	}
	return format.ValueRow{}, false, nil
}
