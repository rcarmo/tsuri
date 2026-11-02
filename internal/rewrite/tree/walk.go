package tree

import (
	"context"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

// Walk visits rows in order from an optional inclusive lower bound. Returning
// false stops without fetching another chunk. Rows are owned by the recipient;
// the iterator retains route nodes and its current chunk, not prior leaves.
func Walk(ctx context.Context, fetch Fetch, c Collection, root format.Root, lower *format.Key, visit func(Item) (bool, error)) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := checkRoot(c, root); e != nil {
		return e
	}
	if visit == nil {
		return fail(format.CodeInvalid, "missing visitor")
	}
	if lower != nil && !keyValid(c.Role, *lower) {
		return fail(format.CodeInvalid, "walk lower bound")
	}
	if len(root.Entries) == 0 {
		return nil
	}
	key := root.Entries[0].Low
	if lower != nil {
		key = *lower
	}
	if format.Compare(key, root.Entries[len(root.Entries)-1].High) > 0 {
		return nil
	}
	l := newLoader(ctx, fetch, c)
	cursor, e := seekChunk(l, root, 0, key)
	if e != nil {
		return e
	}
	for {
		entry, ok := cursor.entry()
		if !ok {
			return nil
		}
		rows, e := l.rows(entry)
		if e != nil {
			return e
		}
		for _, row := range rows {
			if format.Compare(row.key, key) < 0 {
				continue
			}
			if e = ctx.Err(); e != nil {
				return e
			}
			more, e := visit(row)
			if e != nil {
				return e
			}
			if !more {
				return nil
			}
		}
		more, e := cursor.move(1)
		if e != nil {
			return e
		}
		if !more {
			return nil
		}
	}
}

// Totals reads the checked aggregate carried by an embedded root; it performs
// no fetch and owns the returned aggregate slice.
func Totals(root format.Root) (uint32, []uint64, error) {
	if e := root.Validate(); e != nil {
		return 0, nil, e
	}
	if len(root.Entries) == 0 {
		return 0, nil, nil
	}
	summary, e := nodeSummary(root.Entries, format.Descriptor{})
	if e != nil {
		return 0, nil, e
	}
	return summary.Count, summary.Aggregate, nil
}
