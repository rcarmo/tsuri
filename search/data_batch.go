package search

import (
	"context"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type DataBatchItem struct {
	Result   Result
	Fragment *format.Fragment
}

type DataBatchStep struct {
	Need  *Need
	Needs []Need
	Done  bool
	Items []DataBatchItem
}

type dataBatchSlot struct {
	ref       ResultReference
	profName  string
	pageRoute *routeCursor
	fragDesc  format.Descriptor
	fragLoad  *recordCursor
	fragment  *format.Fragment
}

// DataBatchCursor resolves multiple ResultReferences in two parallel waves
// (deduplicated PageLeafs -> deduplicated Fragments) within one atomic request.
type DataBatchCursor struct {
	e            *Engine
	q            *objectRequest
	slots        []dataBatchSlot
	refresh      *SnapshotCursor
	profRefs     map[string]format.ProfileRef
	profLoads    map[string]*recordCursor
	profiles     map[string]format.ProfileIndex
	pagesByProf  map[string][]format.Page
	profReady    bool
	pagesStarted bool
	pagesReady   bool
	fragsStarted bool
	batchNeeds   []Need
	batchWaiters map[uint64]*batchWaiter
	done         bool
	terminal     error
}

func (e *Engine) BeginDataBatch(refs []ResultReference) *DataBatchCursor {
	c := &DataBatchCursor{e: e}
	for _, ref := range refs {
		if err := referenceShape(ref); err != nil {
			c.terminal = err
			c.done = true
			return c
		}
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
	c.slots = make([]dataBatchSlot, len(refs))
	for i, ref := range refs {
		r := cloneReference(ref)
		c.slots[i] = dataBatchSlot{ref: r, profName: r.Profile}
	}
	e.dataBatch = c
	c.refresh = e.start(true)
	return c
}

func (c *DataBatchCursor) release() {
	if c.e.dataBatch == c {
		c.e.dataBatch = nil
	}
	c.q = nil
	c.slots = nil
	c.refresh = nil
	c.profRefs = nil
	c.profLoads = nil
	c.profiles = nil
	c.pagesByProf = nil
	c.batchNeeds = nil
	c.batchWaiters = nil
	c.done = true
}

func (c *DataBatchCursor) fail(err error) (DataBatchStep, error) {
	if c.refresh != nil {
		c.refresh.Close()
	}
	if c.q != nil {
		c.q.abort()
	}
	c.release()
	c.terminal = err
	return DataBatchStep{}, err
}

func (c *DataBatchCursor) Close() {
	if !c.done {
		_, _ = c.fail(failure("head.json", CodeInconsistent, "data batch closed or replaced"))
	}
}

func (c *DataBatchCursor) guard(ctx context.Context) error {
	valid := func() bool { return !c.done && c.e.dataBatch == c }
	if !valid() {
		return failure("head.json", CodeInconsistent, "data batch replaced")
	}
	if c.q != nil {
		if err := c.q.guard(ctx); err != nil {
			return wrap("head.json", err)
		}
	} else if err := ctx.Err(); err != nil {
		return wrap("head.json", err)
	}
	if !valid() {
		return failure("head.json", CodeInconsistent, "data batch replaced")
	}
	return nil
}

func (c *DataBatchCursor) pendingStep() DataBatchStep {
	needs := slices.Clone(c.batchNeeds)
	first := needs[0]
	return DataBatchStep{Need: &first, Needs: needs}
}

func (c *DataBatchCursor) addNeed(byPath map[string]*batchWaiter, n Need, supply batchSupplyFunc) {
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

func (c *DataBatchCursor) beginProfiles() error {
	gen := string(c.e.Generation())
	c.profRefs = map[string]format.ProfileRef{}
	for i := range c.slots {
		ref := &c.slots[i].ref
		if ref.Generation != gen {
			return failure(c.e.head.Manifest.Path, CodeInconsistent, "result belongs to a different snapshot")
		}
		if _, seen := c.profRefs[ref.Profile]; seen {
			continue
		}
		var found format.ProfileRef
		for _, p := range c.e.manifest.Profiles {
			if p.Name == ref.Profile {
				found = p
				break
			}
		}
		if found.Name == "" {
			return failure(c.e.head.Manifest.Path, format.CodeInvalid, "unknown result profile")
		}
		c.profRefs[ref.Profile] = found
	}
	c.q = c.e.startRequest()
	c.profLoads = make(map[string]*recordCursor, len(c.profRefs))
	c.profiles = make(map[string]format.ProfileIndex, len(c.profRefs))
	c.pagesByProf = make(map[string][]format.Page, len(c.profRefs))
	for name, pref := range c.profRefs {
		pCopy := pref
		c.profLoads[name] = c.q.parallelRecordCursor(pCopy.Index, format.Context{Analyser: format.Analyser, Profile: pCopy.Name}, func(rec format.Record) error {
			pi, ok := rec.(*format.ProfileIndex)
			if !ok {
				return failure(pCopy.Index.Path(), format.CodeKind, "expected profile index")
			}
			if pi.Ranking != c.e.manifest.Ranking || pi.Documents != pCopy.Documents {
				return failure(pCopy.Index.Path(), CodeInconsistent, "profile index differs from manifest")
			}
			return nil
		})
	}
	if len(c.profLoads) == 0 {
		c.profReady = true
	}
	return nil
}

func (c *DataBatchCursor) Next(ctx context.Context) (DataBatchStep, error) {
	if c.terminal != nil {
		return DataBatchStep{}, c.terminal
	}
	if c.done {
		return DataBatchStep{Done: true}, nil
	}
	if err := c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if len(c.batchNeeds) > 0 {
		return c.pendingStep(), nil
	}
	if len(c.slots) == 0 {
		c.release()
		return DataBatchStep{Done: true, Items: []DataBatchItem{}}, nil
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
			byPath := map[string]*batchWaiter{}
			c.addNeed(byPath, *step.Need, c.refresh.Supply)
			return c.pendingStep(), nil
		}
		c.refresh = nil
		if err = c.beginProfiles(); err != nil {
			return c.fail(err)
		}
	}
	for !c.profReady {
		byPath := map[string]*batchWaiter{}
		for name, rc := range c.profLoads {
			step, err := rc.Next(ctx)
			if err != nil {
				return c.fail(err)
			}
			if step.Need != nil {
				cur := rc
				c.addNeed(byPath, *step.Need, cur.Supply)
				continue
			}
			pi := step.Record.(*format.ProfileIndex)
			c.profiles[name] = *pi
			c.pagesByProf[name] = c.e.pagesFor(c.profRefs[name].Index.Digest, pi)
			rc.close()
			delete(c.profLoads, name)
		}
		if len(c.batchNeeds) > 0 {
			return c.pendingStep(), nil
		}
		c.profReady = true
	}
	if !c.pagesStarted {
		c.pagesStarted = true
		for i := range c.slots {
			slot := &c.slots[i]
			pi := c.profiles[slot.profName]
			piPath := c.profRefs[slot.profName].Index.Path()
			for _, loc := range slot.ref.Locations {
				known := false
				for _, f := range pi.Fields {
					if f.Name == loc.Field {
						known = true
						break
					}
				}
				if !known {
					return c.fail(failure(piPath, format.CodeInvalid, "unknown reference field"))
				}
			}
			if _, ok := format.PageInExpanded(c.pagesByProf[slot.profName], slot.ref.DocID); !ok {
				return c.fail(failure(piPath, format.CodeInvalid, "required result page is missing"))
			}
			key := format.IDKey(slot.ref.DocID)
			r, err := newRoute(ctx, c.q, tree.Collection{Role: format.RolePages, Context: format.Context{Profile: pi.Name}}, pi.Pages, routeSpan{Low: &key, High: &key})
			if err != nil {
				return c.fail(err)
			}
			slot.pageRoute = r
		}
	}
	for !c.pagesReady {
		byPath := map[string]*batchWaiter{}
		allDone := true
		for i := range c.slots {
			slot := &c.slots[i]
			for slot.pageRoute != nil {
				step, err := slot.pageRoute.Next(ctx)
				if err != nil {
					return c.fail(err)
				}
				if step.Need != nil {
					allDone = false
					rt := slot.pageRoute
					c.addNeed(byPath, *step.Need, rt.Supply)
					break
				}
				if step.Done {
					return c.fail(failure(c.profRefs[slot.profName].Index.Path(), CodeInconsistent, "page leaf missing required document ID"))
				}
				leaf := step.Leaf.(*format.PageLeaf)
				var abs uint32
				found := false
				for _, row := range leaf.Pages {
					abs += row.DocDelta
					if abs == slot.ref.DocID {
						slot.fragDesc = row.Fragment()
						found = true
						break
					}
				}
				if found {
					for {
						endStep, endErr := slot.pageRoute.Next(ctx)
						if endErr != nil {
							return c.fail(endErr)
						}
						if endStep.Done {
							break
						}
						if endStep.Need != nil {
							return c.fail(failure(c.profRefs[slot.profName].Index.Path(), CodeInconsistent, "duplicate page leaf route"))
						}
					}
					slot.pageRoute = nil
					break
				}
			}
		}
		if len(c.batchNeeds) > 0 {
			return c.pendingStep(), nil
		}
		if allDone {
			c.pagesReady = true
		}
	}
	if !c.fragsStarted {
		c.fragsStarted = true
		for i := range c.slots {
			slot := &c.slots[i]
			sCopy := slot
			slot.fragLoad = c.q.parallelRecordCursor(slot.fragDesc, format.Context{}, func(record format.Record) error {
				f, ok := record.(*format.Fragment)
				if !ok || f.DocID != sCopy.ref.DocID {
					return failure(sCopy.fragDesc.Path(), CodeInconsistent, "fragment identity differs from page table")
				}
				if _, err := FieldDisplays(f, sCopy.ref.Locations, sCopy.profName); err != nil {
					return wrap(sCopy.fragDesc.Path(), err)
				}
				return nil
			})
		}
	}
	for {
		byPath := map[string]*batchWaiter{}
		allDone := true
		for i := range c.slots {
			slot := &c.slots[i]
			if slot.fragLoad == nil {
				continue
			}
			step, err := slot.fragLoad.Next(ctx)
			if err != nil {
				return c.fail(err)
			}
			if step.Need != nil {
				allDone = false
				fl := slot.fragLoad
				c.addNeed(byPath, *step.Need, fl.Supply)
				continue
			}
			slot.fragment = cloneFragment(step.Record.(*format.Fragment))
			slot.fragLoad.close()
			slot.fragLoad = nil
		}
		if len(c.batchNeeds) > 0 {
			return c.pendingStep(), nil
		}
		if allDone {
			break
		}
	}

	items := make([]DataBatchItem, len(c.slots))
	for i, slot := range c.slots {
		ref := cloneReference(slot.ref)
		items[i] = DataBatchItem{
			Result:   Result{DocID: ref.DocID, URL: strings.Clone(slot.fragment.URL), Positions: ref.Positions, Weights: ref.Weights, Locations: ref.Locations, profile: ref.Profile, generation: c.q.generation},
			Fragment: slot.fragment,
		}
	}
	if err := c.q.finish(ctx); err != nil {
		return c.fail(err)
	}
	c.release()
	return DataBatchStep{Done: true, Items: items}, nil
}

func (c *DataBatchCursor) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	fail := func(err error) error { _, e := c.fail(err); return e }
	if c.terminal != nil {
		return c.terminal
	}
	if err := c.guard(ctx); err != nil {
		return fail(err)
	}
	w := c.batchWaiters[n.Token]
	if w == nil || w.need != n {
		return fail(failure(n.Path, CodeInconsistent, "unexpected data batch supply"))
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

func (e *Engine) DataBatch(ctx context.Context, refs []ResultReference) ([]DataBatchItem, error) {
	c := e.BeginDataBatch(refs)
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return nil, err
		}
		if step.Done {
			return step.Items, nil
		}
		for _, n := range step.Needs {
			raw, fetchErr := e.fetcher.Fetch(ctx, n.Path, n.Limit)
			if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
				return nil, err
			}
		}
	}
}
