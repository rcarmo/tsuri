package tree

import (
	"context"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

// Describe checks one object and derives its reference metadata without
// traversing children. Its level is zero for a leaf.
func Describe(ctx context.Context, fetch Fetch, c Collection, d format.Descriptor) (format.Entry, uint8, error) {
	if err := ctx.Err(); err != nil {
		return format.Entry{}, 0, err
	}
	if err := c.validate(); err != nil {
		return format.Entry{}, 0, err
	}
	record, err := newLoader(ctx, fetch, c).record(d)
	if err != nil {
		return format.Entry{}, 0, err
	}
	if node, ok := record.(*format.Node); ok {
		if node.Role != c.Role {
			return format.Entry{}, 0, fail(format.CodeInvalid, "node role differs")
		}
		summary, err := nodeSummary(node.Entries, d)
		if err == nil && c.Role == format.RoleStats && len(summary.Aggregate) != int(c.FieldCount)*2 {
			return format.Entry{}, 0, fail(format.CodeInvalid, "statistics reference width differs")
		}
		return summary, node.Level, err
	}
	if d.Kind != c.Role.LeafKind() {
		return format.Entry{}, 0, fail(format.CodeInvalid, "leaf role differs")
	}
	items, err := c.split(record)
	if err != nil {
		return format.Entry{}, 0, err
	}
	summary, err := rowSummary(items, d)
	return summary, 0, err
}
