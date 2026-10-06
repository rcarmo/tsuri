package search

import (
	"context"

	"gitea.local/rcarmo/tsuri/format"
)

type fieldClauseMatch struct {
	Field format.FieldRoot
	Units []hits
	Words map[uint32]uint32
}
type fieldMatcherStep struct {
	Need   *recordNeed
	Done   bool
	Fields []fieldClauseMatch
}

// fieldMatcherCursor uses the existing clause continuation once per field.
// It borrows the outer request and never commits its cache transaction.
type fieldMatcherCursor struct {
	e          *Engine
	lang       format.LanguageRoot
	clause     clause
	request    *requestState
	transition *engineTransition
	owner      *dataState
	field      int
	matcher    *matcher
	child      *matcherCursor
	fields     []fieldClauseMatch
	done       bool
	terminal   error
}

func newFieldMatcherCursor(e *Engine, lang format.LanguageRoot, cl clause) *fieldMatcherCursor {
	lang.Fields = append([]format.FieldRoot(nil), lang.Fields...)
	return &fieldMatcherCursor{e: e, lang: lang, clause: cl, request: e.request, transition: e.transition, owner: e.dataOwner}
}
func (c *fieldMatcherCursor) live() bool {
	return !c.done && c.e.request == c.request && c.e.transition == c.transition && c.e.dataOwner == c.owner
}
func (c *fieldMatcherCursor) close() {
	if c.child != nil {
		c.child.close()
		c.child = nil
	}
	c.matcher = nil
	c.fields = nil
	c.lang.Fields = nil
	c.done = true
}
func (c *fieldMatcherCursor) fail(err error) (fieldMatcherStep, error) {
	c.close()
	if c.terminal == nil {
		c.terminal = err
	}
	return fieldMatcherStep{}, c.terminal
}
func (c *fieldMatcherCursor) next(ctx context.Context) (fieldMatcherStep, error) {
	if c.terminal != nil {
		return fieldMatcherStep{}, c.terminal
	}
	if c.done {
		return fieldMatcherStep{}, inconsistent("", "field matcher closed")
	}
	for {
		if !c.live() {
			return c.fail(inconsistent("", "field matcher request replaced"))
		}
		if err := ctx.Err(); err != nil {
			return c.fail(wrap("", err))
		}
		if !c.live() {
			return c.fail(inconsistent("", "field matcher request replaced"))
		}
		if c.field == len(c.lang.Fields) {
			out := c.fields
			c.fields = nil
			c.close()
			return fieldMatcherStep{Done: true, Fields: out}, nil
		}
		f := c.lang.Fields[c.field]
		if f.Postings == (format.Descriptor{}) {
			c.field++
			continue
		}
		if c.child == nil {
			lang := format.LanguageRoot{Profile: c.lang.Profile, Documents: f.Documents, TotalWords: f.TotalWords, Postings: f.Postings}
			c.matcher = &matcher{e: c.e, lang: lang, words: map[uint32]uint32{}, terms: map[string]*format.TermPostings{}}
			c.child = newMatcherCursor(c.matcher, c.clause)
		}
		step, err := c.child.next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if !c.live() {
			return c.fail(inconsistent(f.Postings.Path(), "field matcher request replaced"))
		}
		if step.Need != nil {
			n := *step.Need
			return fieldMatcherStep{Need: &n}, nil
		}
		if !step.Done {
			return c.fail(inconsistent(f.Postings.Path(), "field clause did not advance"))
		}
		c.fields = append(c.fields, fieldClauseMatch{Field: f, Units: step.Units, Words: c.matcher.words})
		c.child = nil
		c.matcher = nil
		c.field++
	}
}
func (c *fieldMatcherCursor) supply(ctx context.Context, n recordNeed, b []byte, err error) error {
	if c.terminal != nil {
		return c.terminal
	}
	if !c.live() || c.child == nil {
		_, fail := c.fail(inconsistent(n.Desc.Path(), "unexpected field supply"))
		return fail
	}
	if fail := c.child.supply(ctx, n, b, err); fail != nil {
		_, fail = c.fail(fail)
		return fail
	}
	if !c.live() {
		_, fail := c.fail(inconsistent(n.Desc.Path(), "field supply replaced"))
		return fail
	}
	return nil
}
