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
	Profiles      []string
	Prefix        PrefixMode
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
	Needs    []Need
	Done     bool
	Response Response
}

type queryField struct {
	index uint8
	field format.Field
}
type queryClause [][]matchUnit

type pendingPosJob struct {
	unit  *matchUnit
	ids   []uint32
	route *routeCursor
	seen  map[uint32]bool
	done  bool
}

type activeMatcher struct {
	clause, field int
	matcher       *fieldMatcher
}

type batchSupplyFunc func(context.Context, Need, []byte, error) error

type batchWaiter struct {
	need      Need
	supply    batchSupplyFunc
	followers []batchFollower
}

type batchFollower struct {
	need   Need
	supply batchSupplyFunc
}

type QueryCursor struct {
	e                                     *Engine
	parent                                *QueryCursor
	q                                     *objectRequest
	request                               Request
	refresh                               *SnapshotCursor
	profileRef                            format.ProfileRef
	profileLoad                           *recordCursor
	profileReady                          bool
	activeMatchers                        []activeMatcher
	matchersStarted                       bool
	selectionPrefetched                   bool
	profile                               format.ProfileIndex
	pages                                 []format.Page
	pageCursor                            int
	scoreCursors                          []int
	fields                                []queryField
	clauses                               []matchClause
	matches                               []queryClause
	selection                             *selectionCursor
	posJobs                               []pendingPosJob
	posReady                              bool
	multi                                 *multiProfileState
	multiMode                             bool
	valuesOnly                            bool
	batchNeeds                            []Need
	batchWaiters                          map[uint64]*batchWaiter
	done                                  bool
	terminal                              error
	peakCandidates, materialisedPositions int
}

func validateQuery(r Request) error {
	if !utf8.ValidString(r.Text) || !utf8.ValidString(r.Profile) {
		return failure("head.json", format.CodeInvalid, "query text and profile require UTF-8")
	}
	for _, p := range r.Profiles {
		if p == "" || !utf8.ValidString(p) || strings.ContainsRune(p, 0) {
			return failure("head.json", format.CodeInvalid, "invalid profile in Profiles")
		}
	}
	switch r.Prefix {
	case PrefixExplicit, "explicit", PrefixLast, PrefixAuto, PrefixAll:
	default:
		return failure("head.json", format.CodeInvalid, "invalid prefix mode")
	}
	if _, _, err := effectiveProfiles(r); err != nil {
		return err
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
	if e.dataBatch != nil {
		e.dataBatch.Close()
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
	effProfs, isMulti, _ := effectiveProfiles(r)
	c.multiMode = isMulti
	c.request = Request{Text: strings.Clone(r.Text), Profile: strings.Clone(effProfs[0]), Prefix: PrefixMode(strings.Clone(string(r.Prefix))), Facets: r.Facets}
	if isMulti {
		c.request.Profiles = effProfs
	}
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
	c.activeMatchers = nil
	c.posJobs = nil
	c.batchNeeds = nil
	c.batchWaiters = nil
	c.scoreCursors = nil
	c.fields = nil
	c.pages = nil
	c.clauses = nil
	c.matches = nil
	c.selection = nil
	c.multi = nil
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
	owner := c
	if owner.parent != nil {
		owner = owner.parent
	}
	valid := func() bool { return !owner.done && owner.e.query == owner }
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

func (c *QueryCursor) enqueueSingleNeed(n Need, supply batchSupplyFunc) QueryStep {
	c.batchNeeds = []Need{n}
	c.batchWaiters = map[uint64]*batchWaiter{n.Token: {need: n, supply: supply}}
	return c.pendingStep()
}

func (c *QueryCursor) pendingStep() QueryStep {
	needs := slices.Clone(c.batchNeeds)
	first := needs[0]
	return QueryStep{Need: &first, Needs: needs}
}

func (c *QueryCursor) addDeduplicatedNeed(byPath map[string]*batchWaiter, n Need, supply batchSupplyFunc) {
	if existing, ok := byPath[n.Path]; ok {
		existing.followers = append(existing.followers, batchFollower{need: n, supply: supply})
		return
	}
	if c.batchWaiters == nil {
		c.batchWaiters = map[uint64]*batchWaiter{}
	}
	w := &batchWaiter{need: n, supply: supply}
	c.batchWaiters[n.Token] = w
	c.batchNeeds = append(c.batchNeeds, n)
	byPath[n.Path] = w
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
	c.clauses = parseQueryMode(c.request.Text, c.request.Profile, c.request.Prefix)
	c.fields = make([]queryField, len(c.profile.Fields))
	for i, field := range c.profile.Fields {
		c.fields[i] = queryField{index: uint8(i), field: field}
	}
	c.matches = make([]queryClause, len(c.clauses))
	for i := range c.matches {
		c.matches[i] = make(queryClause, len(c.fields))
	}
}

// prefetchSelectionLeaves warms Level-1 FilterLeaf and SortLeaf entries into the Engine
// object cache concurrently with Wave 1 of activeMatchers so selection incurs zero extra RTTs.
func (c *QueryCursor) prefetchSelectionLeaves(ctx context.Context, byPath map[string]*batchWaiter) error {
	if c.selectionPrefetched || c.profile.Name == "" {
		return nil
	}
	c.selectionPrefetched = true
	enqueueEntry := func(col tree.Collection, entry format.Entry) error {
		eCopy := entry
		rc := c.q.parallelRecordCursor(eCopy.Child, col.Context, func(record format.Record) error {
			return tree.CheckChild(col, eCopy, 0, record)
		})
		step, err := rc.Next(ctx)
		if err != nil {
			return err
		}
		if step.Done {
			rc.close()
			return nil
		}
		if step.Need != nil {
			c.addDeduplicatedNeed(byPath, *step.Need, func(sctx context.Context, n Need, raw []byte, fetchErr error) error {
				if err := rc.Supply(sctx, n, raw, fetchErr); err != nil {
					return err
				}
				_, err := rc.Next(sctx)
				rc.close()
				return err
			})
		}
		return nil
	}

	if c.profile.Filters.Level == 1 && (len(c.request.Filters) > 0 || c.request.Facets || c.valuesOnly) {
		col := tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: c.profile.Name}}
		if err := tree.CheckRoot(col, c.profile.Filters); err == nil {
			if c.request.Facets || c.valuesOnly {
				for _, entry := range c.profile.Filters.Entries {
					if err := enqueueEntry(col, entry); err != nil {
						return err
					}
				}
			} else {
				wantKeys := map[string]bool{}
				for _, f := range c.request.Filters {
					for _, vals := range [][]string{f.Any, f.All, f.None} {
						for _, v := range vals {
							wantKeys[f.Field+"\x00"+v] = true
						}
					}
				}
				for _, entry := range c.profile.Filters.Entries {
					matched := false
					for k := range wantKeys {
						tk := format.TextKey(k)
						if format.Compare(entry.High, tk) >= 0 && format.Compare(entry.Low, tk) <= 0 {
							matched = true
							break
						}
					}
					if matched {
						if err := enqueueEntry(col, entry); err != nil {
							return err
						}
					}
				}
			}
		}
	}

	return nil
}

func clauseMatchedAny(fields queryClause) bool {
	for _, units := range fields {
		if len(units) > 0 && units[0].docCount() > 0 {
			return true
		}
	}
	return false
}

func (c *QueryCursor) spawnAutoPrefixFallbacks(ctx context.Context) (bool, error) {
	spawned := false
	for ci := range c.clauses {
		fb := c.clauses[ci].fallbackPrefix
		if fb == "" {
			continue
		}
		c.clauses[ci].fallbackPrefix = ""
		if clauseMatchedAny(c.matches[ci]) {
			continue
		}
		c.clauses[ci].prefix = fb
		for fi := range c.fields {
			if c.fields[fi].field.TotalWords == 0 {
				continue
			}
			c.matches[ci][fi] = nil
			state := &c.fields[fi]
			m, err := newFieldMatcher(ctx, c.q, c.profile.Name, c.profile.Terms, state.index, state.field, c.clauses[ci], c.pages)
			if err != nil {
				return false, err
			}
			m.allowSummary = c.request.Page != nil
			c.activeMatchers = append(c.activeMatchers, activeMatcher{clause: ci, field: fi, matcher: m})
			spawned = true
		}
	}
	return spawned, nil
}

func (c *QueryCursor) startAllMatchers(ctx context.Context) error {
	c.matchersStarted = true
	if len(c.clauses) == 0 || len(c.fields) == 0 {
		return nil
	}
	for ci := range c.clauses {
		for fi := range c.fields {
			if c.fields[fi].field.TotalWords == 0 {
				continue
			}
			state := &c.fields[fi]
			m, err := newFieldMatcher(ctx, c.q, c.profile.Name, c.profile.Terms, state.index, state.field, c.clauses[ci], c.pages)
			if err != nil {
				return err
			}
			m.allowSummary = c.request.Page != nil
			c.activeMatchers = append(c.activeMatchers, activeMatcher{clause: ci, field: fi, matcher: m})
		}
	}
	return nil
}

func (c *QueryCursor) preparePositionJobs(ctx context.Context) error {
	selected := c.selection.selected
	if page := c.request.Page; page != nil {
		selected = selected[min(len(selected), page.Offset):]
	}
	if len(selected) == 0 {
		c.posReady = true
		return nil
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
				if units[ui].sum == nil {
					continue
				}
				var needed []uint32
				for _, id := range targetIDs {
					if completeField(units, id) {
						needed = append(needed, id)
					}
				}
				if len(needed) == 0 {
					continue
				}
				unitPtr := &c.matches[ci][fi][ui]
				if unitPtr.resolved == nil {
					unitPtr.resolved = make(map[uint32][]occurrence, len(needed))
				}
				src := unitPtr.sum.source
				col := tree.Collection{
					Role:    format.RolePostings,
					Context: format.Context{Analyser: format.Analyser, Profile: src.profile, Field: strconv.FormatUint(uint64(src.fieldIndex), 10), Key: src.key},
				}
				r, err := newRoute(ctx, c.q, col, src.root, routeSpan{IDs: needed})
				if err != nil {
					return err
				}
				c.posJobs = append(c.posJobs, pendingPosJob{
					unit:  unitPtr,
					ids:   needed,
					route: r,
					seen:  make(map[uint32]bool, len(needed)),
				})
			}
		}
	}
	if len(c.posJobs) == 0 {
		c.posReady = true
	}
	return nil
}

func (c *QueryCursor) consumePositionChunk(ctx context.Context, job *pendingPosJob, chunkPath string, chunk *format.PostingChunk) error {
	sumData := job.unit.sum
	src := sumData.source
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
		sumIdx, ok := slices.BinarySearch(sumData.ids, id)
		if !ok {
			return failure(chunkPath, CodeInconsistent, "posting chunk ID missing from term summary")
		}
		wantVal := float64(sumData.primary[sumIdx]) + 0.5*float64(sumData.variant[sumIdx])
		if math.Abs(sumVal-wantVal) > 1e-9 {
			return failure(chunkPath, CodeInconsistent, "posting chunk weights disagree with term summary")
		}
		job.unit.resolved[id] = hits
		job.seen[id] = true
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
	if len(c.batchNeeds) > 0 {
		return c.pendingStep(), nil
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
			return c.enqueueSingleNeed(*step.Need, c.refresh.Supply), nil
		}
		c.refresh = nil
		if c.multiMode {
			c.initMultiProfile()
		} else {
			c.startProfileLoad()
		}
	}
	if c.multiMode {
		return c.stepMultiProfile(ctx)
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
			return c.enqueueSingleNeed(*step.Need, c.profileLoad.Supply), nil
		}
		pi := step.Record.(*format.ProfileIndex)
		c.profile = *pi
		c.pages = c.e.pagesFor(c.profileRef.Index.Digest, pi)
		c.profileLoad = nil
		c.profileReady = true
		c.beginMatching()
	}
	if !c.matchersStarted {
		if err := c.startAllMatchers(ctx); err != nil {
			return c.fail(err)
		}
	}
	for len(c.activeMatchers) > 0 {
		byPath := map[string]*batchWaiter{}
		kept := c.activeMatchers[:0]
		for _, am := range c.activeMatchers {
			if err := c.guard(ctx); err != nil {
				return c.fail(err)
			}
			step, err := am.matcher.Next(ctx)
			if err != nil {
				return c.fail(err)
			}
			if err = c.guard(ctx); err != nil {
				return c.fail(err)
			}
			if step.Need != nil {
				m := am.matcher
				c.addDeduplicatedNeed(byPath, *step.Need, m.Supply)
				if c.e.cacheLimit() > 0 {
					var activeRt *routeCursor
					if m.postings != nil {
						activeRt = m.postings
					} else if m.terms != nil {
						activeRt = m.terms
						if err := m.prefetchRemainingJobs(ctx, func(pn Need, ps batchSupplyFunc) {
							c.addDeduplicatedNeed(byPath, pn, ps)
						}); err != nil {
							return c.fail(err)
						}
					}
					if activeRt != nil {
						if err := activeRt.prefetchSiblingLeaves(ctx, 15, func(pn Need, ps batchSupplyFunc) {
							c.addDeduplicatedNeed(byPath, pn, ps)
						}); err != nil {
							return c.fail(err)
						}
					}
				}
				kept = append(kept, am)
				continue
			}
			c.matches[am.clause][am.field] = step.Units
		}
		c.activeMatchers = kept
		if len(c.batchNeeds) > 0 {
			if c.e.cacheLimit() > 0 {
				if err := c.prefetchSelectionLeaves(ctx, byPath); err != nil {
					return c.fail(err)
				}
			}
			return c.pendingStep(), nil
		}
		if len(c.activeMatchers) == 0 {
			spawned, err := c.spawnAutoPrefixFallbacks(ctx)
			if err != nil {
				return c.fail(err)
			}
			if spawned {
				continue
			}
		}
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
		if c.e.cacheLimit() > 0 {
			byPath := map[string]*batchWaiter{}
			c.addDeduplicatedNeed(byPath, *step.Need, c.selection.Supply)
			var selRt *routeCursor
			if c.selection.member != nil {
				selRt = c.selection.member
			} else if c.selection.route != nil {
				selRt = c.selection.route
			}
			if selRt != nil {
				if err := selRt.prefetchSiblingLeaves(ctx, 15, func(pn Need, ps batchSupplyFunc) {
					c.addDeduplicatedNeed(byPath, pn, ps)
				}); err != nil {
					return c.fail(err)
				}
			}
			return c.pendingStep(), nil
		}
		return c.enqueueSingleNeed(*step.Need, c.selection.Supply), nil
	}

	if !c.posReady && len(c.posJobs) == 0 {
		if err := c.preparePositionJobs(ctx); err != nil {
			return c.fail(err)
		}
	}
	for !c.posReady {
		byPath := map[string]*batchWaiter{}
		allDone := true
		for i := range c.posJobs {
			job := &c.posJobs[i]
			if job.done {
				continue
			}
			for {
				if err := c.guard(ctx); err != nil {
					return c.fail(err)
				}
				rStep, rErr := job.route.Next(ctx)
				if rErr != nil {
					return c.fail(rErr)
				}
				if err := c.guard(ctx); err != nil {
					return c.fail(err)
				}
				if rStep.Need != nil {
					allDone = false
					rt := job.route
					c.addDeduplicatedNeed(byPath, *rStep.Need, rt.Supply)
					if c.e.cacheLimit() > 0 {
						if err := rt.prefetchSiblingLeaves(ctx, 15, func(pn Need, ps batchSupplyFunc) {
							c.addDeduplicatedNeed(byPath, pn, ps)
						}); err != nil {
							return c.fail(err)
						}
					}
					break
				}
				if rStep.Done {
					for _, id := range job.ids {
						if !job.seen[id] {
							return c.fail(failure(c.profileRef.Index.Path(), CodeInconsistent, "missing posting for summary document"))
						}
					}
					job.route = nil
					job.done = true
					break
				}
				if err := c.consumePositionChunk(ctx, job, rStep.Descriptor.Path(), rStep.Leaf.(*format.PostingChunk)); err != nil {
					return c.fail(err)
				}
			}
		}
		if len(c.batchNeeds) > 0 {
			return c.pendingStep(), nil
		}
		if allDone {
			c.posReady = true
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
	w := c.batchWaiters[n.Token]
	if w == nil || w.need != n {
		return fail(failure(n.Path, CodeInconsistent, "unexpected query supply"))
	}
	delete(c.batchWaiters, n.Token)
	for i, pending := range c.batchNeeds {
		if pending.Token == n.Token {
			c.batchNeeds = slices.Delete(c.batchNeeds, i, i+1)
			break
		}
	}
	if err := w.supply(ctx, n, raw, fetchErr); err != nil {
		return fail(err)
	}
	if err := c.guard(ctx); err != nil {
		return fail(err)
	}
	for _, fol := range w.followers {
		if err := fol.supply(ctx, fol.need, nil, nil); err != nil {
			return fail(err)
		}
		if err := c.guard(ctx); err != nil {
			return fail(err)
		}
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
		for _, n := range step.Needs {
			raw, fetchErr := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
			if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
				return Response{}, err
			}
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
