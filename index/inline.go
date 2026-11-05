package index

import (
	"context"
	"math"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// cborWidth is the byte width of a uint32 or a definite array's length header.
func cborWidth(value uint32) int {
	switch {
	case value < 24:
		return 1
	case value <= math.MaxUint8:
		return 2
	case value <= math.MaxUint16:
		return 3
	default:
		return 5
	}
}

// inlineItems probes the bounded delta-encoded body prefix. Both supported
// bodies encode [0, [row...]], and both use an ID as the first/scalar value.
func inlineItems(ctx context.Context, fetch tree.Fetch, collection tree.Collection, root format.Root, count uint32) ([]tree.Item, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if collection.Role != format.RolePostings && collection.Role != format.RoleMembers {
		return nil, false, invalid(format.CodeInvalid, "inline probe role")
	}
	limit := tree.InlineLimit
	if collection.Role == format.RoleMembers {
		limit = tree.RootLimit
	}
	if uint64(count)+uint64(2+cborWidth(count)) > uint64(limit) {
		return nil, false, nil
	}
	size := 2 + cborWidth(count)
	items := make([]tree.Item, 0)
	var previous uint32
	fits := true
	err := tree.Walk(ctx, fetch, collection, root, nil, func(item tree.Item) (bool, error) {
		id := item.Key().ID
		size += len(item.CBOR()) - cborWidth(id) + cborWidth(id-previous)
		if size > limit {
			fits = false
			return false, nil
		}
		items = append(items, item)
		previous = id
		return true, nil
	})
	if err != nil {
		return nil, false, err
	}
	if fits && uint64(len(items)) != uint64(count) {
		return nil, false, invalid(format.CodeInvalid, "inline probe count differs")
	}
	return items, fits, nil
}

func inlinePostings(ctx context.Context, fetch tree.Fetch, collection tree.Collection, root format.Root, count uint32) ([]format.Posting, bool, error) {
	items, fits, err := inlineItems(ctx, fetch, collection, root, count)
	if err != nil || !fits {
		return nil, fits, err
	}
	postings := make([]format.Posting, 0, len(items))
	for _, item := range items {
		value, err := collection.Value(item)
		if err != nil {
			return nil, false, err
		}
		postings = append(postings, value.(format.Posting))
	}
	return postings, true, nil
}

func inlineMembers(ctx context.Context, fetch tree.Fetch, collection tree.Collection, root format.Root, count uint32) ([]uint32, bool, error) {
	items, fits, err := inlineItems(ctx, fetch, collection, root, count)
	if err != nil || !fits {
		return nil, fits, err
	}
	ids := make([]uint32, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.Key().ID)
	}
	return ids, true, nil
}
