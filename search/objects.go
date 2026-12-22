package search

import (
	"context"
	"gitea.local/rcarmo/tsuri/format"
)

// DefaultCacheBytes is an accounted decoded-object budget, not a heap limit.
const DefaultCacheBytes int64 = 32 << 20

// CacheStats accounts decoded objects, including pending request admission.
// Borrowed query scratch, allocator rounding and unused map buckets are excluded.
type CacheStats struct {
	LimitBytes, ResidentBytes, PendingBytes int64
	ResidentObjects, PendingObjects         int
}
type cached struct {
	desc         format.Descriptor
	record       format.Record
	pages        []format.Page
	bytes        int64
	older, newer *cached
	owner        *objectRequest
}
type objectRequest struct {
	e          *Engine
	generation format.Digest
	seen       map[format.Digest]format.Descriptor
	decoded    map[format.Digest]format.Record
	cursor     *recordCursor
	cursors    map[*recordCursor]struct{}
	routes     map[*routeCursor]struct{}
	matchers   map[*fieldMatcher]struct{}
	live       bool
}
type recordCursor struct {
	q             *objectRequest
	desc          format.Descriptor
	context       format.Context
	check         func(format.Record) error
	record        format.Record
	need          Need
	waiting, done bool
	parallel      bool
	terminal      error
}
type recordStep struct {
	Need   *Need
	Record format.Record
	Done   bool
}

func (e *Engine) cacheLimit() int64 {
	if e.options.CacheBytes == 0 {
		return DefaultCacheBytes
	}
	if e.options.CacheBytes < 0 {
		return 0
	}
	return e.options.CacheBytes
}

// CacheStats reports pending and resident accounting without touching the LRU.
func (e *Engine) CacheStats() CacheStats {
	s := CacheStats{LimitBytes: e.cacheLimit()}
	for _, v := range e.cache {
		if v.owner == nil {
			s.ResidentBytes += v.bytes
			s.ResidentObjects++
		} else {
			s.PendingBytes += v.bytes
			s.PendingObjects++
		}
	}
	return s
}
func (e *Engine) unlink(v *cached) {
	if v.older != nil {
		v.older.newer = v.newer
	} else {
		e.oldest = v.newer
	}
	if v.newer != nil {
		v.newer.older = v.older
	} else {
		e.newest = v.older
	}
	v.older, v.newer = nil, nil
}
func (e *Engine) appendCached(v *cached) {
	v.older = e.newest
	if e.newest != nil {
		e.newest.newer = v
	} else {
		e.oldest = v
	}
	e.newest = v
}
func (e *Engine) removeCached(v *cached) {
	e.unlink(v)
	delete(e.cache, v.desc.Digest)
	e.cacheBytes -= v.bytes
}
func (q *objectRequest) retain(d format.Descriptor, r format.Record) {
	e := q.e
	if old := e.cache[d.Digest]; old != nil {
		e.unlink(old)
		e.appendCached(old)
		return
	}
	n := recordBytes(r)
	if n < 0 {
		return
	}
	n += 512 + int64(len(d.Digest))
	limit := e.cacheLimit()
	if n > limit {
		return
	}
	for e.cacheBytes > limit-n {
		e.removeCached(e.oldest)
	}
	if e.cache == nil {
		e.cache = map[format.Digest]*cached{}
	}
	var pages []format.Page
	if pi, ok := r.(*format.ProfileIndex); ok {
		pages = pi.ExpandPages()
	}
	v := &cached{desc: d, record: r, pages: pages, bytes: n, owner: q}
	e.cache[d.Digest] = v
	e.appendCached(v)
	e.cacheBytes += n
}
func (e *Engine) resetObjects() {
	if e.request != nil {
		e.request.abort()
	}
	e.cache = nil
	e.oldest, e.newest = nil, nil
	e.cacheBytes = 0
}
func (e *Engine) beginRequest() *objectRequest {
	if e.dataBatch != nil {
		e.dataBatch.Close()
	}
	if e.data != nil {
		e.data.Close()
	}
	if e.query != nil {
		e.query.Close()
	}
	return e.startRequest()
}
func (e *Engine) startRequest() *objectRequest {
	if e.active != nil {
		e.active.Close()
	}
	if e.request != nil {
		e.request.abort()
	}
	q := &objectRequest{e: e, generation: e.Generation(), seen: map[format.Digest]format.Descriptor{}, decoded: map[format.Digest]format.Record{}, live: true}
	e.request = q
	return q
}
func (q *objectRequest) abort() {
	q.live = false
	q.seen = nil
	q.decoded = nil
	q.cursors = nil
	for route := range q.routes {
		route.release()
	}
	q.routes = nil
	for matcher := range q.matchers {
		matcher.release()
	}
	q.matchers = nil
	q.decoded = nil
	for cur := range q.cursors {
		cur.close()
	}
	q.cursors = nil
	if q.cursor != nil {
		q.cursor.close()
		q.cursor = nil
	}
	for _, v := range q.e.cache {
		if v.owner == q {
			q.e.removeCached(v)
		}
	}
	if q.e.request == q {
		q.e.request = nil
	}
}
func (q *objectRequest) guard(ctx context.Context) error {
	valid := func() bool {
		return q.live && q.e.request == q && q.generation != "" && q.generation == q.e.Generation()
	}
	if !valid() {
		return failure("head.json", CodeInconsistent, "object request replaced or snapshot changed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !valid() {
		return failure("head.json", CodeInconsistent, "object request replaced or snapshot changed")
	}
	return nil
}
func (q *objectRequest) finish(ctx context.Context) error {
	if err := q.guard(ctx); err != nil {
		path := "head.json"
		if q.cursor != nil {
			path = q.cursor.desc.Path()
		}
		q.abort()
		return wrap(path, err)
	}
	for cur := range q.cursors {
		if !cur.done {
			q.abort()
			return failure("head.json", CodeInconsistent, "object request has unfinished work")
		}
	}
	if len(q.routes) != 0 || len(q.matchers) != 0 || q.cursor != nil && !q.cursor.done {
		q.abort()
		return failure("head.json", CodeInconsistent, "object request has unfinished work")
	}
	for _, v := range q.e.cache {
		if v.owner == q {
			v.owner = nil
		}
	}
	q.live = false
	q.seen = nil
	if q.cursor != nil {
		q.cursor.close()
		q.cursor = nil
	}
	q.e.request = nil
	return nil
}

// recordCursor lends immutable records to the owning request. The optional
// check validates the parent range, count, aggregate and other route context.
func (q *objectRequest) recordCursor(d format.Descriptor, ctx format.Context, check func(format.Record) error) *recordCursor {
	if q.cursor != nil {
		q.cursor.close()
	}
	c := &recordCursor{q: q, desc: d, context: ctx, check: check}
	q.cursor = c
	return c
}
func (q *objectRequest) parallelRecordCursor(d format.Descriptor, ctx format.Context, check func(format.Record) error) *recordCursor {
	c := &recordCursor{q: q, desc: d, context: ctx, check: check, parallel: true}
	if q.cursors == nil {
		q.cursors = map[*recordCursor]struct{}{}
	}
	q.cursors[c] = struct{}{}
	return c
}
func (c *recordCursor) close() {
	c.check = nil
	c.record = nil
	c.waiting = false
	if c.parallel && c.q != nil {
		delete(c.q.cursors, c)
	}
	if c.terminal == nil {
		c.terminal = failure(c.desc.Path(), CodeInconsistent, "object cursor closed or replaced")
	}
}
func (c *recordCursor) fail(err error) (recordStep, error) {
	c.q.abort()
	c.terminal = err
	return recordStep{}, err
}
func (c *recordCursor) guard(ctx context.Context) error {
	if err := c.q.guard(ctx); err != nil {
		return wrap(c.desc.Path(), err)
	}
	if c.parallel {
		if _, ok := c.q.cursors[c]; !ok {
			return failure(c.desc.Path(), CodeInconsistent, "object cursor replaced")
		}
		return nil
	}
	if c.q.cursor != c {
		return failure(c.desc.Path(), CodeInconsistent, "object cursor replaced")
	}
	return nil
}
func (c *recordCursor) Next(ctx context.Context) (recordStep, error) {
	if c.terminal != nil {
		c.q.abort()
		return recordStep{}, c.terminal
	}
	if err := c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if c.done {
		return recordStep{Record: c.record, Done: true}, nil
	}
	if c.waiting {
		n := c.need
		return recordStep{Need: &n}, nil
	}
	if d, ok := c.q.seen[c.desc.Digest]; ok && d != c.desc {
		return c.fail(failure(c.desc.Path(), format.CodeDescriptor, "conflicting request descriptor"))
	}
	if old := c.q.e.cache[c.desc.Digest]; old != nil && old.desc != c.desc {
		return c.fail(failure(c.desc.Path(), format.CodeDescriptor, "conflicting cached descriptor"))
	}
	if err := c.desc.Validate(false); err != nil {
		return c.fail(wrap(c.desc.Path(), err))
	}
	c.q.seen[c.desc.Digest] = c.desc
	if c.record == nil {
		if c.parallel && c.q.decoded[c.desc.Digest] != nil {
			c.record = c.q.decoded[c.desc.Digest]
		} else if v := c.q.e.cache[c.desc.Digest]; v != nil {
			c.record = v.record
		} else {
			if c.q.e.nextToken == ^uint64(0) {
				return c.fail(failure(c.desc.Path(), CodeInconsistent, "supply token exhausted"))
			}
			c.q.e.nextToken++
			c.need = Need{Token: c.q.e.nextToken, Path: c.desc.Path(), Limit: int64(c.desc.StoredSize), owner: c}
			c.waiting = true
			n := c.need
			return recordStep{Need: &n}, nil
		}
	}
	record := c.record
	if err := format.CheckContext(record, c.context); err != nil {
		return c.fail(wrap(c.desc.Path(), err))
	}
	var checkErr error
	if c.check != nil {
		checkErr = c.check(record)
	}
	if err := c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if checkErr != nil {
		return c.fail(wrap(c.desc.Path(), checkErr))
	}
	c.q.retain(c.desc, record)
	c.done = true
	return recordStep{Record: record, Done: true}, nil
}
func (c *recordCursor) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.terminal != nil {
		c.q.abort()
		return c.terminal
	}
	if err := c.guard(ctx); err != nil {
		return fail(err)
	}
	if !c.waiting || c.need != n {
		return fail(failure(c.desc.Path(), CodeInconsistent, "unexpected object supply"))
	}
	if fetchErr != nil {
		return fail(wrap(c.desc.Path(), fetchErr))
	}
	if rec := c.q.decoded[c.desc.Digest]; rec != nil && raw == nil {
		if err := format.CheckContext(rec, c.context); err != nil {
			return fail(wrap(c.desc.Path(), err))
		}
		c.record = rec
		c.waiting = false
		return nil
	}
	record, err := format.DecodeRecord(raw, c.desc, c.context)
	if err != nil {
		return fail(wrap(c.desc.Path(), err))
	}
	if c.q.decoded != nil {
		c.q.decoded[c.desc.Digest] = record
	}
	c.record = record
	c.waiting = false
	return nil
}
func (c *recordCursor) run(ctx context.Context) (format.Record, error) {
	for {
		s, err := c.Next(ctx)
		if err != nil {
			return nil, err
		}
		if s.Done {
			return s.Record, nil
		}
		n := *s.Need
		raw, fetchErr := c.q.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return nil, err
		}
	}
}

func (e *Engine) pagesFor(digest format.Digest, pi *format.ProfileIndex) []format.Page {
	if v := e.cache[digest]; v != nil && v.pages != nil {
		return v.pages
	}
	return pi.ExpandPages()
}
