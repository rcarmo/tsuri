package search

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type DataStep struct {
	Need     *Need
	Done     bool
	Result   Result
	Fragment *format.Fragment
}

type DataCursor struct {
	e            *Engine
	q            *objectRequest
	ref          ResultReference
	refresh      *SnapshotCursor
	profileRef   format.ProfileRef
	profileLoad  *recordCursor
	profileReady bool
	pageRoute    *routeCursor
	record       *recordCursor
	profile      format.ProfileIndex
	fragment     format.Descriptor
	need         *Need
	done         bool
	terminal     error
}

func cloneReference(ref ResultReference) ResultReference {
	r := ref
	r.Profile = strings.Clone(ref.Profile)
	r.Generation = strings.Clone(ref.Generation)
	r.Positions = ownedSlice(ref.Positions)
	r.Weights = ownedSlice(ref.Weights)
	r.Locations = ownedSlice(ref.Locations)
	for i := range r.Locations {
		loc := &r.Locations[i]
		loc.Field = strings.Clone(loc.Field)
		loc.Positions = ownedSlice(loc.Positions)
		loc.Weights = ownedSlice(loc.Weights)
	}
	return r
}
func referenceShape(ref ResultReference) error {
	bad := func() error { return failure("head.json", format.CodeInvalid, "invalid result reference coordinates") }
	if !utf8.ValidString(ref.Profile) || !utf8.ValidString(ref.Generation) {
		return bad()
	}
	body := false
	for i, loc := range ref.Locations {
		if loc.Field == "" || !utf8.ValidString(loc.Field) || strings.ContainsRune(loc.Field, 0) || i > 0 && ref.Locations[i-1].Field >= loc.Field || len(loc.Positions) == 0 || len(loc.Positions) != len(loc.Weights) {
			return bad()
		}
		for j, p := range loc.Positions {
			if p >= loc.WordCount || j > 0 && loc.Positions[j-1] >= p || math.IsNaN(loc.Weights[j]) || math.IsInf(loc.Weights[j], 0) || loc.Weights[j] < 0 {
				return bad()
			}
		}
		if loc.Field == "body" {
			body = true
			if loc.WordCount != ref.WordCount || !slices.Equal(loc.Positions, ref.Positions) || !slices.Equal(loc.Weights, ref.Weights) {
				return bad()
			}
		}
	}
	if !body && (ref.WordCount != 0 || len(ref.Positions) != 0 || len(ref.Weights) != 0) {
		return bad()
	}
	return nil
}
func (e *Engine) BeginData(ref ResultReference) *DataCursor {
	c := &DataCursor{e: e}
	if err := referenceShape(ref); err != nil {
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
	c.ref = cloneReference(ref)
	e.data = c
	c.refresh = e.start(true)
	return c
}
func (c *DataCursor) release() {
	if c.e.data == c {
		c.e.data = nil
	}
	c.q = nil
	c.ref = ResultReference{}
	c.refresh = nil
	c.profileLoad = nil
	c.pageRoute = nil
	c.record = nil
	c.profile = format.ProfileIndex{}
	c.profileRef = format.ProfileRef{}
	c.fragment = format.Descriptor{}
	c.need = nil
	c.done = true
}
func (c *DataCursor) fail(err error) (DataStep, error) {
	if c.refresh != nil {
		c.refresh.Close()
	}
	if c.q != nil {
		c.q.abort()
	}
	c.release()
	c.terminal = err
	return DataStep{}, err
}
func (c *DataCursor) Close() {
	if !c.done {
		_, _ = c.fail(failure("head.json", CodeInconsistent, "data operation closed or replaced"))
	}
}
func (c *DataCursor) guard(ctx context.Context) error {
	valid := func() bool { return !c.done && c.e.data == c }
	if !valid() {
		return failure("head.json", CodeInconsistent, "data operation replaced")
	}
	if c.q != nil {
		if err := c.q.guard(ctx); err != nil {
			return wrap("head.json", err)
		}
	} else if err := ctx.Err(); err != nil {
		return wrap("head.json", err)
	}
	if !valid() {
		return failure("head.json", CodeInconsistent, "data operation replaced")
	}
	return nil
}
func (c *DataCursor) waiting(n *Need) DataStep {
	value := *n
	c.need = &value
	out := value
	return DataStep{Need: &out}
}
func (c *DataCursor) invalid(message string) error {
	return failure(c.e.head.Manifest.Path, format.CodeInvalid, message)
}
func (c *DataCursor) beginProfile() error {
	if c.ref.Generation != string(c.e.Generation()) {
		return failure(c.e.head.Manifest.Path, CodeInconsistent, "result belongs to a different snapshot")
	}
	for _, p := range c.e.manifest.Profiles {
		if p.Name == c.ref.Profile {
			c.profileRef = p
			break
		}
	}
	if c.profileRef.Name == "" {
		return c.invalid("unknown result profile")
	}
	c.q = c.e.startRequest()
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
	return nil
}
func (c *DataCursor) startPageRoute(ctx context.Context, pages []format.Page) error {
	for _, loc := range c.ref.Locations {
		known := false
		for _, f := range c.profile.Fields {
			if f.Name == loc.Field {
				known = true
				break
			}
		}
		if !known {
			return failure(c.profileRef.Index.Path(), format.CodeInvalid, "unknown reference field")
		}
	}
	if _, ok := format.PageInExpanded(pages, c.ref.DocID); !ok {
		return failure(c.profileRef.Index.Path(), format.CodeInvalid, "required result page is missing")
	}
	key := format.IDKey(c.ref.DocID)
	r, err := newRoute(ctx, c.q, tree.Collection{Role: format.RolePages, Context: format.Context{Profile: c.profile.Name}}, c.profile.Pages, routeSpan{Low: &key, High: &key})
	if err != nil {
		return err
	}
	c.pageRoute = r
	return nil
}
func (c *DataCursor) checkFragment(record format.Record) error {
	f, ok := record.(*format.Fragment)
	if !ok || f.DocID != c.ref.DocID {
		return failure(c.fragment.Path(), CodeInconsistent, "fragment identity differs from page table")
	}
	if _, err := FieldDisplays(f, c.ref.Locations, c.profile.Name); err != nil {
		return wrap(c.fragment.Path(), err)
	}
	return nil
}
func cloneFragment(f *format.Fragment) *format.Fragment {
	out := *f
	out.Spans = ownedSlice(f.Spans)
	out.Anchors = ownedSlice(f.Anchors)
	out.Meta = ownedSlice(f.Meta)
	out.Filters = ownedSlice(f.Filters)
	for i := range out.Filters {
		out.Filters[i].Values = ownedSlice(out.Filters[i].Values)
	}
	return &out
}
func (c *DataCursor) finish(ctx context.Context, f *format.Fragment) (DataStep, error) {
	if err := c.guard(ctx); err != nil {
		return c.fail(err)
	}
	ref := cloneReference(c.ref)
	result := Result{DocID: ref.DocID, URL: strings.Clone(f.URL), Positions: ref.Positions, Weights: ref.Weights, Locations: ref.Locations, profile: ref.Profile, generation: c.q.generation}
	if err := c.q.finish(ctx); err != nil {
		return c.fail(err)
	}
	c.release()
	return DataStep{Done: true, Result: result, Fragment: f}, nil
}
func (c *DataCursor) Next(ctx context.Context) (DataStep, error) {
	if c.terminal != nil {
		return DataStep{}, c.terminal
	}
	if c.done {
		return DataStep{Done: true}, nil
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
		if err = c.beginProfile(); err != nil {
			return c.fail(err)
		}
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
		pages := c.e.pagesFor(c.profileRef.Index.Digest, pi)
		c.profileLoad = nil
		c.profileReady = true
		if err = c.startPageRoute(ctx, pages); err != nil {
			return c.fail(err)
		}
	}
	for c.pageRoute != nil {
		step, err := c.pageRoute.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if err = c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			return c.waiting(step.Need), nil
		}
		if step.Done {
			return c.fail(failure(c.profileRef.Index.Path(), CodeInconsistent, "page leaf missing required document ID"))
		}
		leaf := step.Leaf.(*format.PageLeaf)
		var abs uint32
		found := false
		for _, row := range leaf.Pages {
			abs += row.DocDelta
			if abs == c.ref.DocID {
				c.fragment = row.Fragment()
				found = true
				break
			}
		}
		if found {
			// Advance route to Done so q.finish sees zero open routes!
			for {
				endStep, endErr := c.pageRoute.Next(ctx)
				if endErr != nil {
					return c.fail(endErr)
				}
				if endStep.Done {
					break
				}
				if endStep.Need != nil {
					return c.fail(failure(c.profileRef.Index.Path(), CodeInconsistent, "duplicate page leaf route"))
				}
			}
			c.pageRoute = nil
			break
		}
	}
	if c.record == nil {
		c.record = c.q.recordCursor(c.fragment, format.Context{}, c.checkFragment)
	}
	step, err := c.record.Next(ctx)
	if err != nil {
		return c.fail(err)
	}
	if err = c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if step.Need != nil {
		return c.waiting(step.Need), nil
	}
	return c.finish(ctx, cloneFragment(step.Record.(*format.Fragment)))
}
func (c *DataCursor) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	fail := func(err error) error { _, e := c.fail(err); return e }
	if c.terminal != nil {
		return c.terminal
	}
	if err := c.guard(ctx); err != nil {
		return fail(err)
	}
	if c.need == nil || *c.need != n {
		return fail(failure(n.Path, CodeInconsistent, "unexpected data supply"))
	}
	var err error
	if c.refresh != nil {
		err = c.refresh.Supply(ctx, n, raw, fetchErr)
	} else if c.profileLoad != nil {
		err = c.profileLoad.Supply(ctx, n, raw, fetchErr)
	} else if c.pageRoute != nil {
		err = c.pageRoute.Supply(ctx, n, raw, fetchErr)
	} else if c.record != nil {
		err = c.record.Supply(ctx, n, raw, fetchErr)
	} else {
		return fail(failure(n.Path, CodeInconsistent, "data has no dependency"))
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
func (c *DataCursor) run(ctx context.Context) (Result, *format.Fragment, error) {
	defer c.Close()
	for {
		s, err := c.Next(ctx)
		if err != nil {
			return Result{}, nil, err
		}
		if s.Done {
			return s.Result, s.Fragment, nil
		}
		n := *s.Need
		raw, fetchErr := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return Result{}, nil, err
		}
	}
}
func (e *Engine) Data(ctx context.Context, ref ResultReference) (Result, *format.Fragment, error) {
	return e.BeginData(ref).run(ctx)
}
func (e *Engine) ResolveReference(ctx context.Context, ref ResultReference) (Result, error) {
	r, _, err := e.BeginData(ref).run(ctx)
	return r, err
}
func (e *Engine) Fragment(ctx context.Context, r Result) (*format.Fragment, error) {
	_, f, err := e.Data(ctx, r.Reference())
	return f, err
}
