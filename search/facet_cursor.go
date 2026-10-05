package search

import (
	"context"

	"gitea.local/rcarmo/tsuri/format"
)

type membershipStep struct {
	Need *recordNeed
	Done bool
	Row  *format.FilterMembership
}
type membershipFrame struct {
	dir   *format.Directory
	next  int
	depth int
}

// membershipCursor borrows each yielded row until the caller consumes it.
// Only active directory frames and the current leaf remain in traversal state.
type membershipCursor struct {
	e          *Engine
	lang       format.LanguageRoot
	request    *requestState
	transition *engineTransition
	owner      *dataState
	stack      []membershipFrame
	leaf       *format.FilterLeaf
	row        int
	started    bool
	desc       format.Descriptor
	check      func(format.Record) error
	depth      int
	ready      format.Record
	load       *recordLoad
	need       *recordNeed
	done       bool
	busy       bool
	terminal   error
}

func newMembershipCursor(e *Engine, lang format.LanguageRoot) *membershipCursor {
	c := &membershipCursor{e: e, lang: lang}
	if e != nil {
		c.request, c.transition, c.owner = e.request, e.transition, e.dataOwner
	}
	return c
}
func (c *membershipCursor) path() string {
	if c.lang.Filters == nil {
		return "filters"
	}
	return c.lang.Filters.Path()
}
func (c *membershipCursor) sameOwner() bool {
	if c.e == nil {
		return c.request == nil && c.transition == nil && c.owner == nil
	}
	return c.e.request == c.request && c.e.transition == c.transition && c.e.dataOwner == c.owner
}
func (c *membershipCursor) live() bool {
	return c.sameOwner() && (c.e == nil || c.request != nil)
}
func (c *membershipCursor) close() {
	c.stack, c.leaf, c.ready, c.load, c.need, c.check = nil, nil, nil, nil, nil, nil
	c.done = true
}
func (c *membershipCursor) fail(err error) (membershipStep, error) {
	c.close()
	if c.terminal == nil {
		c.terminal = err
	}
	return membershipStep{}, c.terminal
}

// membershipContext preserves loader checkpoints, but rejects closure or
// re-entry immediately after a caller's Err callback, before cache admission.
type membershipContext struct {
	context.Context
	cursor *membershipCursor
}

func (ctx membershipContext) Err() error {
	err := ctx.Context.Err()
	c := ctx.cursor
	if c.terminal != nil {
		return c.terminal
	}
	if c.done {
		return inconsistent(c.path(), "membership closed during operation")
	}
	return err
}
func (c *membershipCursor) next(ctx context.Context) (membershipStep, error) {
	return c.advance(ctx, true)
}
func (c *membershipCursor) advance(ctx context.Context, host bool) (membershipStep, error) {
	if c.terminal != nil {
		return membershipStep{}, c.terminal
	}
	if c.busy {
		return c.fail(inconsistent(c.path(), "reentrant membership operation"))
	}
	c.busy = true
	defer func() { c.busy = false }()
	if !c.sameOwner() || host && !c.live() {
		return c.fail(inconsistent(c.path(), "membership request ended"))
	}
	if c.done {
		return membershipStep{Done: true}, nil
	}
	ctx = membershipContext{Context: ctx, cursor: c}
	if host {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.path(), err))
		}
		if !c.live() {
			return c.fail(inconsistent(c.path(), "membership request replaced"))
		}
	}
	if c.need != nil {
		n := *c.need
		return membershipStep{Need: &n}, nil
	}
	t := tree{leaf: format.KindFilters, profile: c.lang.Profile}
	for {
		if !c.started {
			c.started = true
			if c.lang.Filters == nil {
				c.close()
				return membershipStep{Done: true}, nil
			}
			if c.e == nil {
				return c.fail(inconsistent(c.path(), "membership loading needs an engine"))
			}
			c.desc, c.check = *c.lang.Filters, c.e.checkDir(t, nil)
		}
		if c.check != nil && c.ready == nil {
			r, load, err := c.e.lookupRecord(ctx, c.desc, c.check)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.path(), "membership request replaced"))
			}
			if load != nil {
				if c.e.nextToken == ^uint64(0) {
					return c.fail(inconsistent(c.desc.Path(), "record supply token exhausted"))
				}
				c.e.nextToken++
				n := recordNeed{Token: c.e.nextToken, Desc: c.desc}
				c.load, c.need = load, &n
				out := n
				return membershipStep{Need: &out}, nil
			}
			c.ready = r
		}
		if c.ready != nil {
			r := c.ready
			c.ready, c.check = nil, nil
			if d, ok := r.(*format.Directory); ok {
				c.stack = append(c.stack, membershipFrame{dir: d, depth: c.depth})
			} else {
				c.leaf, c.row = r.(*format.FilterLeaf), 0
			}
		}
		if c.leaf != nil {
			if c.row < len(c.leaf.Memberships) {
				row := &c.leaf.Memberships[c.row]
				c.row++
				return membershipStep{Row: row}, nil
			}
			c.leaf = nil
		}
		for len(c.stack) > 0 && c.stack[len(c.stack)-1].next == len(c.stack[len(c.stack)-1].dir.Entries) {
			last := len(c.stack) - 1
			c.stack[last] = membershipFrame{}
			c.stack = c.stack[:last]
		}
		if len(c.stack) == 0 {
			c.close()
			return membershipStep{Done: true}, nil
		}
		frame := &c.stack[len(c.stack)-1]
		en := frame.dir.Entries[frame.next]
		frame.next++
		c.desc = en.Descriptor()
		if en.Kind == format.KindDirectory {
			c.depth = frame.depth + 1
			if c.depth > 16 {
				return c.fail(inconsistent(c.desc.Path(), "directory deeper than 16 levels"))
			}
			c.check = c.e.checkDir(t, &en)
		} else {
			c.check = c.e.checkLeaf(t, en)
		}
	}
}
func (c *membershipCursor) supply(ctx context.Context, n recordNeed, b []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.busy {
		return fail(inconsistent(c.path(), "reentrant membership operation"))
	}
	c.busy = true
	defer func() { c.busy = false }()
	if c.done || !c.live() || c.need == nil || *c.need != n || c.load == nil {
		return fail(inconsistent(c.path(), "unexpected membership supply"))
	}
	r, err := c.load.accept(membershipContext{Context: ctx, cursor: c}, b, fetchErr)
	c.load, c.need = nil, nil
	if err != nil {
		return fail(err)
	}
	if !c.live() {
		return fail(inconsistent(c.path(), "membership request replaced"))
	}
	c.ready = r
	return nil
}

// facetCursor keeps partial counts private until all memberships succeed.
// Inclusion callbacks are synchronous. Closure, re-entry and replacement of
// the owning request terminate the operation before another callback.
type facetCursor struct {
	members  *membershipCursor
	in       func(uint32) bool
	counts   map[string]map[string]int
	done     bool
	busy     bool
	terminal error
}
type facetStep struct {
	Need   *recordNeed
	Done   bool
	Counts map[string]map[string]int
}

func newFacetCursor(e *Engine, lang format.LanguageRoot, in func(uint32) bool) *facetCursor {
	return &facetCursor{members: newMembershipCursor(e, lang), in: in, counts: map[string]map[string]int{}}
}
func (c *facetCursor) close() {
	c.members.close()
	c.in, c.counts = nil, nil
	c.done = true
}
func (c *facetCursor) fail(err error) (facetStep, error) {
	c.close()
	if c.terminal == nil {
		c.terminal = err
	}
	return facetStep{}, c.terminal
}
func (c *facetCursor) next(ctx context.Context) (facetStep, error) { return c.advance(ctx, true) }
func (c *facetCursor) advance(ctx context.Context, host bool) (facetStep, error) {
	if c.terminal != nil {
		return facetStep{}, c.terminal
	}
	if c.busy {
		return c.fail(inconsistent(c.members.path(), "reentrant facet operation"))
	}
	c.busy = true
	defer func() { c.busy = false }()
	for {
		s, err := c.members.advance(ctx, host)
		if err != nil {
			return c.fail(err)
		}
		if s.Need != nil {
			return facetStep{Need: s.Need}, nil
		}
		if s.Done {
			out := c.counts
			c.close()
			return facetStep{Done: true, Counts: out}, nil
		}
		m, n := s.Row, 0
		var id uint32
		for _, delta := range m.Docs {
			id += delta
			included := c.in(id)
			if c.terminal != nil || c.done || !c.members.sameOwner() {
				return c.fail(inconsistent(c.members.path(), "facet closed or request replaced"))
			}
			if included {
				n++
			}
		}
		if c.counts[m.Field] == nil {
			c.counts[m.Field] = map[string]int{}
		}
		c.counts[m.Field][m.Value] = n
	}
}
func (c *facetCursor) supply(ctx context.Context, n recordNeed, b []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	if c.busy {
		_, err := c.fail(inconsistent(c.members.path(), "reentrant facet operation"))
		return err
	}
	c.busy = true
	defer func() { c.busy = false }()
	if err := c.members.supply(ctx, n, b, fetchErr); err != nil {
		_, err = c.fail(err)
		return err
	}
	return nil
}
func (c *facetCursor) run(ctx context.Context) (map[string]map[string]int, error) {
	defer c.close()
	for {
		s, err := c.advance(ctx, false)
		if err != nil || s.Done {
			return s.Counts, err
		}
		n := *s.Need
		b, fetchErr := c.members.e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
		if err := c.supply(ctx, n, b, fetchErr); err != nil {
			return nil, err
		}
	}
}
