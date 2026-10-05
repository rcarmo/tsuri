package search

import (
	"context"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
)

type recordNeed struct {
	Token uint64
	Desc  format.Descriptor
}
type prefixStep struct {
	Need *recordNeed
	Leaf *format.PostingsLeaf
	Root *format.PostingsRoot
	Done bool
}
type prefixFrame struct {
	directory *format.Directory
	next      int
	depth     int
}

// prefixCursor retains only active directory frames across host fetches.
// It can also enumerate all leaves of one hot-document tree.
// One request owns it; closing the cursor never commits that request.
type prefixCursor struct {
	e             *Engine
	request       *requestState
	prefix        string
	tree          tree
	root          format.Descriptor
	started, done bool
	terminal      error
	frames        []prefixFrame
	waiting       *recordLoad
	need          recordNeed
	depth         int
	ready         format.Record
	expectedDF    uint32 // nonzero for a hot-document tree
	processedDocs uint64
}

func newPrefixCursor(e *Engine, lang format.LanguageRoot, prefix string) *prefixCursor {
	return &prefixCursor{e: e, request: e.request, prefix: prefix, tree: tree{leaf: format.KindPostings, profile: lang.Profile}, root: lang.Postings}
}

func newBlockCursor(e *Engine, root *format.PostingsRoot) *prefixCursor {
	return &prefixCursor{e: e, request: e.request,
		tree: tree{leaf: format.KindPostings, profile: root.Profile, hotKey: root.Key},
		root: root.Blocks.Descriptor(), expectedDF: root.DF}
}

func (c *prefixCursor) close() {
	c.frames = nil
	c.ready = nil
	c.waiting = nil
	c.need = recordNeed{}
	c.done = true
}
func (c *prefixCursor) fail(err error) (prefixStep, error) {
	c.close()
	c.terminal = err
	return prefixStep{}, err
}

func (c *prefixCursor) next(ctx context.Context) (prefixStep, error) {
	if c.terminal != nil {
		return prefixStep{}, c.terminal
	}
	if c.request == nil || c.e.request != c.request {
		return c.fail(inconsistent(c.root.Path(), "prefix cursor request ended"))
	}
	if err := ctx.Err(); err != nil {
		return c.fail(wrap(c.root.Path(), err))
	}
	if c.done {
		return prefixStep{Done: true}, nil
	}
	if c.waiting != nil {
		n := c.need
		return prefixStep{Need: &n}, nil
	}
	for {
		if c.ready != nil {
			r := c.ready
			c.ready = nil
			if d, ok := r.(*format.Directory); ok {
				c.frames = append(c.frames, prefixFrame{directory: d, depth: c.depth})
			} else if root, ok := r.(*format.PostingsRoot); ok {
				return prefixStep{Root: root}, nil
			} else {
				leaf := r.(*format.PostingsLeaf)
				if c.expectedDF != 0 {
					c.processedDocs += uint64(len(leaf.Terms[0].Docs))
					if c.processedDocs > uint64(c.expectedDF) {
						return c.fail(inconsistent(c.root.Path(), "hot blocks exceed wrapper DF"))
					}
				}
				return prefixStep{Leaf: leaf}, nil
			}
		}
		var d format.Descriptor
		var check func(format.Record) error
		if !c.started {
			c.started = true
			if c.root == (format.Descriptor{}) {
				c.close()
				return prefixStep{Done: true}, nil
			}
			d = c.root
			c.depth = 0
			check = c.e.checkDir(c.tree, nil)
		} else {
			found := false
			for len(c.frames) > 0 {
				f := &c.frames[len(c.frames)-1]
				if f.next == len(f.directory.Entries) {
					*f = prefixFrame{}
					c.frames = c.frames[:len(c.frames)-1]
					continue
				}
				en := f.directory.Entries[f.next]
				f.next++
				if !(en.High >= c.prefix && (en.Low < c.prefix || strings.HasPrefix(en.Low, c.prefix))) {
					continue
				}
				d = en.Descriptor()
				c.depth = f.depth + 1
				if en.Kind == format.KindDirectory {
					limit := 16
					if c.tree.hotKey != "" {
						limit = 32
					}
					if c.depth > limit {
						return c.fail(inconsistent(d.Path(), "directory exceeds traversal depth limit"))
					}
					check = c.e.checkDir(c.tree, &en)
				} else {
					check = c.e.checkLeaf(c.tree, en)
				}
				found = true
				break
			}
			if !found {
				if c.expectedDF != 0 && c.processedDocs != uint64(c.expectedDF) {
					return c.fail(inconsistent(c.root.Path(), "hot blocks do not equal wrapper DF"))
				}
				c.close()
				return prefixStep{Done: true}, nil
			}
		}
		r, wait, err := c.e.lookupRecord(ctx, d, check)
		if err != nil {
			return c.fail(err)
		}
		if wait != nil {
			if c.e.nextToken == ^uint64(0) {
				return c.fail(inconsistent(d.Path(), "record token exhausted"))
			}
			c.e.nextToken++
			c.waiting = wait
			c.need = recordNeed{Token: c.e.nextToken, Desc: d}
			n := c.need
			return prefixStep{Need: &n}, nil
		}
		c.ready = r
	}
}

func (c *prefixCursor) supply(ctx context.Context, n recordNeed, b []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	if c.done || c.waiting == nil || c.need != n || c.e.request != c.request {
		_, err := c.fail(inconsistent(c.root.Path(), "unexpected prefix supply"))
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
