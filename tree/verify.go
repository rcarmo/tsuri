package tree

import (
	"context"

	"gitea.local/rcarmo/tsuri/format"
)

// cutAudit delays checking an item's boundary until its successor supplies the
// maximum-size lookahead. Streams continue across stored chunk boundaries.
type cutAudit struct {
	bounds            Bounds
	role              format.Role
	level             uint8
	size              uint64
	previous          Point
	boundary, pending bool
	bytes, count      uint64
}

func (a *cutAudit) push(point Point, boundary bool) error {
	if a.pending {
		cmp := format.Compare(a.previous.Key, point.Key)
		if cmp >= 0 {
			return fail(format.CodeOrder, "audit keys must increase")
		}
		hash, err := Hash(a.role, a.level, a.previous.Key)
		if err != nil {
			return err
		}
		expected := a.size+uint64(point.Size) > uint64(a.bounds.Max) || probabilisticCut(a.bounds, a.size, a.previous.Size, hash)
		if expected != a.boundary {
			return fail(format.CodeInvalid, "non-canonical chunk boundary")
		}
		if a.boundary {
			a.size = 0
		}
	}
	a.size += uint64(point.Size)
	a.bytes += uint64(point.Size)
	a.count++
	a.previous = point
	a.boundary = boundary
	a.pending = true
	return nil
}
func arrayWidth(n uint64) uint64 {
	switch {
	case n < 24:
		return 1
	case n <= 255:
		return 2
	case n <= 65535:
		return 3
	case n <= 0xffffffff:
		return 5
	default:
		return 9
	}
}

// VerifyCanonical audits the complete collection and optionally visits owned
// rows. It retains route metadata and one leaf, not a rebuilt encoded closure.
func VerifyCanonical(ctx context.Context, fetch Fetch, c Collection, root format.Root, visit func(Item) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkRoot(c, root); err != nil {
		return err
	}
	if len(root.Entries) == 0 {
		return nil
	}
	audits := make([]cutAudit, root.Level)
	for i := range audits {
		b, err := Parameters(c.Role, uint8(i))
		if err != nil {
			return err
		}
		audits[i] = cutAudit{bounds: b, role: c.Role, level: uint8(i)}
	}
	l := newLoader(ctx, fetch, c)
	var walk func([]format.Entry, uint8) error
	walk = func(entries []format.Entry, level uint8) error {
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if level == 0 {
				rows, err := l.rows(entry)
				if err != nil {
					return err
				}
				for i, row := range rows {
					if err = ctx.Err(); err != nil {
						return err
					}
					if err = audits[0].push(Point{Key: row.key, Size: uint32(len(row.data))}, i == len(rows)-1); err != nil {
						return err
					}
					if visit != nil {
						if err = visit(row); err != nil {
							return err
						}
					}
				}
				continue
			}
			children, err := l.node(entry, level)
			if err != nil {
				return err
			}
			// The current recursive frame owns the route entries. Do not retain decoded
			// nodes once their frame ends or in the loader's global node cache.
			delete(l.cache, entry.Child.Digest)
			for i, child := range children {
				raw, err := canonical.Marshal(child)
				if err != nil {
					return err
				}
				if err = audits[level].push(Point{Key: child.High, Size: uint32(len(raw))}, i == len(children)-1); err != nil {
					return err
				}
			}
			if err = walk(children, level-1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root.Entries, root.Level-1); err != nil {
		return err
	}
	for i, a := range audits {
		if !a.pending || !a.boundary {
			return fail(format.CodeInvalid, "unfinished canonical chunk")
		}
		if i > 0 {
			// At level i the entries could have been the embedded root at height i.
			size, err := rootSize(format.Root{Role: c.Role, Level: uint8(i), Entries: []format.Entry{}})
			if err != nil {
				return err
			}
			if uint64(size)+a.bytes+arrayWidth(a.count)-1 <= uint64(RootLimitFor(c.Role)) {
				return fail(format.CodeInvalid, "unnecessary root level")
			}
		}
	}
	return ctx.Err()
}
