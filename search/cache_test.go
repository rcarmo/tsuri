package search

import (
	"context"
	"errors"
	"gitea.local/rcarmo/tsuri/format"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func cacheObjects(t *testing.T, opt Options) (*Engine, *MapFetcher, []format.Descriptor) {
	t.Helper()
	f := &MapFetcher{Files: map[string][]byte{}}
	ds := []format.Descriptor{}
	for _, url := range []string{"/a", "/b", "/c"} {
		b, d, err := format.Encode(&format.Fragment{URL: url, Text: strings.Repeat("x", 64)})
		if err != nil {
			t.Fatal(err)
		}
		f.Files[d.Path()] = b
		ds = append(ds, d)
	}
	e := &Engine{fetcher: f, opt: opt}
	e.resetCache()
	return e, f, ds
}
func cacheLoad(t *testing.T, e *Engine, d format.Descriptor) format.Record {
	t.Helper()
	r, err := e.load(context.Background(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := e.CacheStats()
	if s.ResidentBytes+s.PendingBytes > s.LimitBytes || e.cacheBytes != s.ResidentBytes+s.PendingBytes {
		t.Fatalf("accounting: %+v internal %d", s, e.cacheBytes)
	}
	return r
}
func TestDecodedCacheLRUSharedBudget(t *testing.T) {
	e, f, ds := cacheObjects(t, Options{})
	e.begin()
	held := cacheLoad(t, e, ds[0])
	one := e.cacheBytes
	e.end(nil)
	e.opt.CacheBytes = 2 * one
	e.begin()
	cacheLoad(t, e, ds[1])
	e.end(nil)
	e.begin()
	cacheLoad(t, e, ds[0])
	e.end(nil) // a is most recently used
	e.begin()
	cacheLoad(t, e, ds[2])
	if e.Cached(ds[1].Digest) || !e.Cached(ds[0].Digest) || e.Cached(ds[2].Digest) {
		t.Fatal("wrong LRU or pending acceptance")
	}
	e.end(nil)
	if held.(*format.Fragment).URL != "/a" {
		t.Fatal("eviction changed live reference")
	}
	e.begin()
	cacheLoad(t, e, ds[1])
	e.end(nil)
	if f.Fetched(ds[1].Path()) != 2 {
		t.Fatal("evicted record was not fetched again")
	}
	e.begin()
	for i := 0; i < 20; i++ {
		cacheLoad(t, e, ds[i%3])
	}
	if len(e.pending)+len(e.cache) > 2 {
		t.Fatal("pending transaction exceeded shared budget")
	}
	e.end(errors.New("failed"))
	if e.CacheStats().PendingBytes != 0 {
		t.Fatal("failed transaction retained pending data")
	}
}
func TestDecodedCacheFailureAndDescriptor(t *testing.T) {
	e, f, ds := cacheObjects(t, Options{})
	e.begin()
	cacheLoad(t, e, ds[0])
	e.end(nil)
	e.begin()
	cacheLoad(t, e, ds[1])
	bad := ds[0]
	bad.DecodedSize++
	if _, err := e.load(context.Background(), bad, nil); CodeOf(err) != format.CodeDescriptor {
		t.Fatalf("descriptor: %v", err)
	}
	failure := errors.New("context failure")
	if _, err := e.load(context.Background(), ds[2], func(format.Record) error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	e.end(failure)
	if !e.Cached(ds[0].Digest) || e.Cached(ds[1].Digest) || e.Cached(ds[2].Digest) {
		t.Fatal("failed request poisoned accepted cache")
	}
	e.begin()
	cacheLoad(t, e, ds[1])
	cacheLoad(t, e, ds[2])
	e.end(nil)
	if f.Fetched(ds[1].Path()) != 2 || f.Fetched(ds[2].Path()) != 2 {
		t.Fatal("failed objects were reused")
	}
}
func TestDecodedCacheOversizedDisabledAndCancellation(t *testing.T) {
	for _, limit := range []int64{1, -1} {
		e, f, ds := cacheObjects(t, Options{CacheBytes: limit})
		for i := 0; i < 2; i++ {
			e.begin()
			cacheLoad(t, e, ds[0])
			e.end(nil)
		}
		if e.cacheBytes != 0 || len(e.cache) != 0 || f.Fetched(ds[0].Path()) != 2 {
			t.Fatal("oversized or disabled record retained")
		}
	}
	e, f, ds := cacheObjects(t, Options{})
	e.begin()
	cacheLoad(t, e, ds[0])
	e.end(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.begin()
	for _, d := range ds[:2] {
		if _, err := e.load(ctx, d, nil); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	e.end(context.Canceled)
	if !e.Cached(ds[0].Digest) || len(f.Requests) != 1 {
		t.Fatal("cancellation fetched or discarded accepted data")
	}
}
func TestDecodedCacheSmallQueryRemainsWarm(t *testing.T) {
	ctx := context.Background()
	f := &MapFetcher{Files: generation(t)}
	e, err := OpenWith(ctx, f, Options{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := e.Search(ctx, "salmon", "en")
	if err != nil || len(first) == 0 {
		t.Fatalf("query: %v", err)
	}
	f.Requests = nil
	second, err := e.Search(ctx, "salmon", "en")
	if err != nil || len(second) != len(first) || len(f.Requests) != 0 {
		t.Fatalf("warm requests %v error %v", f.Requests, err)
	}
	e.opt.CacheBytes = 800
	e.resetCache()
	if _, err := e.verify(ctx); err != nil {
		t.Fatal(err)
	}
	s := e.CacheStats()
	if s.ResidentBytes+s.PendingBytes > 800 || s.PendingObjects != 0 {
		t.Fatalf("verification retained corpus: %+v", s)
	}
}
func TestDecodedRecordAccounting(t *testing.T) {
	positions := make([]uint32, 1, 100)
	r := &format.PostingsLeaf{Terms: []format.TermPostings{{Docs: []format.DocPosting{{Runs: []format.Run{{Positions: positions}}}}}}}
	want := int64(unsafe.Sizeof(*r)) + sliceBytes(r.Terms) + sliceBytes(r.Terms[0].Docs) + sliceBytes(r.Terms[0].Docs[0].Runs) + 400
	if got := recordBytes(r); got != want {
		t.Fatalf("slice capacity: %d want %d", got, want)
	}
	records := []format.Record{&format.Directory{}, &format.PostingsLeaf{}, &format.DocValues{}, &format.FilterLeaf{}, &format.Fragment{}, &format.QueryValues{}, &format.FragmentRefs{}, &format.SortValues{}}
	for _, r := range records {
		if n := recordBytes(r); n <= 0 || n >= 1<<62 {
			t.Fatalf("missing accounting for %T", r)
		}
	}
}

func TestDecodedCacheEvictionRevalidatesDigest(t *testing.T) {
	e, f, ds := cacheObjects(t, Options{})
	e.begin()
	cacheLoad(t, e, ds[0])
	limit := e.cacheBytes
	e.end(nil)
	e.opt.CacheBytes = limit
	e.begin()
	cacheLoad(t, e, ds[1])
	e.end(nil)
	if e.Cached(ds[0].Digest) {
		t.Fatal("expected eviction")
	}
	f.Files[ds[0].Path()][0] ^= 1
	e.begin()
	_, err := e.load(context.Background(), ds[0], nil)
	e.end(err)
	if CodeOf(err) != format.CodeDigest || e.Cached(ds[0].Digest) || !e.Cached(ds[1].Digest) {
		t.Fatalf("reload validation: %v", err)
	}
}
func TestDecodedCacheSnapshotKeepsBudget(t *testing.T) {
	ctx := context.Background()
	f, head := twoGenerations(t)
	now := time.Unix(0, 0)
	e, err := OpenWith(ctx, f, Options{CacheBytes: 2000, SnapshotLifetime: time.Second, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	e.begin()
	cacheLoad(t, e, e.manifest.Languages[0].Postings)
	e.end(nil)
	old := e.manifest.Languages[0].Postings.Digest
	f.Files["head.json"] = head
	now = now.Add(time.Second)
	if err := e.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	s := e.CacheStats()
	if s.LimitBytes != 2000 || s.ResidentObjects != 0 || s.PendingObjects != 0 || e.Cached(old) {
		t.Fatalf("snapshot reset: %+v", s)
	}
}
