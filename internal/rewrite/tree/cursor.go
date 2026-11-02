package tree

import (
	"sort"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

type frame struct {
	entries []format.Entry
	index   int
	level   uint8
}

// chunkCursor walks object references at one height without flattening the
// unaffected tree. Its stack contains only route nodes, not leaf payloads.
type chunkCursor struct {
	loader *loader
	target uint8
	stack  []frame
}

func seekChunk(l *loader, root format.Root, target uint8, key format.Key) (*chunkCursor, error) {
	c := &chunkCursor{loader: l, target: target}
	entries, level := root.Entries, root.Level-1
	for {
		if len(entries) == 0 {
			return c, nil
		}
		index := sort.Search(len(entries), func(i int) bool { return format.Compare(entries[i].High, key) >= 0 })
		if index == len(entries) {
			index--
		}
		c.stack = append(c.stack, frame{entries: entries, index: index, level: level})
		if level == target {
			return c, nil
		}
		var e error
		entries, e = l.node(entries[index], level)
		if e != nil {
			return nil, e
		}
		level--
	}
}
func (c *chunkCursor) entry() (format.Entry, bool) {
	if len(c.stack) == 0 {
		return format.Entry{}, false
	}
	f := c.stack[len(c.stack)-1]
	return f.entries[f.index], true
}
func (c *chunkCursor) move(direction int) (bool, error) {
	for len(c.stack) > 0 {
		n := len(c.stack) - 1
		f := &c.stack[n]
		next := f.index + direction
		if next >= 0 && next < len(f.entries) {
			f.index = next
			for f.level > c.target {
				entries, e := c.loader.node(f.entries[f.index], f.level)
				if e != nil {
					return false, e
				}
				index := 0
				if direction < 0 {
					index = len(entries) - 1
				}
				c.stack = append(c.stack, frame{entries: entries, index: index, level: f.level - 1})
				f = &c.stack[len(c.stack)-1]
			}
			return true, nil
		}
		c.stack = c.stack[:n]
	}
	return false, nil
}
func (c *chunkCursor) clone() *chunkCursor {
	return &chunkCursor{loader: c.loader, target: c.target, stack: append([]frame(nil), c.stack...)}
}
