package search

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

type matcherStep struct {
	Need  *recordNeed
	Done  bool
	Units []hits
}

// matcherCursor owns clause offsets and hits, never forward-prefix terms.
// The outer query owns its matcher and cache transaction.
type matcherCursor struct {
	m                   *matcher
	request             *requestState
	transition          *engineTransition
	owner               *dataState
	clause              clause
	word, term, inverse int
	phase               uint8
	seen                map[string]bool
	all                 []hits
	route               *routeCursor
	prefix              *prefixCursor
	blocks              *prefixCursor
	need                *recordNeed
	done                bool
	terminal            error
}

func newMatcherCursor(m *matcher, c clause) *matcherCursor {
	cursor := &matcherCursor{m: m, clause: c, all: make([]hits, len(c.words)), seen: map[string]bool{}}
	if m.e != nil {
		cursor.request, cursor.transition, cursor.owner = m.e.request, m.e.transition, m.e.dataOwner
	}
	return cursor
}
func (c *matcherCursor) live() bool {
	// Cached-only native matching has no engine or request to replace.
	if c.m.e == nil {
		return c.request == nil && c.transition == nil && c.owner == nil
	}
	return c.request != nil && c.m.e.request == c.request && c.m.e.transition == c.transition && c.m.e.dataOwner == c.owner
}
func (c *matcherCursor) close() {
	if c.route != nil {
		c.route.close()
	}
	if c.prefix != nil {
		c.prefix.close()
	}
	if c.blocks != nil {
		c.blocks.close()
	}
	c.route, c.prefix, c.blocks, c.need = nil, nil, nil, nil
	c.clause = clause{}
	c.seen, c.all = nil, nil
	c.done = true
}
func (c *matcherCursor) fail(err error) (matcherStep, error) {
	c.close()
	c.terminal = err
	return matcherStep{}, err
}
func (c *matcherCursor) waiting(n *recordNeed) matcherStep {
	v := *n
	c.need = &v
	out := v
	return matcherStep{Need: &out}
}
func (c *matcherCursor) next(ctx context.Context) (matcherStep, error) { return c.advance(ctx, true) }
func (c *matcherCursor) advance(ctx context.Context, host bool) (matcherStep, error) {
	if c.terminal != nil {
		return matcherStep{}, c.terminal
	}
	if !c.live() {
		return c.fail(inconsistent(c.m.lang.Postings.Path(), "matcher request ended"))
	}
	if host {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.m.lang.Postings.Path(), err))
		}
		if !c.live() {
			return c.fail(inconsistent(c.m.lang.Postings.Path(), "matcher request replaced"))
		}
	}
	if c.done {
		return matcherStep{Done: true}, nil
	}
	if c.need != nil {
		n := *c.need
		return matcherStep{Need: &n}, nil
	}
	for {
		switch c.phase {
		case 0:
			if c.word == len(c.clause.words) {
				if c.clause.prefix != "" && len(c.all) == 1 {
					c.phase = 1
					continue
				}
				return c.finish(), nil
			}
			if c.all[c.word] == nil {
				c.all[c.word] = hits{}
			}
			w := c.clause.words[c.word]
			if c.term == len(w.Terms) {
				c.word++
				c.term = 0
				clear(c.seen)
				continue
			}
			t := w.Terms[c.term]
			if t.Kind == analysis.KindCompound || c.seen[t.Key] {
				c.term++
				continue
			}
			tp, n, err := c.loadTerm(ctx, t.Key)
			if err != nil {
				return c.fail(err)
			}
			if n != nil {
				return c.waiting(n), nil
			}
			addExactHits(tp, t.Variant, c.all[c.word])
			if c.blocks != nil {
				continue
			}
			c.seen[t.Key] = true
			c.term++
		case 1:
			if c.m.e == nil {
				return c.fail(inconsistent(c.m.lang.Postings.Path(), "prefix matching needs an engine"))
			}
			if c.prefix == nil {
				c.prefix = newPrefixCursor(c.m.e, c.m.lang, c.clause.prefix)
			}
			if c.blocks != nil {
				tp, n, err := c.nextBlock(ctx)
				if err != nil {
					return c.fail(err)
				}
				if n != nil {
					return c.waiting(n), nil
				}
				if tp != nil {
					addPrefixHits(tp, c.clause.prefix, false, c.all[0])
				}
				continue
			}
			step, err := c.prefix.next(ctx)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.m.lang.Postings.Path(), "matcher request replaced"))
			}
			if step.Need != nil {
				return c.waiting(step.Need), nil
			}
			if step.Done {
				c.prefix.close()
				c.prefix = nil
				c.phase = 2
				c.inverse = 1
				continue
			}
			if step.Root != nil {
				c.blocks = newBlockCursor(c.m.e, step.Root)
				continue
			}
			leaf := step.Leaf
			p := c.clause.prefix
			i := sort.Search(len(leaf.Terms), func(i int) bool { return leaf.Terms[i].Key >= p })
			for ; i < len(leaf.Terms) && strings.HasPrefix(leaf.Terms[i].Key, p); i++ {
				if err := ctx.Err(); err != nil {
					return c.fail(wrap(c.m.lang.Postings.Path(), err))
				}
				if !c.live() {
					return c.fail(inconsistent(c.m.lang.Postings.Path(), "matcher request replaced"))
				}
				tp := &leaf.Terms[i]
				if err := c.m.record(tp.Key, tp); err != nil {
					return c.fail(err)
				}
				addPrefixHits(tp, p, false, c.all[0])
			}
		case 2:
			p := c.clause.prefix
			// Range over the original string used byte offsets at rune starts.
			for c.inverse < len(p) && !utf8.RuneStart(p[c.inverse]) {
				c.inverse++
			}
			if c.inverse >= len(p) {
				return c.finish(), nil
			}
			tp, n, err := c.loadTerm(ctx, p[:c.inverse])
			if err != nil {
				return c.fail(err)
			}
			if n != nil {
				return c.waiting(n), nil
			}
			if tp != nil {
				addPrefixHits(tp, p, true, c.all[0])
			}
			if c.blocks == nil {
				c.inverse++
			}
		}
	}
}
func (c *matcherCursor) finish() matcherStep {
	out := c.all
	if len(out) > 1 {
		out = phraseUnits(out)
	}
	c.close()
	return matcherStep{Done: true, Units: out}
}
func (c *matcherCursor) loadTerm(ctx context.Context, key string) (*format.TermPostings, *recordNeed, error) {
	if c.blocks != nil {
		return c.nextBlock(ctx)
	}
	if tp, ok := c.m.terms[key]; ok {
		return tp, nil, nil
	}
	if root, ok := c.m.hot[key]; ok {
		c.blocks = newBlockCursor(c.m.e, &root)
		return c.nextBlock(ctx)
	}
	if c.m.e == nil {
		return nil, nil, inconsistent(c.m.lang.Postings.Path(), "uncached matching needs an engine")
	}
	var tp *format.TermPostings
	if c.m.lang.Postings != (format.Descriptor{}) {
		if c.route == nil {
			c.route = newRouteCursor(c.m.e, c.m.lang.Postings, key, tree{leaf: format.KindPostings, profile: c.m.lang.Profile})
		}
		step, err := c.route.advance(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		if !c.live() {
			return nil, nil, inconsistent(c.m.lang.Postings.Path(), "matcher request replaced")
		}
		if step.Need != nil {
			return nil, step.Need, nil
		}
		c.route.close()
		c.route = nil
		if root, ok := step.Record.(*format.PostingsRoot); ok {
			if c.m.hot == nil {
				c.m.hot = map[string]format.PostingsRoot{}
			}
			c.m.hot[key] = *root
			c.blocks = newBlockCursor(c.m.e, root)
			return c.nextBlock(ctx)
		}
		if step.Record != nil {
			terms := step.Record.(*format.PostingsLeaf).Terms
			i := sort.Search(len(terms), func(i int) bool { return terms[i].Key >= key })
			if i < len(terms) && terms[i].Key == key {
				tp = &terms[i]
			}
		}
	}
	if err := c.m.record(key, tp); err != nil {
		return nil, nil, err
	}
	c.m.terms[key] = tp
	return tp, nil, nil
}

// nextBlock consumes one complete document block before advancing the loader.
func (c *matcherCursor) nextBlock(ctx context.Context) (*format.TermPostings, *recordNeed, error) {
	step, err := c.blocks.next(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !c.live() {
		return nil, nil, inconsistent(c.m.lang.Postings.Path(), "matcher request replaced")
	}
	if step.Need != nil {
		return nil, step.Need, nil
	}
	if step.Done {
		c.blocks.close()
		c.blocks = nil
		return nil, nil, nil
	}
	tp := &step.Leaf.Terms[0]
	if err := c.m.record(tp.Key, tp); err != nil {
		return nil, nil, err
	}
	return tp, nil, nil
}

func (c *matcherCursor) supply(ctx context.Context, n recordNeed, b []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.done || !c.live() || c.need == nil || *c.need != n {
		return fail(inconsistent(c.m.lang.Postings.Path(), "unexpected matcher supply"))
	}
	var err error
	if c.blocks != nil {
		err = c.blocks.supply(ctx, n, b, fetchErr)
	} else if c.route != nil {
		err = c.route.supply(ctx, n, b, fetchErr)
	} else {
		err = c.prefix.supply(ctx, n, b, fetchErr)
	}
	c.need = nil
	if err != nil {
		return fail(err)
	}
	if !c.live() {
		return fail(inconsistent(c.m.lang.Postings.Path(), "matcher request replaced"))
	}
	return nil
}
func (c *matcherCursor) run(ctx context.Context) ([]hits, error) {
	defer c.close()
	for {
		step, err := c.advance(ctx, false)
		if err != nil {
			return nil, err
		}
		if step.Done {
			return step.Units, nil
		}
		n := *step.Need
		b, fetchErr := c.m.e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
		if err := c.supply(ctx, n, b, fetchErr); err != nil {
			return nil, err
		}
	}
}

func addExactHits(tp *format.TermPostings, variant bool, into hits) {
	if tp == nil {
		return
	}
	reserveTermPositions(tp, into)
	var id uint32
	for _, d := range tp.Docs {
		id += d.DocDelta
		count := 0
		for _, r := range d.Runs {
			count += len(r.Positions)
		}
		for _, r := range d.Runs {
			v := variant || r.Flags&format.VariantFlag != 0
			x := hit{variant: v, value: float64(r.Weight) * factorFor(v)}
			var pos uint32
			for _, delta := range r.Positions {
				pos += delta
				into.addSized(id, pos, x, count)
			}
		}
	}
}
func addPrefixHits(tp *format.TermPostings, prefix string, inverse bool, into hits) {
	if !inverse {
		reserveTermPositions(tp, into)
	}
	p := float64(utf8.RuneCountInString(prefix))
	factors := make([]float64, len(tp.Surfaces))
	for i, surface := range tp.Surfaces {
		s := analysis.Fold(surface)
		switch {
		case strings.HasPrefix(s, prefix):
			factors[i] = p / float64(utf8.RuneCountInString(s))
		case inverse:
			factors[i] = -1
		default:
			factors[i] = p / float64(utf8.RuneCountInString(tp.Key))
		}
	}
	var id uint32
	for _, d := range tp.Docs {
		id += d.DocDelta
		count := 0
		for _, r := range d.Runs {
			count += len(r.Positions)
		}
		for _, r := range d.Runs {
			f := factors[r.Surface]
			if f < 0 {
				continue
			}
			v := r.Flags&format.VariantFlag != 0
			x := hit{variant: v, value: float64(r.Weight) * f * factorFor(v)}
			var pos uint32
			for _, delta := range r.Positions {
				pos += delta
				into.addSized(id, pos, x, count)
			}
		}
	}
}
func phraseUnits(all []hits) []hits {
	complete := func(doc, p uint32) bool {
		if uint64(p)+uint64(len(all)-1) > uint64(^uint32(0)) {
			return false
		}
		for i := 1; i < len(all); i++ {
			if _, ok := all[i][doc].lookup(p + uint32(i)); !ok {
				return false
			}
		}
		return true
	}
	counts := map[uint32]int{}
	total := 0
	for doc, first := range all[0] {
		for _, occurrence := range first {
			if complete(doc, occurrence.position) {
				counts[doc]++
				total++
			}
		}
	}
	out := make([]hits, len(all))
	for i := range out {
		out[i] = make(hits, len(counts))
		storage := make(positionHits, total)
		offset := 0
		for doc, count := range counts {
			out[i][doc] = storage[offset : offset : offset+count]
			offset += count
		}
	}
	for doc := range counts {
		for _, occurrence := range all[0][doc] {
			p := occurrence.position
			if !complete(doc, p) {
				continue
			}
			for i := range all {
				h, _ := all[i][doc].lookup(p + uint32(i))
				out[i][doc] = append(out[i][doc], positionHit{position: p + uint32(i), value: h.value, variant: h.variant})
			}
		}
	}
	return out
}
