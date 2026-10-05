package search

import (
	"context"
	"fmt"

	"gitea.local/rcarmo/tsuri/format"
)

// requestState survives cache eviction, but never survives the owning request.
// It stores descriptors rather than decoded records.
type requestState struct {
	abandoned   bool
	descriptors map[string]format.Descriptor
}

type recordLoad struct {
	engine     *Engine
	request    *requestState
	desc       format.Descriptor
	check      func(format.Record) error
	consumed   bool
	transition *engineTransition
	dataOwner  *dataState
}

func descriptorConflict(d, old format.Descriptor) error {
	return &Error{Path: d.Path(), Code: format.CodeDescriptor, Err: fmt.Errorf("reference kind %d size %d/%d conflicts with loaded kind %d size %d/%d", d.Kind, d.StoredSize, d.DecodedSize, old.Kind, old.StoredSize, old.DecodedSize)}
}

// lookupRecord performs no fetching. A missing record returns an owned supply
// slot; the native driver and staged cursors use the same acceptance checks.
func (e *Engine) lookupRecord(ctx context.Context, d format.Descriptor, check func(format.Record) error) (format.Record, *recordLoad, error) {
	request, transition, owner := e.request, e.transition, e.dataOwner
	valid := func() bool { return e.request == request && e.transition == transition && e.dataOwner == owner }
	if err := ctx.Err(); err != nil {
		return nil, nil, wrap(d.Path(), err)
	}
	if !valid() {
		return nil, nil, inconsistent(d.Path(), "record lookup replaced")
	}
	if e.request != nil {
		if old, ok := e.request.descriptors[d.Digest]; ok && old != d {
			return nil, nil, descriptorConflict(d, old)
		}
		e.request.descriptors[d.Digest] = d
	}
	c, ok := e.cache[d.Digest]
	if !ok {
		c, ok = e.pending[d.Digest]
	}
	if ok {
		if c.desc != d {
			return nil, nil, descriptorConflict(d, c.desc)
		}
		if check != nil {
			if err := check(c.rec); err != nil {
				return nil, nil, wrap(d.Path(), err)
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, wrap(d.Path(), err)
		}
		if !valid() {
			return nil, nil, inconsistent(d.Path(), "record lookup replaced")
		}
		e.touchCached(c)
		return c.rec, nil, nil
	}
	return nil, &recordLoad{engine: e, request: e.request, desc: d, check: check, transition: transition, dataOwner: owner}, nil
}

func (l *recordLoad) accept(ctx context.Context, b []byte, fetchErr error) (format.Record, error) {
	p := l.desc.Path()
	check := l.check
	l.check = nil
	valid := func() bool {
		return l.engine.request == l.request && l.engine.transition == l.transition && l.engine.dataOwner == l.dataOwner
	}
	if l.consumed || !valid() {
		l.consumed = true
		return nil, inconsistent(p, "stale record supply")
	}
	l.consumed = true
	if fetchErr != nil {
		return nil, wrap(p, fetchErr)
	}
	if err := ctx.Err(); err != nil {
		return nil, wrap(p, err)
	}
	if !valid() {
		return nil, inconsistent(p, "record supply replaced")
	}
	r, err := format.DecodeRecord(l.desc, b)
	if err != nil {
		return nil, wrap(p, err)
	}
	if check != nil {
		if err := check(r); err != nil {
			return nil, wrap(p, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, wrap(p, err)
	}
	if !valid() {
		return nil, inconsistent(p, "record supply replaced")
	}
	if l.engine.pending != nil {
		// Another slot may have supplied this object while this slot waited.
		// Validate both responses, but keep only one node per digest.
		c := l.engine.cache[l.desc.Digest]
		if c == nil {
			c = l.engine.pending[l.desc.Digest]
		}
		if c != nil {
			if c.desc != l.desc {
				return nil, descriptorConflict(l.desc, c.desc)
			}
			l.engine.touchCached(c)
		} else {
			l.engine.retainPending(&cached{desc: l.desc, rec: r})
		}
	}
	return r, nil
}
