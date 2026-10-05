package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// A-SC026-016: success must not allocate an error-path string. This covers the
// lookup boundary alone; validation callbacks may have their own allocations.
type lookupCountContext struct {
	context.Context
	polls int
}

func (c *lookupCountContext) Err() error { c.polls++; return c.Context.Err() }

func warmLookup(tb testing.TB) (*Engine, format.Descriptor, format.Record) {
	tb.Helper()
	files, lang, _ := prefixFixture(tb)
	e := prefixMatcher(files, lang).e
	e.opt.CacheBytes = DefaultCacheBytes
	rec, err := e.load(context.Background(), lang.Postings, nil)
	if err != nil {
		tb.Fatal(err)
	}
	e.end(nil)
	e.begin()
	if _, slot, err := e.lookupRecord(context.Background(), lang.Postings, nil); err != nil || slot != nil {
		tb.Fatalf("warm lookup: slot=%v err=%v", slot, err)
	}
	tb.Cleanup(func() { e.end(nil) })
	return e, lang.Postings, rec
}

func TestCachedLookupAllocations(t *testing.T) {
	e, d, expected := warmLookup(t)
	ctx := &lookupCountContext{Context: context.Background()}
	checks := 0
	check := func(r format.Record) error {
		checks++
		if r != expected {
			t.Fatal("cached record identity changed")
		}
		return nil
	}
	run := func() {
		polls, before := ctx.polls, checks
		r, slot, err := e.lookupRecord(ctx, d, check)
		if err != nil || slot != nil || r != expected {
			t.Fatalf("cached lookup: slot=%v err=%v", slot, err)
		}
		if ctx.polls-polls != 2 || checks-before != 1 {
			t.Fatalf("checkpoint count polls=%d checks=%d", ctx.polls-polls, checks-before)
		}
	}
	for repeat := 0; repeat < 3; repeat++ {
		if n := testing.AllocsPerRun(25, run); n != 0 {
			t.Errorf("A-SC026-016 cached lookup allocates %.0f objects; want 0", n)
		}
	}
	if n := len(e.fetcher.(*MapFetcher).Requests); n != 1 {
		t.Fatalf("cached lookup fetched: %d requests", n)
	}
}

func BenchmarkCachedLookup(b *testing.B) {
	e, d, expected := warmLookup(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, slot, err := e.lookupRecord(ctx, d, nil)
		if err != nil || slot != nil || r != expected {
			b.Fatal("cached lookup changed")
		}
	}
}
