package search

import (
	"gitea.local/rcarmo/tsuri/format"
	"unsafe"
)

// DefaultCacheBytes is 32 MiB, a conservative decoded-cache budget for browser
// readers. It leaves room for the decoder and query working set; it is not a
// process heap limit. Small working sets remain warm across requests.
const DefaultCacheBytes int64 = 32 << 20

// CacheStats describes currently retained objects, including the transaction.
// Bytes estimates Go structs, slice capacities and string payloads, plus a
// conservative 512-byte allowance per object for cache nodes and map storage.
// Shared strings are counted each time. Allocator rounding and unused map
// buckets are not measured. Running queries may retain references after eviction.
type CacheStats struct {
	LimitBytes      int64
	ResidentBytes   int64
	PendingBytes    int64
	ResidentObjects int
	PendingObjects  int
}

func (e *Engine) cacheLimit() int64 {
	if e.opt.CacheBytes == 0 {
		return DefaultCacheBytes
	}
	if e.opt.CacheBytes < 0 {
		return 0
	}
	return e.opt.CacheBytes
}

// CacheStats reports the accounted cache working set, without touching the LRU.
func (e *Engine) CacheStats() CacheStats {
	s := CacheStats{LimitBytes: e.cacheLimit(), ResidentObjects: len(e.cache), PendingObjects: len(e.pending)}
	for _, c := range e.cache {
		s.ResidentBytes += c.bytes
	}
	for _, c := range e.pending {
		s.PendingBytes += c.bytes
	}
	return s
}

func (e *Engine) resetCache() {
	e.markTransition()
	e.invalidateSnapshot()
	if e.request != nil {
		e.request.descriptors = nil
	}
	e.cache = map[string]*cached{}
	e.pending = nil
	e.request = nil
	e.oldest, e.newest = nil, nil
	e.cacheBytes = 0
}

func (e *Engine) unlinkCached(c *cached) {
	if c.older != nil {
		c.older.newer = c.newer
	} else {
		e.oldest = c.newer
	}
	if c.newer != nil {
		c.newer.older = c.older
	} else {
		e.newest = c.older
	}
	c.older, c.newer = nil, nil
}

func (e *Engine) touchCached(c *cached) {
	if e.newest == c {
		return
	}
	e.unlinkCached(c)
	e.appendCached(c)
}

func (e *Engine) appendCached(c *cached) {
	c.older = e.newest
	if e.newest != nil {
		e.newest.newer = c
	} else {
		e.oldest = c
	}
	e.newest = c
}

func (e *Engine) removeCached(c *cached) {
	e.unlinkCached(c)
	if c.pending {
		delete(e.pending, c.desc.Digest)
	} else {
		delete(e.cache, c.desc.Digest)
	}
	e.cacheBytes -= c.bytes
}

func (e *Engine) retainPending(c *cached) {
	c.bytes = 512 + int64(len(c.desc.Digest)) + recordBytes(c.rec)
	limit := e.cacheLimit()
	if c.bytes > limit {
		return
	}
	for e.cacheBytes > limit-c.bytes {
		e.removeCached(e.oldest)
	}
	c.pending = true
	e.pending[c.desc.Digest] = c
	e.appendCached(c)
	e.cacheBytes += c.bytes
}

// sliceBytes counts the backing array, including capacity beyond length.
func sliceBytes[T any](s []T) int64 {
	var v T
	return int64(cap(s)) * int64(unsafe.Sizeof(v))
}
func stringBytes(s []string) int64 {
	n := sliceBytes(s)
	for _, v := range s {
		n += int64(len(v))
	}
	return n
}
func sortBytes(s []format.SortField) int64 {
	n := sliceBytes(s)
	for _, v := range s {
		n += int64(len(v.Field) + len(v.Value))
	}
	return n
}

// recordBytes is explicit so new wire record types must choose accounting.
// Unknown types cannot enter the cache. Sizeof uses each target Go layout,
// including TinyGo, without reflection or traversing unrelated query state.
func recordBytes(rec format.Record) int64 {
	switch r := rec.(type) {
	case *format.Directory:
		n := int64(unsafe.Sizeof(*r)) + sliceBytes(r.Entries)
		for _, v := range r.Entries {
			n += int64(len(v.Low) + len(v.High) + len(v.Digest))
		}
		return n
	case *format.PostingsLeaf:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Profile)) + sliceBytes(r.Terms)
		for _, t := range r.Terms {
			n += int64(len(t.Key)) + stringBytes(t.Surfaces) + sliceBytes(t.Docs)
			for _, d := range t.Docs {
				n += sliceBytes(d.Runs)
				for _, run := range d.Runs {
					n += sliceBytes(run.Positions)
				}
			}
		}
		return n
	case *format.PostingsRoot:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Analyser)+len(r.Profile)+len(r.Key)+len(r.Blocks.Digest))
	case *format.DocValues:
		n := int64(unsafe.Sizeof(*r)) + sliceBytes(r.Docs)
		for _, d := range r.Docs {
			n += int64(len(d.Language)+len(d.URL)+len(d.Fragment)) + sortBytes(d.Sorts)
		}
		return n
	case *format.FilterLeaf:
		n := int64(unsafe.Sizeof(*r)) + sliceBytes(r.Memberships)
		for _, m := range r.Memberships {
			n += int64(len(m.Field)+len(m.Value)) + sliceBytes(m.Docs)
		}
		return n
	case *format.Fragment:
		n := int64(unsafe.Sizeof(*r)) + int64(len(r.URL)+len(r.Title)+len(r.Text)) + sliceBytes(r.Spans) + sliceBytes(r.Anchors) + sliceBytes(r.Meta) + sliceBytes(r.Filters)
		for _, a := range r.Anchors {
			n += int64(len(a.ID) + len(a.Element) + len(a.Text))
		}
		for _, m := range r.Meta {
			n += int64(len(m.Key) + len(m.Value))
		}
		for _, f := range r.Filters {
			n += int64(len(f.Field)) + stringBytes(f.Values)
		}
		return n
	case *format.QueryStats:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Docs) + sliceBytes(r.WordCounts)
	case *format.QueryValues:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Docs) + stringBytes(r.URLs) + sliceBytes(r.WordCounts)
	case *format.FragmentRefs:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)) + sliceBytes(r.Docs) + stringBytes(r.Digests) + sliceBytes(r.StoredSizes) + sliceBytes(r.DecodedSizes)
	case *format.SortValues:
		return int64(unsafe.Sizeof(*r)) + int64(len(r.Profile)+len(r.Field)) + sliceBytes(r.Docs) + stringBytes(r.Values)
	default:
		return 1 << 62
	}
}
