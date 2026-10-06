package search

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

type queryStep struct {
	Need     *dataNeed
	Done     bool
	Response Response
}

// queryCursor owns refresh, one record transaction and private response state.
// dataOwner is shared with result-data operations so either can supersede it.
type queryCursor struct {
	e                *Engine
	owner            *dataState
	expected         *engineTransition
	owned            *requestState
	req              Request
	valuesOnly       bool
	phase            uint8
	lang             format.LanguageRoot
	clauses          []clause
	clause           int
	matcher          *matcher
	match            *matcherCursor
	fieldMatch       *fieldMatcherCursor
	fieldClauses     [][]fieldClauseMatch
	units            []hits
	ranked           map[uint32]*scored
	ids              []uint32
	candidate        map[uint32]bool
	pos              int
	filter           int
	filterPhase      uint8
	value            int
	sets             *filterSets
	predicate        *filterCursor
	resultPending    Result
	valuesWindow     *queryValuesWindow
	positions        []uint32
	weights          []float64
	occurrenceOffset int
	results          []Result
	total            int
	allMatches       map[uint32]bool
	selector         *pageSelector
	selectReturn     uint8
	counts           map[string]map[string]int
	snapshot         *snapshotCursor
	route            *routeCursor
	facets           *facetCursor
	need             *dataNeed
	path             string
	busy             bool
	done             bool
	terminal         error
}

func newQueryCursor(e *Engine, req Request, valuesOnly bool) *queryCursor {
	if e.dataOwner != nil {
		e.dataOwner.live = false
	}
	o := &dataState{live: true}
	e.dataOwner = o
	copyReq := req
	if req.Page != nil {
		p := *req.Page
		copyReq.Page = &p
	}
	copyReq.Filters = make([]Filter, len(req.Filters))
	for i, f := range req.Filters {
		copyReq.Filters[i] = Filter{Field: f.Field, Any: append([]string(nil), f.Any...), All: append([]string(nil), f.All...), None: append([]string(nil), f.None...)}
	}
	if req.Sort != nil {
		s := *req.Sort
		copyReq.Sort = &s
	}
	return &queryCursor{e: e, owner: o, expected: e.transition, req: copyReq, valuesOnly: valuesOnly, path: "head.json"}
}
func (c *queryCursor) live() bool {
	return c.owner.live && c.e.dataOwner == c.owner && c.e.transition == c.expected && (c.owned == nil || c.e.request == c.owned)
}
func (c *queryCursor) clearWork() {
	if c.snapshot != nil {
		c.snapshot.close()
		c.snapshot = nil
	}
	if c.match != nil {
		c.match.close()
		c.match = nil
	}
	if c.fieldMatch != nil {
		c.fieldMatch.close()
		c.fieldMatch = nil
	}
	c.fieldClauses = nil
	if c.predicate != nil {
		c.predicate.close()
		c.predicate = nil
	}
	if c.route != nil {
		c.route.close()
		c.route = nil
	}
	if c.facets != nil {
		c.facets.close()
		c.facets = nil
	}
	c.need, c.matcher, c.sets, c.units, c.ranked, c.ids, c.candidate, c.clauses = nil, nil, nil, nil, nil, nil, nil, nil
	c.req = Request{}
	c.allMatches = nil
	c.selector = nil
	c.resultPending = Result{}
	c.valuesWindow = nil
	c.positions, c.weights = nil, nil
	c.occurrenceOffset = 0
}
func (c *queryCursor) close() {
	c.clearWork()
	if c.owned != nil && c.e.request == c.owned {
		c.owned.abandoned = true
	}
	c.owned = nil
	c.owner.live = false
	if c.e.dataOwner == c.owner {
		c.e.dataOwner = nil
	}
	c.e.reapAbandoned()
	c.results, c.counts = nil, nil
	c.done = true
}
func (c *queryCursor) fail(err error) (queryStep, error) {
	c.close()
	if c.terminal == nil {
		c.terminal = err
	}
	return queryStep{}, c.terminal
}
func (c *queryCursor) finish() queryStep {
	resp := Response{Facets: c.counts, Total: c.total}
	if c.req.Page == nil {
		resp.Total = len(c.results)
	}
	if len(c.results) > 0 {
		resp.Results = c.results
	}
	c.e.end(nil)
	c.owned = nil
	c.expected = c.e.transition
	c.results, c.counts = nil, nil
	c.close()
	return queryStep{Done: true, Response: resp}
}
func (c *queryCursor) waiting(n *recordNeed) queryStep {
	c.path = n.Desc.Path()
	c.need = &dataNeed{Record: n, owner: c.owner}
	return queryStep{Need: cloneDataNeed(c.need)}
}

// childError distinguishes an aborted child from successful phase completion.
// Completed children are consumed and cleared before the next callback.
func (c *queryCursor) childError() error {
	closed := func(done bool, err error) error {
		if err != nil {
			return err
		}
		if done {
			return inconsistent(c.path, "query child closed")
		}
		return nil
	}
	if c.snapshot != nil {
		if err := closed(c.snapshot.done, c.snapshot.terminal); err != nil {
			return err
		}
	}
	if c.fieldMatch != nil {
		if err := closed(c.fieldMatch.done, c.fieldMatch.terminal); err != nil {
			return err
		}
		if c.fieldMatch.child != nil {
			if err := closed(c.fieldMatch.child.done, c.fieldMatch.child.terminal); err != nil {
				return err
			}
		}
	}
	if c.match != nil {
		if err := closed(c.match.done, c.match.terminal); err != nil {
			return err
		}
		if c.match.route != nil {
			if err := closed(c.match.route.done, c.match.route.terminal); err != nil {
				return err
			}
		}
		if c.match.prefix != nil {
			if err := closed(c.match.prefix.done, c.match.prefix.terminal); err != nil {
				return err
			}
		}
	}
	if c.predicate != nil {
		if err := closed(c.predicate.done, c.predicate.terminal); err != nil {
			return err
		}
		if c.predicate.route != nil {
			if err := closed(c.predicate.route.done, c.predicate.route.terminal); err != nil {
				return err
			}
		}
	}
	if c.route != nil {
		if err := closed(c.route.done, c.route.terminal); err != nil {
			return err
		}
	}
	if c.facets != nil {
		if err := closed(c.facets.done, c.facets.terminal); err != nil {
			return err
		}
		if err := closed(c.facets.members.done, c.facets.members.terminal); err != nil {
			return err
		}
	}
	return nil
}

func (c *queryCursor) cancellationPath() string {
	if c.snapshot != nil {
		return c.path
	}
	if c.fieldMatch != nil && c.fieldMatch.child != nil {
		return c.fieldMatch.child.m.lang.Postings.Path()
	}
	if c.match != nil {
		return c.match.m.lang.Postings.Path()
	}
	if c.predicate != nil {
		return c.predicate.path()
	}
	if c.route != nil {
		return c.route.root.Path()
	}
	if c.facets != nil {
		return c.facets.members.path()
	}
	return c.path
}

// queryContext rejects callback-driven closure before children admit records.
// Snapshot transitions are validated by snapshotCursor; it owns those changes.
type queryContext struct {
	context.Context
	c *queryCursor
}

func (ctx queryContext) Err() error {
	err := ctx.Context.Err()
	c := ctx.c
	if c.terminal != nil {
		return c.terminal
	}
	if c.done || !c.owner.live || c.e.dataOwner != c.owner {
		return inconsistent(c.path, "query closed or replaced")
	}
	if childErr := c.childError(); childErr != nil {
		return childErr
	}
	return err
}
func (c *queryCursor) next(ctx context.Context) (queryStep, error) { return c.advance(ctx, true) }
func (c *queryCursor) advance(ctx context.Context, host bool) (queryStep, error) {
	if c.terminal != nil {
		return queryStep{}, c.terminal
	}
	if c.busy {
		return c.fail(inconsistent(c.path, "reentrant query operation"))
	}
	if c.done {
		return queryStep{Done: true}, nil
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "query operation replaced"))
	}
	if err := c.childError(); err != nil {
		return c.fail(err)
	}
	c.busy = true
	defer func() { c.busy = false }()
	ctx = queryContext{Context: ctx, c: c}
	if host {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.cancellationPath(), err))
		}
		if !c.live() {
			return c.fail(inconsistent(c.path, "query operation replaced"))
		}
	}
	if c.need != nil {
		return queryStep{Need: cloneDataNeed(c.need)}, nil
	}
	for {
		switch c.phase {
		case 0:
			if c.req.Page != nil && (c.req.Page.Offset < 0 || c.req.Page.Limit < 0 || c.req.Page.Limit > 1000) {
				return c.fail(&format.Error{Code: format.CodeInvalid, Msg: "invalid result page"})
			}
			if c.snapshot == nil {
				c.snapshot = newSnapshotCursor(c.e, snapshotRefresh, format.FileRef{})
				c.snapshot.parentDataOwner = c.owner
			}
			s, err := c.snapshot.advance(ctx, host)
			if err != nil {
				return c.fail(err)
			}
			if !c.owner.live || c.e.dataOwner != c.owner {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if s.Need != nil {
				c.path = s.Need.Path
				c.need = &dataNeed{Metadata: s.Need, owner: c.owner}
				return queryStep{Need: cloneDataNeed(c.need)}, nil
			}
			c.expected = c.e.transition
			c.snapshot.close()
			c.snapshot = nil
			c.e.begin()
			c.owned = c.e.request
			c.expected = c.e.transition
			var ok bool
			c.lang, ok = c.e.manifest.Language(c.req.Profile)
			if !ok {
				if c.req.Facets || c.valuesOnly {
					c.counts = map[string]map[string]int{}
				}
				return c.finish(), nil
			}
			c.sets = &filterSets{e: c.e, lang: c.lang, ids: map[string]map[uint32]bool{}}
			if c.valuesOnly {
				c.phase = 8
				continue
			}
			c.clauses = parseQuery(c.req.Text, c.req.Profile)
			if len(c.clauses) > 0 {
				c.matcher = &matcher{e: c.e, lang: c.lang, words: map[uint32]uint32{}, terms: map[string]*format.TermPostings{}}
				c.phase = 1
			} else {
				c.candidate = map[uint32]bool{}
				c.phase = 3
			}
		case 1:
			if c.clause == len(c.clauses) {
				if len(c.lang.Fields) != 0 {
					c.ranked = map[uint32]*scored{}
					for id, work := range rankFieldWork(c.fieldClauses) {
						c.ranked[id] = &scored{score: work.score, bodyWords: work.words["body"], fieldWork: work}
					}
					c.fieldClauses = nil
				} else {
					c.ranked = rank(c.units, c.lang, c.matcher.words)
				}
				c.units = nil
				c.ids = make([]uint32, 0, len(c.ranked))
				if c.req.Page == nil {
					c.results = make([]Result, 0, len(c.ranked))
				}
				if n, fits := rankedOccurrenceCount(c.ranked); fits && len(c.req.Filters) == 0 && c.req.Page == nil {
					c.positions = make([]uint32, n)
					c.weights = make([]float64, n)
				}
				for id := range c.ranked {
					c.ids = append(c.ids, id)
				}
				c.phase = 2
				continue
			}
			if len(c.lang.Fields) != 0 {
				if c.fieldMatch == nil {
					c.fieldMatch = newFieldMatcherCursor(c.e, c.lang, c.clauses[c.clause])
				}
				step, err := c.fieldMatch.next(ctx)
				if err != nil {
					return c.fail(err)
				}
				if !c.live() {
					return c.fail(inconsistent(c.path, "field query replaced"))
				}
				if step.Need != nil {
					return c.waiting(step.Need), nil
				}
				c.fieldClauses = append(c.fieldClauses, step.Fields)
				c.fieldMatch = nil
				c.clause++
				continue
			}
			if c.match == nil {
				c.match = newMatcherCursor(c.matcher, c.clauses[c.clause])
			}
			s, err := c.match.advance(ctx, false)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			c.units = append(c.units, s.Units...)
			c.match.close()
			c.match = nil
			c.clause++
		case 2:
			if c.pos == len(c.ids) {
				c.ids = nil
				if c.req.Page == nil {
					c.ranked = nil
				}
				c.positions, c.weights = nil, nil
				sort.Slice(c.results, func(i, j int) bool { return c.results[i].DocID < c.results[j].DocID })
				c.pos = 0
				c.phase = 6
				continue
			}
			id := c.ids[c.pos]
			if len(c.req.Filters) > 0 {
				if c.predicate == nil {
					c.predicate = borrowFilterCursor(c.sets, c.req.Filters, id)
				}
				s, err := c.predicate.advance(ctx, false)
				if err != nil {
					return c.fail(err)
				}
				if !c.live() {
					return c.fail(inconsistent(c.path, "query operation replaced"))
				}
				if s.Need != nil {
					return c.waiting(s.Need), nil
				}
				c.predicate.close()
				c.predicate = nil
				if !s.Pass {
					c.pos++
					*c.ranked[id] = scored{}
					delete(c.ranked, id)
					continue
				}
			}
			c.pos++
			ds := c.ranked[id]
			r := Result{DocID: id, Score: ds.score, profile: c.lang.Profile, wordCount: c.matcher.words[id], Locations: ds.locations}
			if len(c.lang.Fields) != 0 {
				r.wordCount = ds.bodyWords
			}
			if n := len(ds.positions); n != 0 && c.req.Page == nil {
				if c.positions != nil {
					start, end := c.occurrenceOffset, c.occurrenceOffset+n
					r.Positions = c.positions[start:start:end]
					r.Weights = c.weights[start:end:end]
					c.occurrenceOffset = end
				} else {
					r.Positions = make([]uint32, 0, n)
					r.Weights = make([]float64, n)
				}
			}
			if c.req.Page == nil {
				for i, occurrence := range ds.positions {
					r.Positions = append(r.Positions, occurrence.position)
					r.Weights[i] = occurrence.value
				}
			}
			if c.req.Page == nil {
				if ds.fieldWork != nil {
					ds.fieldWork.materialise(&r)
				}
				*ds = scored{}
				delete(c.ranked, id)
			}
			if c.req.Page != nil {
				c.resultPending = r
				c.selectReturn = 2
				c.phase = 9
			} else {
				c.results = append(c.results, r)
			}
		case 3:
			if c.filter == len(c.req.Filters) {
				for id := range c.candidate {
					c.ids = append(c.ids, id)
				}
				sort.Slice(c.ids, func(i, j int) bool { return c.ids[i] < c.ids[j] })
				c.candidate = nil
				c.phase = 4
				continue
			}
			f := c.req.Filters[c.filter]
			vs := f.Any
			if c.filterPhase == 1 {
				vs = f.All
			}
			if c.value == len(vs) {
				c.value = 0
				c.filterPhase++
				if c.filterPhase == 2 {
					c.filterPhase = 0
					c.filter++
				}
				continue
			}
			if c.predicate == nil {
				c.predicate = newFilterDocsCursor(c.sets, f.Field, vs[c.value])
			}
			s, err := c.predicate.advance(ctx, false)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			for id := range s.IDs {
				c.candidate[id] = true
			}
			c.predicate.close()
			c.predicate = nil
			c.value++
		case 4:
			if c.pos == len(c.ids) {
				c.valuesWindow = nil
				c.pos = 0
				c.phase = 6
				continue
			}
			id := c.ids[c.pos]
			if c.predicate == nil {
				c.predicate = borrowFilterCursor(c.sets, c.req.Filters, id)
			}
			s, err := c.predicate.advance(ctx, false)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			c.predicate.close()
			c.predicate = nil
			if !s.Pass {
				c.pos++
				continue
			}
			c.resultPending = Result{DocID: id}
			c.phase = 5
		case 5:
			text := len(c.clauses) > 0
			if text && c.pos == len(c.results) {
				c.valuesWindow = nil
				c.pos = 0
				c.phase = 6
				continue
			}
			id := c.resultPending.DocID
			if text {
				id = c.results[c.pos].DocID
			}
			var v format.DocValue
			var err error
			if c.valuesWindow != nil && id >= c.valuesWindow.id && id <= c.valuesWindow.high {
				c.path = c.valuesWindow.path
				if err := ctx.Err(); err != nil {
					return c.fail(wrap(c.path, err))
				}
				if !c.live() {
					return c.fail(inconsistent(c.path, "query operation replaced"))
				}
				v, err = c.valuesWindow.value(id)
			} else {
				c.valuesWindow = nil
				if c.route == nil {
					root, tr, routeErr := c.e.queryStatsRoute(c.lang.Profile)
					if routeErr != nil {
						return c.fail(routeErr)
					}
					c.route = newRouteCursor(c.e, root, index.DocKey(id), tr)
				}
				s, routeErr := c.route.advance(ctx, false)
				if routeErr != nil {
					return c.fail(routeErr)
				}
				if !c.live() {
					return c.fail(inconsistent(c.path, "query operation replaced"))
				}
				if s.Need != nil {
					return c.waiting(s.Need), nil
				}
				if q, ok := s.Record.(*format.QueryStats); ok {
					c.valuesWindow = newQueryStatsWindow(q, s.Desc)
					v, err = c.valuesWindow.value(id)
				} else if q, ok := s.Record.(*format.QueryValues); ok {
					c.valuesWindow = newQueryValuesWindow(q, s.Desc)
					v, err = c.valuesWindow.value(id)
				} else {
					v, err = c.e.queryRow(s.Record, s.Desc, c.lang.Profile, id)
				}
				c.route.close()
				c.route = nil
			}
			if err != nil {
				return c.fail(err)
			}
			if text {
				if v.Language != c.lang.Profile || v.WordCount != c.matcher.words[v.DocID] {
					return c.fail(inconsistent(c.e.manifest.Documents.Path(), "document %d values disagree with its postings", v.DocID))
				}
				c.results[c.pos].setValues(v)
			} else {
				if v.Language != c.lang.Profile {
					return c.fail(inconsistent(c.e.manifest.Documents.Path(), "filter document %d has values in profile %s, not %s", id, v.Language, c.lang.Profile))
				}
				c.resultPending.profile, c.resultPending.wordCount = v.Language, v.WordCount
				if c.req.Page != nil {
					c.selectReturn = 4
					c.phase = 9
				} else {
					c.results = append(c.results, c.resultPending)
					c.resultPending = Result{}
					c.phase = 4
				}
			}
			c.pos++
		case 6:
			if c.req.Page != nil {
				if c.selector != nil {
					c.results = c.selector.items
					c.selector.items = nil
				}
				c.phase = 7
				continue
			}
			root, tr, ok := c.e.sortRoute(c.lang.Profile, c.req.Sort)
			if !ok || c.pos == len(c.results) {
				c.phase = 7
				continue
			}
			if c.route == nil {
				c.route = newRouteCursor(c.e, root, index.DocKey(c.results[c.pos].DocID), tr)
			}
			s, err := c.route.advance(ctx, false)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			applySortRow(&c.results[c.pos], s.Record, c.req.Sort.Field)
			c.route.close()
			c.route = nil
			c.pos++
		case 7:
			if err := c.e.order(c.results, c.req.Sort); err != nil {
				return c.fail(err)
			}
			if c.req.Page == nil {
				c.total = len(c.results)
			}
			if c.req.Page != nil {
				start := c.req.Page.Offset
				if start > len(c.results) {
					start = len(c.results)
				}
				limit := c.req.Page.Limit
				if limit == 0 {
					limit = 20
				}
				end := len(c.results)
				if limit < end-start {
					end = start + limit
				}
				selected := append([]Result(nil), c.results[start:end]...)
				for i := range selected {
					if ds := c.ranked[selected[i].DocID]; ds != nil {
						if ds.fieldWork != nil {
							ds.fieldWork.materialise(&selected[i])
							continue
						}
						selected[i].Positions = make([]uint32, len(ds.positions))
						selected[i].Weights = make([]float64, len(ds.positions))
						for j, p := range ds.positions {
							selected[i].Positions[j], selected[i].Weights[j] = p.position, p.value
						}
					}
				}
				c.results = selected
				c.ranked = nil
			}
			for i := range c.results {
				c.results[i].generation = c.e.head.Manifest.Digest
			}
			if !c.req.Facets {
				return c.finish(), nil
			}
			c.phase = 8
		case 9:
			if err := ctx.Err(); err != nil {
				return c.fail(wrap(c.cancellationPath(), err))
			}
			if !c.live() {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if c.selector == nil {
				c.selector = newPageSelector(c.req.Page, c.req.Sort, c.e.manifest.Sorts, int(c.lang.Documents))
			}
			if root, tr, ok := c.e.sortRoute(c.lang.Profile, c.req.Sort); ok {
				if c.route == nil {
					c.route = newRouteCursor(c.e, root, index.DocKey(c.resultPending.DocID), tr)
				}
				s, err := c.route.advance(ctx, false)
				if err != nil {
					return c.fail(err)
				}
				if !c.live() {
					return c.fail(inconsistent(c.path, "query operation replaced"))
				}
				if s.Need != nil {
					return c.waiting(s.Need), nil
				}
				applySortRow(&c.resultPending, s.Record, c.req.Sort.Field)
				c.route.close()
				c.route = nil
				if err := c.e.order([]Result{c.resultPending}, c.req.Sort); err != nil {
					return c.fail(err)
				}
			}
			c.total++
			if c.req.Facets {
				if c.allMatches == nil {
					c.allMatches = map[uint32]bool{}
				}
				c.allMatches[c.resultPending.DocID] = true
			}
			if id, dropped := c.selector.offer(c.resultPending); dropped {
				if ds := c.ranked[id]; ds != nil {
					*ds = scored{}
					delete(c.ranked, id)
				}
			}
			c.resultPending = Result{}
			c.phase = c.selectReturn
			continue
		case 8:
			if c.facets == nil {
				in := c.allMatches
				if in == nil {
					in = map[uint32]bool{}
					for _, r := range c.results {
						in[r.DocID] = true
					}
				}
				all := c.valuesOnly
				c.facets = newFacetCursor(c.e, c.lang, func(id uint32) bool { return all || in[id] })
			}
			s, err := c.facets.advance(ctx, host)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() {
				return c.fail(inconsistent(c.path, "query operation replaced"))
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			c.counts = s.Counts
			return c.finish(), nil
		}
	}
}
func (c *queryCursor) supply(ctx context.Context, n *dataNeed, b []byte, fetchErr error) error {
	return c.accept(ctx, n, b, fetchErr, true)
}
func (c *queryCursor) accept(ctx context.Context, n *dataNeed, b []byte, fetchErr error, host bool) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.busy {
		return fail(inconsistent(c.path, "reentrant query operation"))
	}
	if c.done || !c.live() || !sameDataNeed(n, c.need) {
		return fail(inconsistent(c.path, "unexpected query supply"))
	}
	if err := c.childError(); err != nil {
		return fail(err)
	}
	c.busy = true
	defer func() { c.busy = false }()
	ctx = queryContext{Context: ctx, c: c}
	var err error
	switch {
	case n.Metadata != nil:
		err = c.snapshot.accept(ctx, *n.Metadata, b, fetchErr, host)
	case c.fieldMatch != nil:
		err = c.fieldMatch.supply(ctx, *n.Record, b, fetchErr)
	case c.match != nil:
		err = c.match.supply(ctx, *n.Record, b, fetchErr)
	case c.predicate != nil:
		err = c.predicate.supply(ctx, *n.Record, b, fetchErr)
	case c.route != nil:
		err = c.route.supply(ctx, *n.Record, b, fetchErr)
	case c.facets != nil:
		err = c.facets.supply(ctx, *n.Record, b, fetchErr)
	default:
		err = inconsistent(c.path, "query has no waiting child")
	}
	c.need = nil
	if err != nil {
		return fail(err)
	}
	if !c.live() {
		return fail(inconsistent(c.path, "query operation replaced"))
	}
	return nil
}
func (c *queryCursor) run(ctx context.Context) (Response, error) {
	defer c.close()
	for {
		s, err := c.advance(ctx, false)
		if err != nil {
			return Response{}, err
		}
		if s.Done {
			return s.Response, nil
		}
		path, limit := "", int64(0)
		if s.Need.Metadata != nil {
			path, limit = s.Need.Metadata.Path, s.Need.Metadata.Limit
		} else {
			path, limit = s.Need.Record.Desc.Path(), int64(s.Need.Record.Desc.StoredSize)
		}
		b, fetchErr := c.e.fetcher.Fetch(ctx, path, limit)
		if err := c.accept(ctx, s.Need, b, fetchErr, false); err != nil {
			return Response{}, err
		}
	}
}
