package tree

import (
	"context"

	"gitea.local/rcarmo/tsuri/format"
)

// BuildStream emits a collection through sink without retaining its objects.
func BuildStream(ctx context.Context, c Collection, next func() (Item, bool, error), sink func(Object) error) (format.Root, error) {
	if err := ctx.Err(); err != nil {
		return format.Root{}, err
	}
	if err := c.validate(); err != nil {
		return format.Root{}, err
	}
	if next == nil || sink == nil {
		return format.Root{}, fail(format.CodeInvalid, "missing stream source or sink")
	}
	bounds, err := Parameters(c.Role, 0)
	if err != nil {
		return format.Root{}, err
	}
	var leaf []Item
	var entries []format.Entry
	var size uint64
	var previous Point
	flush := func() error {
		record, err := c.leaf(leaf)
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		stored, descriptor, err := format.Encode(record)
		if err != nil {
			return err
		}
		if descriptor.Kind == c.Role.LeafKind() {
			if observe := workObserver(ctx).Chunk; observe != nil {
				observe(c.Role, descriptor)
			}
		}
		entry, err := rowSummary(leaf, descriptor)
		if err != nil {
			return err
		}
		if err = sink(Object{Descriptor: descriptor, Stored: stored}); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		entries = append(entries, entry)
		clear(leaf)
		leaf = leaf[:0]
		size = 0
		return nil
	}
	for {
		if err = ctx.Err(); err != nil {
			return format.Root{}, err
		}
		item, ok, err := next()
		if err != nil {
			return format.Root{}, err
		}
		if err = ctx.Err(); err != nil {
			return format.Root{}, err
		}
		if !ok {
			break
		}
		if err = c.checkItem(item); err != nil {
			return format.Root{}, err
		}
		if len(item.data) == 0 || uint64(len(item.data)) > uint64(^uint32(0)) {
			return format.Root{}, fail(format.CodeInvalid, "invalid item size")
		}
		point := Point{Key: item.key, Size: uint32(len(item.data))}
		if _, err = Hash(c.Role, 0, point.Key); err != nil {
			return format.Root{}, err
		}
		if len(leaf) != 0 {
			cmp := format.Compare(previous.Key, point.Key)
			if cmp == 0 {
				return format.Root{}, fail(format.CodeDuplicate, "duplicate tree key")
			}
			if cmp > 0 {
				return format.Root{}, fail(format.CodeOrder, "unordered tree keys")
			}
			hash, err := Hash(c.Role, 0, previous.Key)
			if err != nil {
				return format.Root{}, err
			}
			if size+uint64(point.Size) > uint64(bounds.Max) || probabilisticCut(bounds, size, previous.Size, hash) {
				if err = flush(); err != nil {
					return format.Root{}, err
				}
			}
		}
		leaf = append(leaf, item)
		size += uint64(point.Size)
		previous = point
	}
	if len(leaf) != 0 {
		if err = flush(); err != nil {
			return format.Root{}, err
		}
	}
	b := builder{ctx: ctx, collection: c, sink: func(object Object) error {
		if err := sink(object); err != nil {
			return err
		}
		return ctx.Err()
	}}
	root, err := b.finish(1, entries)
	if err != nil {
		return format.Root{}, err
	}
	if err = ctx.Err(); err != nil {
		return format.Root{}, err
	}
	return root, nil
}
