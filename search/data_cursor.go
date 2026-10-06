package search

import (
	"context"
	"fmt"
	"math"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

type engineTransition struct{ used bool }

func (e *Engine) markTransition() { e.transition = &engineTransition{used: true} }

type dataState struct{ live bool }
type dataMode uint8

const (
	dataResolve dataMode = iota
	dataFragment
	dataCombined
)

type dataNeed struct {
	Metadata *metadataNeed
	Record   *recordNeed
	owner    *dataState
}
type dataStep struct {
	Need     *dataNeed
	Done     bool
	Result   Result
	Fragment *format.Fragment
}

// dataCursor preserves the two independently committed reference/fragment
// phases. It never fetches; native drivers and hosts supply the same needs.
type dataCursor struct {
	e        *Engine
	owner    *dataState
	expected *engineTransition
	owned    *requestState
	mode     dataMode
	phase    uint8
	field    int
	ref      ResultReference
	result   Result
	fragment *format.Fragment
	snapshot *snapshotCursor
	route    *routeCursor
	slot     *recordLoad
	need     *dataNeed
	ready    format.Record
	path     string
	terminal error
	done     bool
}

func newDataCursor(e *Engine, mode dataMode, ref ResultReference, r Result) *dataCursor {
	if e.dataOwner != nil {
		e.dataOwner.live = false
	}
	o := &dataState{live: true}
	e.dataOwner = o
	ref.Positions = append([]uint32(nil), ref.Positions...)
	ref.Weights = append([]float64(nil), ref.Weights...)
	ref.Locations = cloneFieldLocations(ref.Locations)
	r = copyDataResult(r)
	phase := uint8(0)
	if mode == dataFragment && r.URL != "" {
		phase = 3
	}
	if mode == dataFragment && r.URL == "" {
		ref = r.Reference()
	}
	return &dataCursor{e: e, owner: o, expected: e.transition, mode: mode, phase: phase, ref: ref, result: r, path: "head.json"}
}
func copyDataResult(r Result) Result {
	r.Positions = append([]uint32(nil), r.Positions...)
	r.Weights = append([]float64(nil), r.Weights...)
	r.Locations = cloneFieldLocations(r.Locations)
	return r
}
func cloneDataNeed(n *dataNeed) *dataNeed {
	if n == nil {
		return nil
	}
	out := *n
	if n.Metadata != nil {
		v := *n.Metadata
		out.Metadata = &v
	}
	if n.Record != nil {
		v := *n.Record
		out.Record = &v
	}
	return &out
}
func sameDataNeed(a, b *dataNeed) bool {
	if a == nil || b == nil || a.owner != b.owner || (a.Metadata == nil) != (b.Metadata == nil) || (a.Record == nil) != (b.Record == nil) {
		return false
	}
	return (a.Metadata == nil || *a.Metadata == *b.Metadata) && (a.Record == nil || *a.Record == *b.Record)
}
func (c *dataCursor) live() bool {
	return c.owner.live && c.e.dataOwner == c.owner && c.e.transition == c.expected
}
func (c *dataCursor) clearWork() {
	if c.snapshot != nil {
		c.snapshot.close()
		c.snapshot = nil
	}
	if c.route != nil {
		c.route.close()
		c.route = nil
	}
	c.slot, c.ready, c.need = nil, nil, nil
	c.ref = ResultReference{}
}
func (e *Engine) reapAbandoned() {
	if e.request == nil || !e.request.abandoned {
		return
	}
	if s := e.activeSnapshot; s != nil && s.live && s.borrowed == e.request {
		return
	}
	if e.dataOwner != nil && e.dataOwner.live {
		return
	}
	e.end(errInconsistent)
}

func (c *dataCursor) close() {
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
	c.result, c.fragment = Result{}, nil
	c.done = true
}
func (c *dataCursor) fail(err error) (dataStep, error) {
	c.close()
	c.terminal = err
	return dataStep{}, err
}
func (c *dataCursor) finish() dataStep {
	c.clearWork()
	c.owner.live = false
	if c.e.dataOwner == c.owner {
		c.e.dataOwner = nil
	}
	c.done = true
	return dataStep{Done: true, Result: copyDataResult(c.result), Fragment: c.fragment}
}
func (c *dataCursor) begin()                                     { c.e.begin(); c.owned = c.e.request; c.expected = c.e.transition }
func (c *dataCursor) commit()                                    { c.e.end(nil); c.owned = nil; c.expected = c.e.transition }
func (c *dataCursor) next(ctx context.Context) (dataStep, error) { return c.advance(ctx, true) }

func (c *dataCursor) advance(ctx context.Context, host bool) (dataStep, error) {
	if c.terminal != nil {
		return dataStep{}, c.terminal
	}
	if c.done {
		return dataStep{Done: true, Result: copyDataResult(c.result), Fragment: c.fragment}, nil
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "data operation replaced"))
	}
	if host {
		if err := ctx.Err(); err != nil {
			path := c.path
			if c.route != nil {
				path = c.route.root.Path()
			}
			return c.fail(wrap(path, err))
		}
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "data operation replaced"))
	}
	if c.need != nil {
		return dataStep{Need: cloneDataNeed(c.need)}, nil
	}
	for {
		switch c.phase {
		case 0, 3: // Refresh independently at each public operation boundary.
			if c.snapshot == nil {
				c.snapshot = newSnapshotCursor(c.e, snapshotRefresh, format.FileRef{})
				c.snapshot.parentDataOwner = c.owner
			}
			step, err := c.snapshot.advance(ctx, host)
			if err != nil {
				return c.fail(err)
			}
			if !c.owner.live || c.e.dataOwner != c.owner {
				return c.fail(inconsistent(c.path, "data operation replaced"))
			}
			if step.Need != nil {
				c.path = step.Need.Path
				c.need = &dataNeed{Metadata: step.Need, owner: c.owner}
				return dataStep{Need: cloneDataNeed(c.need)}, nil
			}
			// Only a successful owned snapshot may advance the expected marker.
			if !c.owner.live || c.e.dataOwner != c.owner {
				return c.fail(inconsistent(c.path, "data operation replaced"))
			}
			c.expected = c.e.transition
			c.snapshot.close()
			c.snapshot = nil
			if c.phase == 0 {
				if err := c.e.validateReference(c.ref); err != nil {
					return c.fail(err)
				}
				c.begin()
				if len(c.ref.Locations) != 0 {
					c.phase = 6
					continue
				}
				root, tr, err := c.e.queryRoute(c.ref.Profile)
				if err != nil {
					return c.fail(err)
				}
				c.route = newRouteCursor(c.e, root, index.DocKey(c.ref.DocID), tr)
				c.phase = 1
			} else {
				if err := c.e.current(c.result); err != nil {
					return c.fail(err)
				}
				c.begin()
				if format.IsColumnManifest(c.e.manifest.Schema) {
					l, ok := c.e.manifest.Language(c.result.profile)
					if !ok || l.FragmentRefs == nil {
						return c.fail(inconsistent(c.e.head.Manifest.Path, "no reference root for %s", c.result.profile))
					}
					c.route = newRouteCursor(c.e, *l.FragmentRefs, index.DocKey(c.result.DocID), tree{leaf: format.KindFragmentRefs, profile: c.result.profile})
					c.phase = 4
				} else {
					c.phase = 5
				}
			}
		case 6:
			if c.field == len(c.ref.Locations) {
				root, tr, err := c.e.queryRoute(c.ref.Profile)
				if err != nil {
					return c.fail(err)
				}
				c.route = newRouteCursor(c.e, root, index.DocKey(c.ref.DocID), tr)
				c.phase = 1
				continue
			}
			loc := c.ref.Locations[c.field]
			lang, _ := c.e.manifest.Language(c.ref.Profile)
			for _, field := range lang.Fields {
				if field.Name == loc.Field {
					c.route = newRouteCursor(c.e, field.QueryStats, index.DocKey(c.ref.DocID), tree{leaf: format.KindQueryStats, profile: c.ref.Profile})
					break
				}
			}
			c.phase = 7
		case 7:
			step, err := c.route.advance(ctx, false)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() || c.e.request != c.owned {
				return c.fail(inconsistent(c.path, "field data operation replaced"))
			}
			if step.Need != nil {
				c.path = step.Need.Desc.Path()
				c.need = &dataNeed{Record: step.Need, owner: c.owner}
				return dataStep{Need: cloneDataNeed(c.need)}, nil
			}
			loc := c.ref.Locations[c.field]
			q, ok := step.Record.(*format.QueryStats)
			if !ok {
				return c.fail(&format.Error{Code: format.CodeInvalid, Msg: "field stats missing"})
			}
			i := columnRow(q.Docs, c.ref.DocID)
			if i < 0 || q.WordCounts[i] != loc.WordCount {
				return c.fail(&format.Error{Code: format.CodeInvalid, Msg: "field reference length or membership"})
			}
			c.route.close()
			c.route = nil
			c.field++
			c.phase = 6
		case 1, 4:
			step, err := c.route.advance(ctx, false)
			if err != nil {
				return c.fail(err)
			}
			if !c.live() || c.e.request != c.owned {
				return c.fail(inconsistent(c.path, "data operation replaced"))
			}
			if step.Need != nil {
				c.path = step.Need.Desc.Path()
				c.need = &dataNeed{Record: step.Need, owner: c.owner}
				return dataStep{Need: cloneDataNeed(c.need)}, nil
			}
			if !c.live() || c.e.request != c.owned {
				return c.fail(inconsistent(c.path, "data operation replaced"))
			}
			c.route.close()
			c.route = nil
			if c.phase == 1 {
				v, err := c.e.queryRow(step.Record, step.Desc, c.ref.Profile, c.ref.DocID)
				if err != nil {
					return c.fail(err)
				}
				if v.DocID != c.ref.DocID || v.Language != c.ref.Profile || (len(c.ref.Locations) == 0 && v.WordCount != c.ref.WordCount) {
					return c.fail(&format.Error{Code: format.CodeInvalid, Msg: "invalid result reference"})
				}
				for _, loc := range c.ref.Locations {
					if loc.Field == "body" && loc.WordCount != v.WordCount {
						return c.fail(&format.Error{Code: format.CodeInvalid, Msg: "body reference length"})
					}
				}
				c.result = Result{DocID: c.ref.DocID, Positions: append([]uint32(nil), c.ref.Positions...), Weights: append([]float64(nil), c.ref.Weights...), Locations: cloneFieldLocations(c.ref.Locations), generation: c.ref.Generation}
				c.result.setValues(v)
				c.commit()
				if c.mode == dataResolve {
					return c.finish(), nil
				}
				c.phase = 3
			} else {
				d, err := fragmentRow(step.Record, step.Desc, c.result.DocID)
				if err != nil {
					return c.fail(err)
				}
				c.result.fragment = d
				c.phase = 5
			}
		case 5:
			if c.ready == nil {
				c.path = c.result.fragment.Path()
				r, slot, err := c.e.lookupRecord(ctx, c.result.fragment, c.e.checkFragment(c.result))
				if err != nil {
					return c.fail(err)
				}
				if slot != nil {
					if c.e.nextToken == ^uint64(0) {
						return c.fail(inconsistent(c.path, "record token exhausted"))
					}
					c.e.nextToken++
					c.slot = slot
					c.need = &dataNeed{Record: &recordNeed{Token: c.e.nextToken, Desc: c.result.fragment}, owner: c.owner}
					return dataStep{Need: cloneDataNeed(c.need)}, nil
				}
				c.ready = r
			}
			if !c.live() || c.e.request != c.owned {
				return c.fail(inconsistent(c.path, "data operation replaced"))
			}
			c.fragment = c.ready.(*format.Fragment)
			if len(c.result.Locations) != 0 {
				if _, err := FieldDisplays(c.fragment, c.result.Locations, c.result.profile); err != nil {
					return c.fail(wrap(c.path, err))
				}
			}
			c.ready = nil
			c.commit()
			return c.finish(), nil
		}
	}
}

func (c *dataCursor) supply(ctx context.Context, n *dataNeed, b []byte, fetchErr error) error {
	return c.accept(ctx, n, b, fetchErr, true)
}
func (c *dataCursor) accept(ctx context.Context, n *dataNeed, b []byte, fetchErr error, host bool) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.done || !c.live() || !sameDataNeed(n, c.need) {
		return fail(inconsistent(c.path, "unexpected data supply"))
	}
	var err error
	if n.Metadata != nil {
		err = c.snapshot.accept(ctx, *n.Metadata, b, fetchErr, host)
	} else if c.route != nil {
		err = c.route.supply(ctx, *n.Record, b, fetchErr)
	} else {
		c.ready, err = c.slot.accept(ctx, b, fetchErr)
		c.slot = nil
	}
	c.need = nil
	if err != nil {
		return fail(err)
	}
	if !c.live() {
		return fail(inconsistent(c.path, "data operation replaced"))
	}
	return nil
}
func (c *dataCursor) run(ctx context.Context) (Result, *format.Fragment, error) {
	defer c.close()
	for {
		step, err := c.advance(ctx, false)
		if err != nil {
			return Result{}, nil, err
		}
		if step.Done {
			return step.Result, step.Fragment, nil
		}
		path, limit := "", int64(0)
		if step.Need.Metadata != nil {
			path, limit = step.Need.Metadata.Path, step.Need.Metadata.Limit
		} else {
			path, limit = step.Need.Record.Desc.Path(), int64(step.Need.Record.Desc.StoredSize)
		}
		b, fetchErr := c.e.fetcher.Fetch(ctx, path, limit)
		if err := c.accept(ctx, step.Need, b, fetchErr, false); err != nil {
			return Result{}, nil, err
		}
	}
}

func (e *Engine) validateReference(ref ResultReference) error {
	if err := e.validateFieldReference(ref); err != nil {
		return err
	}
	if err := e.current(Result{generation: ref.Generation}); err != nil {
		return err
	}
	if _, ok := e.manifest.Language(ref.Profile); !ok {
		return &format.Error{Code: format.CodeInvalid, Msg: "invalid result reference"}
	}
	if len(ref.Positions) != len(ref.Weights) {
		return &format.Error{Code: format.CodeInvalid, Msg: "invalid result reference"}
	}
	for i, p := range ref.Positions {
		if p >= ref.WordCount || (i > 0 && p <= ref.Positions[i-1]) {
			return &format.Error{Code: format.CodeInvalid, Msg: "invalid result reference"}
		}
		w := ref.Weights[i]
		if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
			return &format.Error{Code: format.CodeInvalid, Msg: "invalid result reference"}
		}
	}
	return nil
}
func (e *Engine) queryRoute(profile string) (format.Descriptor, tree, error) {
	if !format.IsColumnManifest(e.manifest.Schema) {
		return e.manifest.Documents, tree{leaf: format.KindDocValues}, nil
	}
	l, ok := e.manifest.Language(profile)
	if !ok || l.QueryValues == nil {
		return format.Descriptor{}, tree{}, inconsistent(e.head.Manifest.Path, "no query root for %s", profile)
	}
	return *l.QueryValues, tree{leaf: format.KindQueryValues, profile: profile}, nil
}
func (e *Engine) queryRow(r format.Record, d format.Descriptor, profile string, id uint32) (format.DocValue, error) {
	if !format.IsColumnManifest(e.manifest.Schema) {
		if r != nil {
			docs := r.(*format.DocValues).Docs
			i := sort.Search(len(docs), func(i int) bool { return docs[i].DocID >= id })
			if i < len(docs) && docs[i].DocID == id {
				return docs[i], nil
			}
		}
		return format.DocValue{}, inconsistent(d.Path(), "no document values for document %d", id)
	}
	if r != nil {
		q := r.(*format.QueryValues)
		i := columnRow(q.Docs, id)
		if i >= 0 {
			return format.DocValue{DocID: id, Language: profile, URL: q.URLs[i], WordCount: q.WordCounts[i]}, nil
		}
	}
	return format.DocValue{}, inconsistent(d.Path(), "no query values for document %d", id)
}
func fragmentRow(r format.Record, d format.Descriptor, id uint32) (format.Descriptor, error) {
	if r != nil {
		v := r.(*format.FragmentRefs)
		i := columnRow(v.Docs, id)
		if i >= 0 {
			return format.Descriptor{Kind: format.KindFragment, Digest: v.Digests[i], StoredSize: v.StoredSizes[i], DecodedSize: v.DecodedSizes[i]}, nil
		}
	}
	return format.Descriptor{}, inconsistent(d.Path(), "no fragment reference for document %d", id)
}
func (e *Engine) checkFragment(r Result) func(format.Record) error {
	return func(rec format.Record) error {
		f, ok := rec.(*format.Fragment)
		if !ok {
			return fmt.Errorf("%w: expected a fragment", errInconsistent)
		}
		if format.IsColumnManifest(e.manifest.Schema) && len(f.Spans) != int(r.wordCount) {
			return fmt.Errorf("%w: fragment word count", errInconsistent)
		}
		if f.DocID != r.DocID || f.URL != r.URL {
			return fmt.Errorf("%w: fragment of document %d at %q, want %d at %q", errInconsistent, f.DocID, f.URL, r.DocID, r.URL)
		}
		return nil
	}
}

// Data resolves a browser reference and loads its fragment, preserving separate
// refresh and cache-admission boundaries for the two phases.
func (e *Engine) Data(ctx context.Context, ref ResultReference) (Result, *format.Fragment, error) {
	return newDataCursor(e, dataCombined, ref, Result{}).run(ctx)
}
