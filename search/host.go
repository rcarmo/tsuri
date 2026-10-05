package search

import (
	"context"
	"fmt"
	"slices"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// HostNeedKind distinguishes JSON metadata from a typed immutable record.
type HostNeedKind uint8

const (
	HostMetadata HostNeedKind = iota + 1
	HostRecord
)

type hostIdentity struct{ used bool }

// HostNeed is a copied, operation-bound request. Return it unchanged to Supply.
// It cannot be reconstructed from public fields; bridges retain the value.
type HostNeed struct {
	Kind       HostNeedKind
	Token      uint64
	Path       string
	Limit      int64
	Descriptor format.Descriptor
	owner      *hostIdentity
}

// HostOutput owns transferred results. Release drops only these references.
type HostOutput struct {
	Engine   *Engine
	Response Response
	Result   Result
	Fragment *format.Fragment
}

func (o *HostOutput) Release() {
	if o != nil {
		*o = HostOutput{}
	}
}

type HostStep struct {
	Need   *HostNeed
	Done   bool
	Output *HostOutput
}

// Operation is a single-threaded continuation. It performs no Fetch calls.
// Close or Cancel before completion is terminal; output transfers only once.
type Operation struct {
	e         *Engine
	identity  *hostIdentity
	open      *snapshotCursor
	query     *queryCursor
	data      *dataCursor
	opt       Options
	need      *HostNeed
	metadata  *metadataNeed
	childNeed *dataNeed
	busy      bool
	done      bool
	terminal  error
}
type hostFetcher struct{}

func (hostFetcher) Fetch(_ context.Context, path string, _ int64) ([]byte, error) {
	return nil, inconsistent(path, "host engine requires staged supply")
}

func beginHost(e *Engine) *Operation {
	o := &Operation{e: e, identity: &hostIdentity{used: true}}
	if old := e.hostOperation; old != nil {
		if old.busy {
			err := inconsistent(old.path(), "host operation replaced during callback")
			old.stop(err)
			o.terminal = err
			o.done = true
			o.e = nil
			return o
		}
		old.stop(inconsistent(old.path(), "host operation replaced"))
	}
	e.hostOperation = o
	return o
}

// BeginOpen stages an engine without a fetcher. A verified Engine is returned
// only in the completed output; native calls that need I/O fail deterministically.
func BeginOpen(opt Options) *Operation {
	e := &Engine{fetcher: hostFetcher{}}
	o := beginHost(e)
	o.opt = opt
	o.open = newSnapshotCursor(e, snapshotOpen, format.FileRef{})
	return o
}
func (e *Engine) BeginQuery(req Request) *Operation {
	o := beginHost(e)
	if o.terminal == nil {
		o.query = newQueryCursor(e, req, false)
	}
	return o
}
func (e *Engine) BeginFilterValues(profile string) *Operation {
	o := beginHost(e)
	if o.terminal == nil {
		o.query = newQueryCursor(e, Request{Profile: profile}, true)
	}
	return o
}
func (e *Engine) BeginData(ref ResultReference) *Operation {
	o := beginHost(e)
	if o.terminal == nil {
		o.data = newDataCursor(e, dataCombined, ref, Result{})
	}
	return o
}
func (o *Operation) path() string {
	if o.need != nil {
		return o.need.Path
	}
	if o.query != nil {
		return o.query.path
	}
	if o.data != nil {
		return o.data.path
	}
	if o.open != nil {
		return o.open.path
	}
	return "head.json"
}
func (o *Operation) cleanup() {
	if o.open != nil {
		o.open.close()
		o.open = nil
	}
	if o.query != nil {
		o.query.close()
		o.query = nil
	}
	if o.data != nil {
		o.data.close()
		o.data = nil
	}
	if o.e != nil && o.e.hostOperation == o {
		o.e.hostOperation = nil
	}
	o.e = nil
	o.opt = Options{}
	o.need = nil
	o.metadata = nil
	o.childNeed = nil
}
func (o *Operation) stop(err error) error {
	if o.terminal == nil {
		o.terminal = err
	}
	o.done = true
	// Invalidate callback-visible ownership immediately. Children remain
	// addressable until the in-flight call has unwound.
	if o.open != nil {
		o.open.owner.live = false
	}
	if o.query != nil {
		o.query.owner.live = false
	}
	if o.data != nil {
		o.data.owner.live = false
	}
	if !o.busy {
		o.cleanup()
	}
	return o.terminal
}
func (o *Operation) Cancel() {
	if !o.done {
		o.stop(wrap(o.path(), context.Canceled))
	}
}
func (o *Operation) Close() {
	if !o.done {
		o.stop(inconsistent(o.path(), "host operation closed"))
	} else if !o.busy {
		o.cleanup()
	}
}
func (o *Operation) alive() error {
	if o.terminal != nil {
		return o.terminal
	}
	if o.done || o.e == nil || o.e.hostOperation != o {
		return inconsistent(o.path(), "host operation ended")
	}
	if o.open != nil && !o.open.live() {
		return inconsistent(o.path(), "host open replaced")
	}
	if o.query != nil {
		if !o.query.live() {
			return inconsistent(o.path(), "host query replaced")
		}
		if err := o.query.childError(); err != nil {
			return err
		}
	}
	if o.data != nil && !o.data.live() {
		return inconsistent(o.path(), "host data replaced")
	}
	return nil
}

type hostContext struct {
	context.Context
	op *Operation
}

func (c hostContext) Err() error {
	err := c.Context.Err()
	if invalid := c.op.alive(); invalid != nil {
		return invalid
	}
	return err
}

// callClock wraps only this synchronous invocation, never the engine lifetime.
func (o *Operation) callClock() func() {
	e := o.e
	original := e.opt.Now
	e.opt.Now = func() time.Time {
		var now time.Time
		if original == nil {
			now = time.Now()
		} else {
			now = original()
		}
		if err := o.alive(); err != nil {
			o.stop(err)
		}
		return now
	}
	return func() { e.opt.Now = original }
}
func (o *Operation) enter() error {
	if o.terminal != nil {
		return o.terminal
	}
	if o.busy {
		return o.stop(inconsistent(o.path(), "reentrant host operation"))
	}
	if err := o.alive(); err != nil {
		return o.stop(err)
	}
	o.busy = true
	return nil
}
func (o *Operation) leave() {
	o.busy = false
	if o.done {
		o.cleanup()
	}
}
func (o *Operation) exportNeed(meta *metadataNeed, child *dataNeed) HostStep {
	o.metadata = nil
	o.childNeed = cloneDataNeed(child)
	if meta != nil {
		n := *meta
		o.metadata = &n
	}
	m := meta
	if child != nil {
		m = child.Metadata
	}
	n := HostNeed{owner: o.identity}
	if m != nil {
		n.Kind = HostMetadata
		n.Token = m.Token
		n.Path = m.Path
		n.Limit = m.Limit
	} else {
		r := child.Record
		n.Kind = HostRecord
		n.Token = r.Token
		n.Path = r.Desc.Path()
		n.Limit = int64(r.Desc.StoredSize)
		n.Descriptor = r.Desc
	}
	o.need = &n
	out := n
	return HostStep{Need: &out}
}
func (o *Operation) Next(ctx context.Context) (HostStep, error) {
	if o.terminal != nil {
		return HostStep{}, o.terminal
	}
	if o.done {
		return HostStep{Done: true}, nil
	}
	if err := o.enter(); err != nil {
		return HostStep{}, err
	}
	defer o.leave()
	ctx = hostContext{Context: ctx, op: o}
	if o.open == nil {
		restore := o.callClock()
		defer restore()
	}
	var out *HostOutput
	switch {
	case o.open != nil:
		s, err := o.open.next(ctx)
		if err != nil {
			return HostStep{}, o.stop(err)
		}
		if s.Need != nil {
			return o.exportNeed(s.Need, nil), nil
		}
		if o.terminal != nil {
			return HostStep{}, o.terminal
		}
		// Match OpenWith: options and the initial clock follow validation.
		o.open.close()
		o.open = nil
		o.e.opt = o.opt
		o.e.resetCache()
		now := o.e.now()
		if err := o.alive(); err != nil {
			return HostStep{}, o.stop(err)
		}
		o.e.opened = now
		out = &HostOutput{Engine: o.e}
	case o.query != nil:
		s, err := o.query.next(ctx)
		if err != nil {
			return HostStep{}, o.stop(err)
		}
		if o.terminal != nil {
			return HostStep{}, o.terminal
		}
		if s.Need != nil {
			return o.exportNeed(nil, s.Need), nil
		}
		for i := range s.Response.Results {
			s.Response.Results[i].sorts = slices.Clone(s.Response.Results[i].sorts)
		}
		out = &HostOutput{Response: s.Response}
	case o.data != nil:
		s, err := o.data.next(ctx)
		if err != nil {
			return HostStep{}, o.stop(err)
		}
		if o.terminal != nil {
			return HostStep{}, o.terminal
		}
		if s.Need != nil {
			return o.exportNeed(nil, s.Need), nil
		}
		r := copyDataResult(s.Result)
		r.sorts = slices.Clone(r.sorts)
		out = &HostOutput{Result: r, Fragment: copyHostFragment(s.Fragment)}
	default:
		return HostStep{}, o.stop(inconsistent(o.path(), "host operation has no child"))
	}
	o.done = true
	return HostStep{Done: true, Output: out}, nil
}
func (o *Operation) Supply(ctx context.Context, n HostNeed, b []byte, fetchErr error) error {
	if err := o.enter(); err != nil {
		return err
	}
	defer o.leave()
	if o.need == nil || *o.need != n {
		return o.stop(inconsistent(o.path(), "unexpected host supply"))
	}
	if fetchErr == nil && int64(len(b)) > n.Limit {
		return o.stop(&Error{Path: n.Path, Code: format.CodeSize, Err: fmt.Errorf("response exceeds %d bytes", n.Limit)})
	}
	ctx = hostContext{Context: ctx, op: o}
	restore := o.callClock()
	defer restore()
	var err error
	switch {
	case o.open != nil:
		err = o.open.supply(ctx, *o.metadata, b, fetchErr)
	case o.query != nil:
		err = o.query.supply(ctx, o.childNeed, b, fetchErr)
	case o.data != nil:
		err = o.data.supply(ctx, o.childNeed, b, fetchErr)
	default:
		err = inconsistent(o.path(), "host operation has no waiting child")
	}
	if err != nil {
		return o.stop(err)
	}
	if o.terminal != nil {
		return o.terminal
	}
	o.need = nil
	o.metadata = nil
	o.childNeed = nil
	return nil
}
func copyHostFragment(f *format.Fragment) *format.Fragment {
	if f == nil {
		return nil
	}
	out := *f
	out.Spans = slices.Clone(f.Spans)
	out.Anchors = slices.Clone(f.Anchors)
	out.Meta = slices.Clone(f.Meta)
	out.Filters = slices.Clone(f.Filters)
	for i := range out.Filters {
		out.Filters[i].Values = slices.Clone(f.Filters[i].Values)
	}
	return &out
}
