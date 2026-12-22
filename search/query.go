package search

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type Page struct{ Offset, Limit int }

type Filter struct {
	Field          string
	Any, All, None []string
}
type Sort struct {
	Field      string
	Descending bool
}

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
	index uint8
	field format.Field
}
type queryClause [][]matchUnit

type pendingPosJob struct {
	unit *matchUnit
	ids  []uint32
}

type QueryCursor struct {
	e                                     *Engine
	q                                     *objectRequest
	request                               Request
	refresh                               *SnapshotCursor
	profileRef                            format.ProfileRef
	profileLoad                           *recordCursor
	profileReady                          bool
	matcher                               *fieldMatcher
	profile                               format.ProfileIndex
	pages                                 []format.Page
	fields                                []queryField
	clauses                               []matchClause
	matches                               []queryClause
	selection                             *selectionCursor
	posJobs                               []pendingPosJob
	posJobIdx                             int
	posRoute                              *routeCursor
	posReady                              bool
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
	c.profileLoad = nil
	c.matcher = nil
	c.posRoute = nil
	c.posJobs = nil
	c.need = nil
	c.fields = nil
	c.pages = nil
	c.clauses = nil
	c.matches = nil
	c.selection = nil
	c.profile = format.ProfileIndex{}
	c.profileRef = format.ProfileRef{}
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
func (c *QueryCursor) startProfileLoad() {
	c.q = c.e.startRequest()
	for _, pref := range c.e.manifest.Profiles {
		if pref.Name == c.request.Profile {
			c.profileRef = pref
			break
		}
	}
	if c.profileRef.Name == "" {
		c.profileReady = true
		c.beginMatching()
		return
	}
	c.profileLoad = c.q.recordCursor(c.profileRef.Index, format.Context{Analyser: format.Analyser, Profile: c.profileRef.Name}, func(rec format.Record) error {
		pi, ok := rec.(*format.ProfileIndex)
		if !ok {
			return failure(c.profileRef.Index.Path(), format.CodeKind, "expected profile index")
		}
		if pi.Ranking != c.e.manifest.Ranking || pi.Documents != c.profileRef.Documents {
			return failure(c.profileRef.Index.Path(), CodeInconsistent, "profile index differs from manifest")
		}
		return nil
	})
}
func (c *QueryCursor) beginMatching() {
	c.clauses = parseQuery(c.request.Text, c.request.Profile)
	c.fields = make([]queryField, len(c.profile.Fields))
	for i, field := range c.profile.Fields {
		c.fields[i] = queryField{index: uint8(i), field: field}
	}
	c.matches = make([]queryClause, len(c.clauses))
	for i := range c.matches {
		c.matches[i] = make(queryClause, len(c.fields))
	}
}

func (c *QueryCursor) preparePositionJobs() {
	selected := c.selection.selected
	if page := c.request.Page; page != nil {
		selected = selected[min(len(selected), page.Offset):]
	}
	if len(selected) == 0 {
		c.posReady = true
		return
	}
	targetIDs := make([]uint32, len(selected))
	for i, d := range selected {
		targetIDs[i] = d.id
	}
	slices.Sort(targetIDs)
	targetIDs = slices.Compact(targetIDs)

	for ci := range c.matches {
		for fi := range c.matches[ci] {
			units := c.matches[ci][fi]
			for ui := range units {
				if units[ui].summary == nil {
					continue
				}
				var needed []uint32
				for _, id := range targetIDs {
					if completeField(units, id) {
						needed = append(needed, id)
					}
				}
				if len(needed) > 0 {
					c.posJobs = append(c.posJobs, pendingPosJob{unit: &c.matches[ci][fi][ui], ids: needed})
				}
			}
		}
	}
	if len(c.posJobs) == 0 {
		c.posReady = true
	}
}

func (c *QueryCursor) consumePositionChunk(ctx context.Context, job pendingPosJob, chunkPath string, chunk *format.PostingChunk) error {
	src := job.unit.summary
	var id uint32
	for _, row := range chunk.Postings {
		if err := c.guard(ctx); err != nil {
			return err
		}
		id += row.DocDelta
		if _, wanted := slices.BinarySearch(job.ids, id); !wanted {
			continue
		}
		page, ok := format.PageInExpanded(c.pages, id)
		if !ok || int(src.fieldIndex) >= len(page.Words) || page.Words[src.fieldIndex] == 0 {
			return failure(chunkPath, CodeInconsistent, "posting ID missing or empty in profile pages")
		}
		maxWords := page.Words[src.fieldIndex]
		var hits []occurrence
		for _, run := range row.Runs {
			factor := 1.0
			variant := run.Flags&format.FlagVariant != 0
			if variant {
				factor = 0.5
			}
			var pos uint32
			for _, delta := range run.Positions {
				pos += delta
				if pos >= maxWords {
					return failure(chunkPath, CodeInconsistent, "posting position exceeds page field length")
				}
				hits = append(hits, occurrence{doc: id, position: pos, value: float64(run.Weight) * factor, variant: variant})
			}
		}
		slices.SortFunc(hits, func(a, b occurrence) int {
			if cmpPos := cmp.Compare(a.position, b.position); cmpPos != 0 {
				return cmpPos
			}
			if cmpVal := cmp.Compare(b.value, a.value); cmpVal != 0 {
				return cmpVal
			}
			if a.variant != b.variant {
				if !a.variant {
					return -1
				}
				return 1
			}
			return 0
		})
		n := 0
		var sumVal float64
		for _, h := range hits {
			if n > 0 && hits[n-1].position == h.position {
				continue
			}
			hits[n] = h
			sumVal += h.value
			n++
		}
		hits = hits[:n:n]
		old := job.unit.docs[id]
		if len(old) != 1 || math.Abs(sumVal-old[0].value) > 1e-9 {
			return failure(chunkPath, CodeInconsistent, "posting chunk weights disagree with term summary")
		}
		job.unit.docs[id] = hits
	}
	return nil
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
		c.startProfileLoad()
	}
	if !c.profileReady {
		step, err := c.profileLoad.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if err = c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			return c.waiting(step.Need), nil
		}
		pi := step.Record.(*format.ProfileIndex)
		c.profile = *pi
		c.pages = c.e.pagesFor(c.profileRef.Index.Digest, pi)
		c.profileLoad = nil
		c.profileReady = true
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
		if c.fields[c.field].field.TotalWords == 0 {
			c.field++
			continue
		}
		if c.matcher == nil {
			state := &c.fields[c.field]
			matcher, err := newFieldMatcher(ctx, c.q, c.profile.Name, c.profile.Terms, state.index, state.field, c.clauses[c.clause], c.pages)
			if err != nil {
				return c.fail(err)
			}
			matcher.allowSummary = true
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
	if !c.posReady && len(c.posJobs) == 0 {
		c.preparePositionJobs()
	}
	for !c.posReady {
		job := c.posJobs[c.posJobIdx]
		if c.posRoute == nil {
			src := job.unit.summary
			col := tree.Collection{
				Role:    format.RolePostings,
				Context: format.Context{Analyser: format.Analyser, Profile: src.profile, Field: strconv.FormatUint(uint64(src.fieldIndex), 10), Key: src.key},
			}
			r, rErr := newRoute(ctx, c.q, col, src.root, routeSpan{IDs: job.ids})
			if rErr != nil {
				return c.fail(rErr)
			}
			c.posRoute = r
		}
		rStep, rErr := c.posRoute.Next(ctx)
		if rErr != nil {
			return c.fail(rErr)
		}
		if err = c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if rStep.Need != nil {
			return c.waiting(rStep.Need), nil
		}
		if rStep.Done {
			// Verify every requested ID in job.ids had its occurrences resolved!
			for _, id := range job.ids {
				hits := job.unit.docs[id]
				if len(hits) == 0 {
					return c.fail(failure(c.profileRef.Index.Path(), CodeInconsistent, "missing posting for summary document"))
				}
			}
			c.posRoute = nil
			c.posJobIdx++
			if c.posJobIdx == len(c.posJobs) {
				c.posReady = true
			}
			continue
		}
		if err = c.consumePositionChunk(ctx, job, rStep.Descriptor.Path(), rStep.Leaf.(*format.PostingChunk)); err != nil {
			return c.fail(err)
		}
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
	} else if c.profileLoad != nil {
		err = c.profileLoad.Supply(ctx, n, raw, fetchErr)
	} else if c.matcher != nil {
		err = c.matcher.Supply(ctx, n, raw, fetchErr)
	} else if c.posRoute != nil {
		err = c.posRoute.Supply(ctx, n, raw, fetchErr)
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

func (e *Engine) BeginFilterValues(profile string) *QueryCursor {
	c := e.BeginQuery(Request{Profile: profile})
	c.valuesOnly = true
	return c
}

func (e *Engine) FilterValues(ctx context.Context, profile string) (map[string]map[string]int, error) {
	c := e.BeginFilterValues(profile)
	r, err := c.run(ctx)
	return r.Facets, err
}

func (e *Engine) Query(ctx context.Context, r Request) (Response, error) {
	return e.BeginQuery(r).run(ctx)
}
func (e *Engine) Search(ctx context.Context, text, profile string) ([]Result, error) {
	r, err := e.Query(ctx, Request{Text: text, Profile: profile})
	return r.Results, err
}
