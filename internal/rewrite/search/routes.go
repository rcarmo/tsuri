package search

import (
	"context"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

type routeSpan struct {
	Low, High *format.Key
	Prefix    string
	IDs       []uint32
}
type routeFrame struct {
	entries []format.Entry
	index   int
	level   uint8
}
type routeCursor struct {
	q             *objectRequest
	collection    tree.Collection
	span          routeSpan
	stack         []routeFrame
	loading       *recordCursor
	path          string
	terminal      error
	yielded, done bool
}
type routeStep struct {
	Need       *Need
	Leaf       format.Record
	Descriptor format.Descriptor
	Done       bool
}

func cloneRouteKey(k format.Key) format.Key {
	k.Text = strings.Clone(k.Text)
	k.Digest = format.Digest(strings.Clone(string(k.Digest)))
	return k
}
func cloneRouteEntry(e format.Entry) format.Entry {
	e.Low = cloneRouteKey(e.Low)
	e.High = cloneRouteKey(e.High)
	e.Child.Digest = format.Digest(strings.Clone(string(e.Child.Digest)))
	e.Aggregate = append([]uint64(nil), e.Aggregate...)
	return e
}
func (s routeSpan) entries(entries []format.Entry) []format.Entry {
	start := 0
	if s.Low != nil {
		start = sort.Search(len(entries), func(i int) bool { return format.Compare(entries[i].High, *s.Low) >= 0 })
	}
	if s.Prefix != "" {
		start = sort.Search(len(entries), func(i int) bool { return entries[i].High.Text >= s.Prefix })
	}
	var selected []format.Entry
	for _, e := range entries[start:] {
		if s.High != nil && format.Compare(e.Low, *s.High) > 0 {
			break
		}
		if s.Prefix != "" && e.Low.Text > s.Prefix && !strings.HasPrefix(e.Low.Text, s.Prefix) {
			break
		}
		if s.IDs != nil {
			i := sort.Search(len(s.IDs), func(i int) bool { return s.IDs[i] >= e.Low.ID })
			if i == len(s.IDs) || s.IDs[i] > e.High.ID {
				continue
			}
		}
		selected = append(selected, cloneRouteEntry(e))
	}
	return selected
}
func newRoute(ctx context.Context, q *objectRequest, c tree.Collection, root format.Root, span routeSpan) (*routeCursor, error) {
	path := q.e.head.Manifest.Path
	fail := func(err error) (*routeCursor, error) { q.abort(); return nil, wrap(path, err) }
	if err := q.guard(ctx); err != nil {
		return fail(err)
	}
	if c.Context.Private || c.Role >= 64 {
		return fail(failure(path, format.CodeDescriptor, "private collection in public reader"))
	}
	if err := tree.CheckRoot(c, root); err != nil {
		return fail(err)
	}
	for _, key := range []*format.Key{span.Low, span.High} {
		if key != nil {
			if err := tree.CheckKey(c, *key); err != nil {
				return fail(err)
			}
		}
	}
	if span.Low != nil && span.High != nil && format.Compare(*span.Low, *span.High) > 0 {
		return fail(failure(path, format.CodeInvalid, "inverted route bounds"))
	}
	if span.Prefix != "" {
		if c.Role != format.RoleTerms || span.Low != nil || span.High != nil {
			return fail(failure(path, format.CodeInvalid, "prefix requires an unbounded terms route"))
		}
		if err := tree.CheckKey(c, format.TextKey(span.Prefix)); err != nil {
			return fail(err)
		}
	}
	if span.IDs != nil {
		if c.Role != format.RoleSorts && c.Role != format.RoleStats && c.Role != format.RoleValues && c.Role != format.RoleMembers {
			return fail(failure(path, format.CodeInvalid, "candidate IDs require an ID collection"))
		}
		for i, id := range span.IDs {
			if err := tree.CheckKey(c, format.IDKey(id)); err != nil {
				return fail(err)
			}
			if i > 0 && id <= span.IDs[i-1] {
				return fail(failure(path, format.CodeOrder, "candidate IDs must increase"))
			}
		}
		span.IDs = append(make([]uint32, 0, len(span.IDs)), span.IDs...)
	}
	if span.Low != nil {
		key := cloneRouteKey(*span.Low)
		span.Low = &key
	}
	if span.High != nil {
		key := cloneRouteKey(*span.High)
		span.High = &key
	}
	span.Prefix = strings.Clone(span.Prefix)
	if c.Context.Analyser == "" {
		c.Context.Analyser = format.Analyser
	}
	cursor := &routeCursor{q: q, collection: c, span: span, path: path}
	if len(root.Entries) > 0 {
		cursor.stack = []routeFrame{{entries: span.entries(root.Entries), level: root.Level - 1}}
	}
	if q.routes == nil {
		q.routes = map[*routeCursor]struct{}{}
	}
	q.routes[cursor] = struct{}{}
	return cursor, nil
}
func (c *routeCursor) release() {
	if c.loading != nil {
		c.loading.close()
		c.loading = nil
	}
	c.stack = nil
	c.yielded = false
	c.done = true
	delete(c.q.routes, c)
}
func (c *routeCursor) fail(err error) (routeStep, error) {
	c.q.abort()
	c.release()
	c.terminal = err
	return routeStep{}, err
}
func (c *routeCursor) Close() {
	if !c.done {
		_, _ = c.fail(failure(c.path, CodeInconsistent, "route cursor closed"))
	}
}
func (c *routeCursor) Next(ctx context.Context) (routeStep, error) {
	if c.terminal != nil {
		return routeStep{}, c.terminal
	}
	if err := c.q.guard(ctx); err != nil {
		return c.fail(wrap(c.path, err))
	}
	if c.done {
		return routeStep{Done: true}, nil
	}
	if c.yielded {
		c.loading.close()
		c.loading = nil
		c.yielded = false
	}
	for {
		if c.loading == nil {
			for len(c.stack) > 0 && c.stack[len(c.stack)-1].index == len(c.stack[len(c.stack)-1].entries) {
				n := len(c.stack) - 1
				c.stack[n] = routeFrame{}
				c.stack = c.stack[:n]
			}
			if len(c.stack) == 0 {
				c.release()
				return routeStep{Done: true}, nil
			}
			if len(c.stack) >= format.MaxLevels {
				return c.fail(failure(c.path, format.CodeInvalid, "route exceeds eight levels"))
			}
			frame := &c.stack[len(c.stack)-1]
			entry, level := frame.entries[frame.index], frame.level
			frame.entries[frame.index] = format.Entry{}
			frame.index++
			c.path = entry.Child.Path()
			c.loading = c.q.recordCursor(entry.Child, c.collection.Context, func(record format.Record) error { return tree.CheckChild(c.collection, entry, level, record) })
		}
		step, err := c.loading.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			return routeStep{Need: step.Need}, nil
		}
		if node, ok := step.Record.(*format.Node); ok {
			entries := c.span.entries(node.Entries)
			c.stack = append(c.stack, routeFrame{entries: entries, level: node.Level - 1})
			c.loading.close()
			c.loading = nil
			continue
		}
		c.yielded = true
		return routeStep{Leaf: step.Record, Descriptor: c.loading.desc}, nil
	}
}
func (c *routeCursor) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.terminal != nil {
		return c.terminal
	}
	if err := c.q.guard(ctx); err != nil {
		return fail(wrap(c.path, err))
	}
	if c.done || c.yielded || c.loading == nil {
		return fail(failure(c.path, CodeInconsistent, "route has no outstanding supply"))
	}
	if err := c.loading.Supply(ctx, n, raw, fetchErr); err != nil {
		return fail(err)
	}
	return nil
}
func (c *routeCursor) runNext(ctx context.Context) (routeStep, error) {
	for {
		s, err := c.Next(ctx)
		if err != nil {
			return routeStep{}, err
		}
		if s.Need == nil {
			return s, nil
		}
		n := *s.Need
		raw, fetchErr := c.q.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return routeStep{}, err
		}
	}
}
