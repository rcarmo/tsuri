package search

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

type DataStep struct {
	Need     *Need
	Done     bool
	Result   Result
	Fragment *format.Fragment
}

// DataCursor owns refresh, reference validation, routed rows and fragment loading.
type DataCursor struct {
	e           *Engine
	q           *objectRequest
	ref         ResultReference
	refresh     *SnapshotCursor
	route       *routeCursor
	record      *recordCursor
	profile     format.Profile
	result      Result
	fragment    format.Descriptor
	words       []format.FieldWords
	need        *Need
	phase       int // statistics, values, fragment, complete
	resolveOnly bool
	done        bool
	terminal    error
	found       bool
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
	c.route = nil
	c.record = nil
	c.profile = format.Profile{}
	c.result = Result{}
	c.fragment = format.Descriptor{}
	c.words = nil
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
func (c *DataCursor) begin(ctx context.Context) error {
	if c.ref.Generation != string(c.e.Generation()) {
		return failure(c.e.head.Manifest.Path, CodeInconsistent, "result belongs to a different snapshot")
	}
	for _, p := range c.e.manifest.Profiles {
		if p.Name == c.ref.Profile {
			c.profile = p
			break
		}
	}
	if c.profile.Name == "" {
		return c.invalid("unknown result profile")
	}
	for _, loc := range c.ref.Locations {
		known := false
		for _, f := range c.profile.Fields {
			if f.Name == loc.Field {
				known = true
				break
			}
		}
		if !known {
			return c.invalid("unknown reference field")
		}
	}
	c.q = c.e.startRequest()
	key := format.IDKey(c.ref.DocID)
	r, err := newRoute(ctx, c.q, tree.Collection{Role: format.RoleStats, FieldCount: uint32(len(c.profile.Fields)), Context: format.Context{Profile: c.profile.Name}}, c.profile.Stats, routeSpan{Low: &key, High: &key})
	c.route = r
	return err
}
func (c *DataCursor) stats(ctx context.Context, leaf *format.StatsLeaf) error {
	var id uint32
	for _, row := range leaf.Rows {
		if err := c.guard(ctx); err != nil {
			return err
		}
		id += row.DocDelta
		if id != c.ref.DocID {
			continue
		}
		c.found = true
		c.words = ownedSlice(row.Fields)
		for _, loc := range c.ref.Locations {
			index := -1
			for i, f := range c.profile.Fields {
				if f.Name == loc.Field {
					index = i
					break
				}
			}
			ok := false
			for _, f := range row.Fields {
				if int(f.Field) == index && f.Words == loc.WordCount {
					ok = true
					break
				}
			}
			if !ok {
				return c.invalid("reference field length or membership differs")
			}
		}
	}
	return nil
}
func (c *DataCursor) values(ctx context.Context, leaf *format.ValuesLeaf) error {
	var id uint32
	for _, row := range leaf.Rows {
		if err := c.guard(ctx); err != nil {
			return err
		}
		id += row.DocDelta
		if id != c.ref.DocID {
			continue
		}
		c.found = true
		c.fragment = row.Fragment
		c.result = Result{DocID: id, URL: strings.Clone(row.URL), Positions: ownedSlice(c.ref.Positions), Weights: ownedSlice(c.ref.Weights), Locations: cloneReference(c.ref).Locations, profile: c.ref.Profile, generation: c.q.generation}
	}
	return nil
}
func (c *DataCursor) checkFragment(record format.Record) error {
	f, ok := record.(*format.Fragment)
	if !ok || f.DocID != c.ref.DocID || f.URL != c.result.URL {
		return failure(c.fragment.Path(), CodeInconsistent, "fragment identity differs from values")
	}
	for _, w := range c.words {
		if w.Field == 0 && uint64(w.Words) != uint64(len(f.Spans)) {
			return failure(c.fragment.Path(), CodeInconsistent, "fragment body length differs from statistics")
		}
	}
	if _, err := FieldDisplays(f, c.result.Locations, c.profile.Name); err != nil {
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
	result := c.result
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
		if err = c.begin(ctx); err != nil {
			return c.fail(err)
		}
	}
	for c.phase < 2 {
		if err := c.guard(ctx); err != nil {
			return c.fail(err)
		}
		step, err := c.route.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if err = c.guard(ctx); err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			return c.waiting(step.Need), nil
		}
		if !step.Done {
			if c.phase == 0 {
				err = c.stats(ctx, step.Leaf.(*format.StatsLeaf))
			} else {
				err = c.values(ctx, step.Leaf.(*format.ValuesLeaf))
			}
			if err != nil {
				return c.fail(err)
			}
			continue
		}
		c.route = nil
		if !c.found {
			return c.fail(c.invalid("required result row is missing"))
		}
		c.found = false
		c.phase++
		if c.phase == 1 {
			key := format.IDKey(c.ref.DocID)
			c.route, err = newRoute(ctx, c.q, tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: c.profile.Name}}, c.profile.Values, routeSpan{Low: &key, High: &key})
			if err != nil {
				return c.fail(err)
			}
		}
	}
	if c.resolveOnly {
		return c.finish(ctx, nil)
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
	} else if c.route != nil {
		err = c.route.Supply(ctx, n, raw, fetchErr)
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
		raw, e := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, e); err != nil {
			return Result{}, nil, err
		}
	}
}
func (e *Engine) Data(ctx context.Context, ref ResultReference) (Result, *format.Fragment, error) {
	return e.BeginData(ref).run(ctx)
}
func (e *Engine) ResolveReference(ctx context.Context, ref ResultReference) (Result, error) {
	c := e.BeginData(ref)
	c.resolveOnly = true
	r, _, err := c.run(ctx)
	return r, err
}
func (e *Engine) Fragment(ctx context.Context, r Result) (*format.Fragment, error) {
	_, f, err := e.Data(ctx, r.Reference())
	return f, err
}
