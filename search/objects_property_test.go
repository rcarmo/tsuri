package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func assertCacheState(t *testing.T, e *Engine) {
	t.Helper()
	bounded(t, e)
	var bytes int64
	seen := map[*cached]bool{}
	var previous *cached
	for v := e.oldest; v != nil; v = v.newer {
		if seen[v] || v.older != previous || e.cache[v.desc.Digest] != v {
			t.Fatal("broken cache links or digest ownership")
		}
		if v.owner != nil && (v.owner != e.request || !v.owner.live) {
			t.Fatal("abandoned pending object retained")
		}
		seen[v] = true
		bytes += v.bytes
		previous = v
	}
	if previous != e.newest || len(seen) != len(e.cache) || bytes != e.cacheBytes {
		t.Fatalf("cache accounting disagrees with LRU: nodes=%d map=%d bytes=%d stored=%d", len(seen), len(e.cache), bytes, e.cacheBytes)
	}
}

func FuzzObjectRequests(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{0, 0, 1, 0, 2, 4, 5, 6, 7}, int64(1500))
	f.Add([]byte{0, 0, 0, 2, 0, 2}, int64(-1))
	f.Fuzz(func(t *testing.T, actions []byte, budget int64) {
		if len(actions) > 64 {
			return
		}
		if budget > 4096 {
			budget = 4096
		}
		if budget < 0 {
			budget = -1
		}
		e, files, ds := objectFixture(t)
		e.options.CacheBytes = budget
		ctx := context.Background()
		for _, action := range actions {
			q := e.request
			if q == nil {
				q = e.beginRequest()
			}
			d := ds[int(action)%len(ds)]
			switch action % 8 {
			case 0:
				loadObject(t, q, d)
			case 1:
				q.abort()
			case 2:
				if err := q.finish(ctx); err != nil {
					t.Fatal(err)
				}
			case 3:
				c := q.recordCursor(d, format.Context{}, nil)
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				if _, err := c.Next(cancelled); err == nil {
					t.Fatal("cancelled load succeeded")
				}
			case 4:
				// Use an uncached descriptor so the bad supply must be validated.
				q.abort()
				e.resetObjects()
				q = e.beginRequest()
				c := q.recordCursor(d, format.Context{}, nil)
				n := objectNeed(t, c)
				raw := append([]byte(nil), files.files[d.Path()]...)
				raw[0] ^= 1
				if err := c.Supply(ctx, n, raw, nil); CodeOf(err) != format.CodeDigest {
					t.Fatalf("corrupt supply=%v", err)
				}
			case 5:
				q.abort()
				e.resetObjects()
				q = e.beginRequest()
				c := q.recordCursor(d, format.Context{}, nil)
				n := objectNeed(t, c)
				newer := e.beginRequest()
				if err := c.Supply(ctx, n, files.files[d.Path()], nil); CodeOf(err) != CodeInconsistent || !newer.live {
					t.Fatalf("stale supply=%v", err)
				}
			case 6:
				q.abort()
				e.resetObjects()
				q = e.beginRequest()
				c := q.recordCursor(d, format.Context{}, nil)
				n := objectNeed(t, c)
				if err := c.Supply(ctx, n, files.files[d.Path()], nil); err != nil {
					t.Fatal(err)
				}
				if err := q.finish(ctx); CodeOf(err) != CodeInconsistent {
					t.Fatalf("unfinished work admitted: %v", err)
				}
			case 7:
				q.abort()
				e.resetObjects()
				q = e.beginRequest()
				c := q.recordCursor(d, format.Context{}, nil)
				n := objectNeed(t, c)
				if err := c.Supply(ctx, n, files.files[d.Path()], nil); err != nil {
					t.Fatal(err)
				}
				if err := c.Supply(ctx, n, files.files[d.Path()], nil); CodeOf(err) != CodeInconsistent {
					t.Fatalf("duplicate supply=%v", err)
				}
			}
			assertCacheState(t, e)
		}
		if e.request != nil {
			e.request.abort()
		}
		assertCacheState(t, e)
	})
}
