package search

import (
	"context"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
)

// Page selects a zero-based window; a zero limit means 20 results.
type Page struct{ Offset, Limit int }

type Filter struct {
	Field          string
	Any, All, None []string
}
type Sort struct {
	Field      string
	Descending bool
}

// Request selects matches in one exact manifest profile.
type Request struct {
	Text, Profile string
	Filters       []Filter
	Sort          *Sort
	Facets        bool
	Page          *Page
}
type Response struct {
	Total   int
	Results []Result
	Facets  map[string]map[string]int
}
type QueryStep struct {
	Need     *Need
	Done     bool
	Response Response
}

type queryField struct {
	field format.Field
	words map[uint32]uint32
}
type queryClause [][]matchUnit

// QueryCursor owns refresh, matching, ranking and final cache admission.
// Engines and their cursors are single-owner.
type QueryCursor struct {
	e                                     *Engine
	q                                     *objectRequest
	request                               Request
	refresh                               *SnapshotCursor
	matcher                               *fieldMatcher
	profile                               format.Profile
	fields                                []queryField
	clauses                               []matchClause
	matches                               []queryClause
	selection                             *selectionCursor
	valuesOnly                            bool
	clause, field                         int
	need                                  *Need
	done                                  bool
	terminal                              error
	peakCandidates, materialisedPositions int
}

func validateQuery(r Request) error {
	if !utf8.ValidString(r.Text) || !utf8.ValidString(r.Profile) {
		return failure("head.json", format.CodeInvalid, "query text and profile require UTF-8")
	}
	if r.Page != nil && (r.Page.Offset < 0 || r.Page.Limit < 0 || r.Page.Limit > 1000) {
		return failure("head.json", format.CodeInvalid, "invalid result page")
	}
	valid := func(s string) bool { return s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0) }
	for _, f := range r.Filters {
		if !valid(f.Field) {
			return failure("head.json", format.CodeInvalid, "invalid filter field")
		}
		for _, values := range [][]string{f.Any, f.All, f.None} {
			for _, v := range values {
				if !valid(v) {
					return failure("head.json", format.CodeInvalid, "invalid filter value")
				}
			}
		}
	}
	if r.Sort != nil && !valid(r.Sort.Field) {
		return failure("head.json", format.CodeInvalid, "invalid sort field")
	}
	return nil
}

// BeginQuery copies inputs and replaces unfinished query work. Invalid inputs
// fail before replacing work, refreshing metadata or reading objects.
func (e *Engine) BeginQuery(r Request) *QueryCursor {
	c := &QueryCursor{e: e}
	if err := validateQuery(r); err != nil {
		c.terminal = err
		c.done = true
		return c
	}
	if e.data != nil {
		e.data.Close()
	}
	if e.query != nil {
		e.query.Close()
	}
	if e.active != nil {
		e.active.Close()
	}
	if e.request != nil {
		e.request.abort()
	}
	c.request = Request{Text: strings.Clone(r.Text), Profile: strings.Clone(r.Profile), Facets: r.Facets}
	for _, f := range r.Filters {
		copyValues := func(v []string) []string {
			out := make([]string, len(v))
			for i, s := range v {
				out[i] = strings.Clone(s)
			}
			return out
		}
		c.request.Filters = append(c.request.Filters, Filter{Field: strings.Clone(f.Field), Any: copyValues(f.Any), All: copyValues(f.All), None: copyValues(f.None)})
	}
	if r.Sort != nil {
		value := *r.Sort
		value.Field = strings.Clone(value.Field)
		c.request.Sort = &value
	}
	if r.Page != nil {
		page := *r.Page
		if page.Limit == 0 {
			page.Limit = 20
		}
		c.request.Page = &page
	}
	e.query = c
	c.refresh = e.start(true)
	return c
}
func (c *QueryCursor) release() {
	if c.e.query == c {
		c.e.query = nil
	}
	c.q = nil
	c.refresh = nil
	c.matcher = nil
	c.need = nil
	c.fields = nil
	c.clauses = nil
	c.matches = nil
	c.selection = nil
	c.profile = format.Profile{}
	c.request = Request{}
	c.done = true
}
func (c *QueryCursor) fail(err error) (QueryStep, error) {
	if c.refresh != nil {
		c.refresh.Close()
	}
	if c.q != nil {
		c.q.abort()
	}
	c.release()
	c.terminal = err
	return QueryStep{}, err
}
func (c *QueryCursor) Close() {
	if !c.done {
		_, _ = c.fail(failure("head.json", CodeInconsistent, "query closed or replaced"))
	}
}
func (c *QueryCursor) guard(ctx context.Context) error {
	valid := func() bool { return !c.done && c.e.query == c }
	if !valid() {
		return failure("head.json", CodeInconsistent, "query replaced or closed")
	}
	if c.q != nil {
		if err := c.q.guard(ctx); err != nil {
			return wrap("head.json", err)
		}
	} else if err := ctx.Err(); err != nil {
		return wrap("head.json", err)
	}
	if !valid() {
		return failure("head.json", CodeInconsistent, "query replaced or closed")
	}
	return nil
}
func (c *QueryCursor) waiting(n *Need) QueryStep {
	value := *n
	c.need = &value
	out := value
	return QueryStep{Need: &out}
}
func (c *QueryCursor) beginMatching() {
	c.q = c.e.startRequest()
	for _, profile := range c.e.manifest.Profiles {
		if profile.Name == c.request.Profile {
			c.profile = profile
			break
		}
	}
	c.clauses = parseQuery(c.request.Text, c.request.Profile)
	c.fields = make([]queryField, len(c.profile.Fields))
	for i, field := range c.profile.Fields {
		c.fields[i] = queryField{field: field, words: map[uint32]uint32{}}
	}
	c.matches = make([]queryClause, len(c.clauses))
	for i := range c.matches {
		c.matches[i] = make(queryClause, len(c.fields))
	}
}
func (c *QueryCursor) Next(ctx context.Context) (QueryStep, error) {
	if c.terminal != nil {
		return QueryStep{}, c.terminal
	}
	if c.done {
		return QueryStep{Done: true}, nil
	}
	if err := c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if c.need != nil {
		return c.waiting(c.need), nil
	}
	if c.refresh != nil {
		step, err := c.refresh.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if err = c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			return c.waiting(step.Need), nil
		}
		c.refresh = nil
		c.beginMatching()
	}
	for c.clause < len(c.clauses) && len(c.fields) > 0 {
		if err := c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if c.field == len(c.fields) {
			c.field = 0
			c.clause++
			continue
		}
		// A field with no words cannot match a text clause. Its shared terms
		// root may still hold other fields; avoid a redundant scan of those.
		if c.fields[c.field].field.TotalWords == 0 {
			c.field++
			continue
		}
		if c.matcher == nil {
			state := &c.fields[c.field]
			matcher, err := newFieldMatcher(ctx, c.q, c.profile.Name, c.profile.Terms, state.field, c.clauses[c.clause], &state.words)
			if err != nil {
				return c.fail(err)
			}
			c.matcher = matcher
		}
		step, err := c.matcher.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if err = c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			return c.waiting(step.Need), nil
		}
		c.matches[c.clause][c.field] = step.Units
		c.matcher = nil
		c.field++
	}
	if c.selection == nil {
		ids, err := c.matchingIDs(ctx)
		if err != nil {
			return c.fail(err)
		}
		c.selection = newSelection(c, ids)
	}
	step, err := c.selection.Next(ctx)
	if err != nil {
		return c.fail(err)
	}
	if step.Need != nil {
		return c.waiting(step.Need), nil
	}
	response, err := c.materialise(ctx, c.selection.ids, c.selection.selected, c.selection.facets)
	if err != nil {
		return c.fail(err)
	}
	if err = c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if err = c.q.finish(ctx); err != nil {
		return c.fail(err)
	}
	c.release()
	return QueryStep{Done: true, Response: response}, nil
}
func (c *QueryCursor) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.terminal != nil {
		return c.terminal
	}
	if err := c.guard(ctx); err != nil {
		return fail(err)
	}
	if c.need == nil || *c.need != n {
		return fail(failure(n.Path, CodeInconsistent, "unexpected query supply"))
	}
	var err error
	if c.refresh != nil {
		err = c.refresh.Supply(ctx, n, raw, fetchErr)
	} else if c.matcher != nil {
		err = c.matcher.Supply(ctx, n, raw, fetchErr)
	} else if c.selection != nil {
		err = c.selection.Supply(ctx, n, raw, fetchErr)
	} else {
		return fail(failure(n.Path, CodeInconsistent, "query has no outstanding dependency"))
	}
	c.need = nil
	if err != nil {
		return fail(err)
	}
	if err = c.guard(ctx); err != nil {
		return fail(err)
	}
	return nil
}
func (c *QueryCursor) run(ctx context.Context) (Response, error) {
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return Response{}, err
		}
		if step.Done {
			return step.Response, nil
		}
		n := *step.Need
		raw, fetchErr := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return Response{}, err
		}
	}
}

// BeginFilterValues lists stored profile counts through the query lifecycle.
// It reads filter routes without materialising document membership sets.
func (e *Engine) BeginFilterValues(profile string) *QueryCursor {
	c := e.BeginQuery(Request{Profile: profile})
	c.valuesOnly = true
	return c
}

// FilterValues lists profile membership counts.
func (e *Engine) FilterValues(ctx context.Context, profile string) (map[string]map[string]int, error) {
	c := e.BeginFilterValues(profile)
	r, err := c.run(ctx)
	return r.Facets, err
}

// Query executes the same continuation used by staged hosts.
func (e *Engine) Query(ctx context.Context, r Request) (Response, error) {
	return e.BeginQuery(r).run(ctx)
}
func (e *Engine) Search(ctx context.Context, text, profile string) ([]Result, error) {
	r, err := e.Query(ctx, Request{Text: text, Profile: profile})
	return r.Results, err
}
