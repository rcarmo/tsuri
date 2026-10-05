package search

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

type routeStep struct {
	Need   *recordNeed
	Record format.Record
	Done   bool
	Desc   format.Descriptor
}

// routeCursor owns only the current record and copied routing metadata.
// Its outer request owns cache admission; closing never commits that request.
type routeCursor struct {
	e                     *Engine
	request               *requestState
	root, d               format.Descriptor
	key                   string
	tree                  tree
	parent                format.DirEntry
	hasParent, leaf, done bool
	depth                 int
	terminal              error
	waiting               *recordLoad
	need                  recordNeed
	ready                 format.Record
}

func newRouteCursor(e *Engine, root format.Descriptor, key string, t tree) *routeCursor {
	return &routeCursor{e: e, request: e.request, root: root, d: root, key: key, tree: t}
}

func (c *routeCursor) close() {
	c.ready = nil
	c.waiting = nil
	c.need = recordNeed{}
	c.parent = format.DirEntry{}
	c.hasParent = false
	c.done = true
}

func (c *routeCursor) fail(err error) (routeStep, error) {
	c.close()
	c.terminal = err
	return routeStep{Desc: c.d}, err
}

func (c *routeCursor) next(ctx context.Context) (routeStep, error) {
	return c.advance(ctx, true)
}

// The native driver has no host wait between supply and advance. It preserves
// the loader's cancellation checkpoints; host-driven advances check on entry.
func (c *routeCursor) advance(ctx context.Context, checkCancellation bool) (routeStep, error) {
	if c.terminal != nil {
		return routeStep{Desc: c.d}, c.terminal
	}
	if c.request == nil || c.e.request != c.request {
		return c.fail(inconsistent(c.root.Path(), "route cursor request ended"))
	}
	if checkCancellation {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.root.Path(), err))
		}
	}
	if c.done {
		return routeStep{Done: true, Desc: c.d}, nil
	}
	if c.waiting != nil {
		n := c.need
		return routeStep{Need: &n, Desc: c.d}, nil
	}
	for {
		if !c.leaf && c.depth > 32 {
			return c.fail(inconsistent(c.d.Path(), "directory deeper than 32 levels"))
		}
		if c.ready == nil {
			var check func(format.Record) error
			if c.leaf {
				check = c.e.checkLeaf(c.tree, c.parent)
			} else {
				var parent *format.DirEntry
				if c.hasParent {
					parent = &c.parent
				}
				check = c.e.checkDir(c.tree, parent)
			}
			r, wait, err := c.e.lookupRecord(ctx, c.d, check)
			if err != nil {
				return c.fail(err)
			}
			if wait != nil {
				if c.e.nextToken == ^uint64(0) {
					return c.fail(inconsistent(c.d.Path(), "record token exhausted"))
				}
				c.e.nextToken++
				c.waiting = wait
				c.need = recordNeed{Token: c.e.nextToken, Desc: c.d}
				n := c.need
				return routeStep{Need: &n, Desc: c.d}, nil
			}
			c.ready = r
		}
		r := c.ready
		c.ready = nil
		if c.leaf {
			c.close()
			return routeStep{Record: r, Desc: c.d}, nil
		}
		dir := r.(*format.Directory)
		i := sort.Search(len(dir.Entries), func(i int) bool { return dir.Entries[i].High >= c.key })
		if i == len(dir.Entries) || dir.Entries[i].Low > c.key {
			c.close()
			return routeStep{Done: true, Desc: c.d}, nil
		}
		// Copy the entry, never a pointer into the directory's backing array.
		c.parent = dir.Entries[i]
		c.hasParent = true
		c.d = c.parent.Descriptor()
		c.leaf = c.parent.Kind != format.KindDirectory
		if !c.leaf {
			c.depth++
		}
	}
}

func (c *routeCursor) supply(ctx context.Context, n recordNeed, b []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	if c.done || c.waiting == nil || c.need != n || c.e.request != c.request {
		_, err := c.fail(inconsistent(c.root.Path(), "unexpected route supply"))
		return err
	}
	r, err := c.waiting.accept(ctx, b, fetchErr)
	c.waiting = nil
	c.need = recordNeed{}
	if err != nil {
		_, err = c.fail(err)
		return err
	}
	c.ready = r
	return nil
}
