package tree

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

type Delta struct{ Added, Removed []format.Descriptor }

func sortDescriptors(ds []format.Descriptor) {
	sort.Slice(ds, func(i, j int) bool { return ds[i].Digest < ds[j].Digest })
}

// Diff compares descriptors at each height before expanding changed nodes.
// Equal subtrees are never fetched; leaf payloads are not needed for a diff.
func Diff(ctx context.Context, fetch Fetch, c Collection, old, next format.Root) (Delta, error) {
	if e := ctx.Err(); e != nil {
		return Delta{}, e
	}
	if e := checkRoot(c, old); e != nil {
		return Delta{}, e
	}
	if e := checkRoot(c, next); e != nil {
		return Delta{}, e
	}
	if sameRoot(old, next) {
		return Delta{}, nil
	}
	l := newLoader(ctx, fetch, c)
	height := old.Level
	if next.Level > height {
		height = next.Level
	}
	var left, right []format.Entry
	result := Delta{}
	for level := int(height) - 1; level >= 0; level-- {
		if int(old.Level)-1 == level {
			left = old.Entries
		}
		if int(next.Level)-1 == level {
			right = next.Entries
		}
		a, b := map[format.Digest]format.Entry{}, map[format.Digest]format.Entry{}
		for _, entry := range left {
			a[entry.Child.Digest] = entry
		}
		for _, entry := range right {
			b[entry.Child.Digest] = entry
		}
		var lowerLeft, lowerRight []format.Entry
		for _, entry := range left {
			other, shared := b[entry.Child.Digest]
			if shared {
				if entry.Child != other.Child {
					return Delta{}, fail(format.CodeDescriptor, "conflicting descriptor")
				}
				if !sameEntry(entry, other) {
					return Delta{}, fail(format.CodeInvalid, "shared object has different parent context")
				}
				continue
			}
			result.Removed = append(result.Removed, entry.Child)
			if level > 0 {
				children, e := l.node(entry, uint8(level))
				if e != nil {
					return Delta{}, e
				}
				lowerLeft = append(lowerLeft, children...)
			}
		}
		for _, entry := range right {
			if _, shared := a[entry.Child.Digest]; shared {
				continue
			}
			result.Added = append(result.Added, entry.Child)
			if level > 0 {
				children, e := l.node(entry, uint8(level))
				if e != nil {
					return Delta{}, e
				}
				lowerRight = append(lowerRight, children...)
			}
		}
		left, right = lowerLeft, lowerRight
	}
	sortDescriptors(result.Added)
	sortDescriptors(result.Removed)
	return result, nil
}
