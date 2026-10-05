package search

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

type filterStep struct {
	Need *recordNeed
	Done bool
	IDs  map[uint32]bool
	Pass bool
}

// filterCursor retains a membership lookup or one document's predicate offsets.
// Its filterSets and cache transaction belong to the outer query.
type filterCursor struct {
	f          *filterSets
	request    *requestState
	transition *engineTransition
	owner      *dataState
	filters    []Filter
	id         uint32
	filter     int
	phase      uint8
	value      int
	docsOnly   bool
	key        string
	route      *routeCursor
	need       *recordNeed
	done       bool
	terminal   error
}

// borrowFilterCursor is for native calls and an outer operation's immutable
// request copy. Standalone suspended cursors copy caller-owned predicates.
func borrowFilterCursor(f *filterSets, filters []Filter, id uint32) *filterCursor {
	c := &filterCursor{f: f, filters: filters, id: id}
	if f.e != nil {
		c.request, c.transition, c.owner = f.e.request, f.e.transition, f.e.dataOwner
	}
	return c
}
func newFilterCursor(f *filterSets, filters []Filter, id uint32) *filterCursor {
	c := borrowFilterCursor(f, nil, id)
	c.filters = make([]Filter, len(filters))
	for i, flt := range filters {
		c.filters[i] = Filter{Field: flt.Field, Any: append([]string(nil), flt.Any...), All: append([]string(nil), flt.All...), None: append([]string(nil), flt.None...)}
	}
	return c
}
func newFilterDocsCursor(f *filterSets, field, value string) *filterCursor {
	c := borrowFilterCursor(f, nil, 0)
	c.docsOnly, c.key = true, format.FilterKey(field, value)
	return c
}
func (c *filterCursor) path() string {
	if c.f.lang.Filters == nil {
		return "filters"
	}
	return c.f.lang.Filters.Path()
}
func (c *filterCursor) sameOwner() bool {
	if c.f.e == nil {
		return c.request == nil && c.transition == nil && c.owner == nil
	}
	return c.f.e.request == c.request && c.f.e.transition == c.transition && c.f.e.dataOwner == c.owner
}
func (c *filterCursor) live() bool {
	return c.sameOwner() && (c.f.e == nil || c.request != nil)
}
func (c *filterCursor) close() {
	if c.route != nil {
		c.route.close()
	}
	c.route, c.need, c.filters = nil, nil, nil
	c.key = ""
	c.done = true
}
func (c *filterCursor) fail(err error) (filterStep, error) {
	c.close()
	c.terminal = err
	return filterStep{}, err
}
func (c *filterCursor) finish(ids map[uint32]bool, pass bool) filterStep {
	c.close()
	return filterStep{Done: true, IDs: ids, Pass: pass}
}
func (c *filterCursor) waiting(n *recordNeed) filterStep {
	v := *n
	c.need = &v
	out := v
	return filterStep{Need: &out}
}
func (c *filterCursor) next(ctx context.Context) (filterStep, error) { return c.advance(ctx, true) }
func (c *filterCursor) advance(ctx context.Context, host bool) (filterStep, error) {
	if c.terminal != nil {
		return filterStep{}, c.terminal
	}
	// Native memoised/absent-root paths never needed a request. Host work
	// still requires a live request; any routed lookup checks its own owner.
	if !c.sameOwner() || host && !c.live() {
		return c.fail(inconsistent(c.path(), "filter request ended"))
	}
	if host {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.path(), err))
		}
		if !c.live() {
			return c.fail(inconsistent(c.path(), "filter request replaced"))
		}
	}
	if c.done {
		return filterStep{Done: true}, nil
	}
	if c.need != nil {
		n := *c.need
		return filterStep{Need: &n}, nil
	}
	if c.docsOnly {
		ids, n, err := c.lookup(ctx, c.key)
		if err != nil {
			return c.fail(err)
		}
		if n != nil {
			return c.waiting(n), nil
		}
		return c.finish(ids, false), nil
	}
	for c.filter < len(c.filters) {
		flt := c.filters[c.filter]
		var values []string
		switch c.phase {
		case 0:
			values = flt.Any
		case 1:
			values = flt.All
		case 2:
			values = flt.None
		}
		if c.value == len(values) {
			if c.phase == 0 && len(values) > 0 {
				return c.finish(nil, false), nil
			}
			c.phase++
			c.value = 0
			if c.phase == 3 {
				c.phase = 0
				c.filter++
			}
			continue
		}
		ids, n, err := c.lookup(ctx, format.FilterKey(flt.Field, values[c.value]))
		if err != nil {
			return c.fail(err)
		}
		if n != nil {
			return c.waiting(n), nil
		}
		hit := ids[c.id]
		if c.phase == 0 && hit {
			c.phase, c.value = 1, 0
			continue
		}
		if c.phase == 1 && !hit || c.phase == 2 && hit {
			return c.finish(nil, false), nil
		}
		c.value++
	}
	return c.finish(nil, true), nil
}
func (c *filterCursor) lookup(ctx context.Context, key string) (map[uint32]bool, *recordNeed, error) {
	if ids, ok := c.f.ids[key]; ok {
		return ids, nil, nil
	}
	var membership *format.FilterMembership
	if c.f.lang.Filters != nil {
		if c.f.e == nil {
			return nil, nil, inconsistent(c.path(), "uncached filter matching needs an engine")
		}
		if c.route == nil {
			c.route = newRouteCursor(c.f.e, *c.f.lang.Filters, key, tree{leaf: format.KindFilters, profile: c.f.lang.Profile})
		}
		s, err := c.route.advance(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		if !c.live() {
			return nil, nil, inconsistent(c.path(), "filter request replaced")
		}
		if s.Need != nil {
			return nil, s.Need, nil
		}
		c.route.close()
		c.route = nil
		if s.Record != nil {
			ms := s.Record.(*format.FilterLeaf).Memberships
			i := sort.Search(len(ms), func(i int) bool { return ms[i].Key() >= key })
			if i < len(ms) && ms[i].Key() == key {
				membership = &ms[i]
			}
		}
	}
	ids := map[uint32]bool{}
	if membership != nil {
		var id uint32
		for _, delta := range membership.Docs {
			id += delta
			ids[id] = true
		}
	}
	c.f.ids[key] = ids
	return ids, nil, nil
}
func (c *filterCursor) supply(ctx context.Context, n recordNeed, b []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.done || !c.live() || c.need == nil || *c.need != n || c.route == nil {
		return fail(inconsistent(c.path(), "unexpected filter supply"))
	}
	if err := c.route.supply(ctx, n, b, fetchErr); err != nil {
		return fail(err)
	}
	c.need = nil
	if !c.live() {
		return fail(inconsistent(c.path(), "filter request replaced"))
	}
	return nil
}
func (c *filterCursor) run(ctx context.Context) (filterStep, error) {
	defer c.close()
	for {
		s, err := c.advance(ctx, false)
		if err != nil || s.Done {
			return s, err
		}
		n := *s.Need
		b, fetchErr := c.f.e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
		if err := c.supply(ctx, n, b, fetchErr); err != nil {
			return filterStep{}, err
		}
	}
}
