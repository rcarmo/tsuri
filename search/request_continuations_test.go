package search

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

type lookupPollContext struct {
	context.Context
	polls     int
	cancelled bool
}

func (c *lookupPollContext) Err() error {
	c.polls++
	if c.cancelled {
		return context.Canceled
	}
	return nil
}

func TestObjectCachedLookupAllocations(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	e, f, ds := objectFixture(t)
	q := e.beginRequest()
	loadObject(t, q, ds[0])
	if err := q.finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := e.cache[ds[0].Digest].record
	q = e.beginRequest()
	checks := 0
	c := q.recordCursor(ds[0], format.Context{}, func(format.Record) error { checks++; return nil })
	ctx := &lookupPollContext{Context: context.Background()}
	// Populate descriptor history before measuring the successful lookup boundary.
	if step, err := c.Next(ctx); err != nil || !step.Done || step.Record != want {
		t.Fatalf("warm lookup=%+v %v", step, err)
	}
	ctx.polls, checks = 0, 0
	calls := 0
	bad := false
	for range 3 {
		allocations := testing.AllocsPerRun(25, func() {
			c.done, c.record = false, nil
			step, err := c.Next(ctx)
			calls++
			if err != nil || !step.Done || step.Need != nil || step.Record != want {
				bad = true
			}
		})
		if allocations != 0 {
			t.Fatalf("A-SC026-016: cached lookup allocated %.2f times", allocations)
		}
	}
	if bad || ctx.polls != 2*calls || checks != calls || len(f.requests) != 1 {
		t.Fatalf("A-SC026-016: bad=%v polls=%d checks=%d calls=%d fetches=%d", bad, ctx.polls, checks, calls, len(f.requests))
	}
	c.done, c.record, ctx.cancelled = false, nil, true
	if step, err := c.Next(ctx); !errors.Is(err, context.Canceled) || step.Record != nil || q.live || e.CacheStats().PendingObjects != 0 || e.CacheStats().ResidentObjects != 1 {
		t.Fatalf("A-SC026-016: cached cancellation step=%+v err=%v cache=%+v", step, err, e.CacheStats())
	}
}

func TestObjectRequestTeardown(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	f := reviewedMatchFixture(t)
	q := f.e.beginRequest()
	matcher, err := matcherFor(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	step, err := matcher.Next(ctx)
	if err != nil || step.Need == nil || q.cursor == nil || len(q.routes) == 0 || len(q.matchers) != 1 {
		t.Fatalf("no retained request work: %+v %v", step, err)
	}
	route := matcher.terms
	record := q.cursor
	if route == nil || len(route.stack) == 0 || len(q.seen) == 0 {
		t.Fatal("no route stack or descriptor history")
	}
	if err := matcher.Supply(ctx, *step.Need, f.f.files[step.Need.Path], nil); err != nil {
		t.Fatal(err)
	}
	oldToken := f.e.nextToken
	next := f.e.beginRequest()
	if q.live || q.seen != nil || q.cursor != nil || q.routes != nil || q.matchers != nil || f.e.request != next || !next.live || f.e.CacheStats().PendingObjects != 0 {
		t.Fatal("A-SC026-012: replaced request retained ownership")
	}
	if record.record != nil || record.check != nil || record.waiting || !route.done || route.stack != nil || route.loading != nil || !matcher.done || matcher.terms != nil || matcher.postings != nil || matcher.leaf != nil || matcher.current != nil || matcher.units != nil || matcher.jobs != nil || matcher.pages != nil || matcher.need != nil {
		t.Fatal("A-SC026-012: replaced request retained borrowed records or matching buffers")
	}
	if err := matcher.Supply(ctx, *step.Need, nil, errors.New("late old failure")); CodeOf(err) != CodeInconsistent || f.e.request != next || !next.live {
		t.Fatalf("A-SC026-012: stale failure damaged successor: %v", err)
	}
	nextMatcher, err := matcherFor(ctx, next, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	nextStep, err := nextMatcher.Next(ctx)
	if err != nil || nextStep.Need == nil || nextStep.Need.Token <= oldToken {
		t.Fatalf("A-SC026-012: successor did not make progress: %+v %v", nextStep, err)
	}
	next.abort()
}

func TestSnapshotRefreshCheckpoints(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	e, f, ds := objectFixture(t)
	now := time.Date(2026, 11, 4, 17, 0, 0, 0, time.UTC)
	e.opened = now
	e.options.Now = func() time.Time { return now }
	e.options.SnapshotLifetime = time.Minute
	q := e.beginRequest()
	loadObject(t, q, ds[0])
	if err := q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	q = e.beginRequest()
	loadObject(t, q, ds[1])
	c := q.recordCursor(ds[2], format.Context{}, nil)
	need := objectNeed(t, c)
	head, manifest, opened := e.head, e.manifest, e.opened
	seen, cached := maps.Clone(q.seen), maps.Clone(e.cache)
	stats, oldest, newest := e.CacheStats(), e.oldest, e.newest
	if stats.ResidentObjects != 1 || stats.PendingObjects != 1 || len(seen) != 2 {
		t.Fatalf("non-vacuous checkpoint missing: %+v seen=%d", stats, len(seen))
	}
	preserved := func() {
		t.Helper()
		if !reflect.DeepEqual(e.head, head) || e.manifest != manifest || e.opened != opened || e.request != q || !q.live || q.cursor != c || !c.waiting || c.need != need || !maps.Equal(q.seen, seen) || !maps.Equal(e.cache, cached) || e.CacheStats() != stats || e.oldest != oldest || e.newest != newest || e.active != nil {
			t.Fatal("A-SC010-005: refresh changed committed metadata or request/cache identity")
		}
	}
	_, _, changed := fixture(t)
	setHead(t, f, changed)
	f.requests = nil
	now = opened.Add(time.Minute - time.Nanosecond)
	if err := e.Refresh(ctx); err != nil || len(f.requests) != 0 {
		t.Fatalf("A-SC010-005: early refresh=%v requests=%v", err, f.requests)
	}
	preserved()
	now = opened.Add(time.Minute)
	raw := f.files[changed.Manifest.Path]
	corrupt := append([]byte(nil), raw...)
	corrupt[0] ^= 1
	f.files[changed.Manifest.Path] = corrupt
	if err := e.Refresh(ctx); CodeOf(err) != format.CodeDigest {
		t.Fatalf("A-SC010-005: corrupt refresh=%v", err)
	}
	wantRequests := []Need{{Path: "head.json", Limit: format.MaxHeadSize}, {Path: changed.Manifest.Path, Limit: format.MaxManifestStoredSize}}
	if !reflect.DeepEqual(f.requests, wantRequests) {
		t.Fatalf("A-SC010-005: refresh requests=%v want=%v", f.requests, wantRequests)
	}
	preserved()
	failedToken := e.nextToken
	if failedToken <= need.Token {
		t.Fatal("A-SC010-005: refresh did not advance supply tokens")
	}
	f.files[changed.Manifest.Path] = raw
	f.requests = nil
	sampled := now
	f.callback = func(string) { now = now.Add(time.Second) }
	if err := e.Refresh(ctx); err != nil || e.Generation() != changed.Manifest.Digest || e.manifest == manifest || e.opened != sampled || !reflect.DeepEqual(f.requests, wantRequests) {
		t.Fatalf("A-SC010-005: changed retry=%v generation=%s requests=%v", err, e.Generation(), f.requests)
	}
	f.callback = nil
	if q.live || q.seen != nil || q.cursor != nil || e.request != nil || e.active != nil || e.cache != nil || e.oldest != nil || e.newest != nil || e.cacheBytes != 0 || e.nextToken <= failedToken {
		t.Fatal("A-SC010-005: changed refresh retained object state or reset tokens")
	}
	if err := c.Supply(ctx, need, f.files[need.Path], nil); CodeOf(err) != CodeInconsistent {
		t.Fatalf("A-SC010-005: stale supply=%v", err)
	}
	fresh := e.beginRequest()
	beforeFresh := e.nextToken
	freshNeed := objectNeed(t, fresh.recordCursor(ds[2], format.Context{}, nil))
	if freshNeed.Token <= beforeFresh || freshNeed.Token <= failedToken || freshNeed.Token <= need.Token {
		t.Fatal("A-SC010-005: successor reused a supply token")
	}
	fresh.abort()
}

func TestDataFailurePreservesQueryAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	f := reviewedQueryFixture(t)
	ref := dataReference(t, f)
	committed := maps.Clone(f.e.cache)
	if len(committed) == 0 || f.e.CacheStats().PendingObjects != 0 {
		t.Fatal("query did not admit its term objects")
	}
	c := f.e.BeginData(ref)
	var need Need
	for {
		step, err := c.Next(ctx)
		if err != nil || step.Done || step.Need == nil {
			t.Fatalf("no fragment suspension: %+v %v", step, err)
		}
		need = *step.Need
		if c.record != nil {
			break
		}
		if err = c.Supply(ctx, need, f.f.files[need.Path], nil); err != nil {
			t.Fatal(err)
		}
	}
	if f.e.CacheStats().PendingObjects != 1 {
		t.Fatalf("expected 1 pending PageLeaf before fragment, got %d", f.e.CacheStats().PendingObjects)
	}
	if err := c.Supply(ctx, need, nil, errors.New("missing fragment")); CodeOf(err) != CodeFetch {
		t.Fatalf("A-SC026-014: fragment failure=%v", err)
	}
	step, err := c.Next(ctx)
	if err == nil || step.Fragment != nil || step.Result.URL != "" || f.e.CacheStats().PendingObjects != 0 || !maps.Equal(f.e.cache, committed) {
		t.Fatalf("A-SC026-014: partial data or lost query admission: %+v %v", step, err)
	}
	f.f.requests = nil
	result, fragment, err := f.e.Data(ctx, ref)
	if err != nil || fragment == nil || result.DocID != ref.DocID || !reflect.DeepEqual(result.Reference(), ref) || f.e.CacheStats().PendingObjects != 0 {
		t.Fatalf("A-SC026-014: repaired data=%+v %v", result, err)
	}
	if len(f.f.requests) != 2 || f.f.requests[1].Path != need.Path {
		t.Fatalf("A-SC026-014: failed dependencies were not refetched: %v", f.f.requests)
	}
	for d, cached := range committed {
		if f.e.cache[d] != cached {
			t.Fatal("A-SC026-014: data retry discarded committed query objects")
		}
	}
}

func TestDataRefreshCheckpoints(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	f := reviewedQueryFixture(t)
	ref := dataReference(t, f)
	committed := maps.Clone(f.e.cache)
	generation, manifest, opened := f.e.Generation(), f.e.manifest, f.e.opened
	f.e.options.SnapshotLifetime = time.Minute
	f.now = opened.Add(time.Minute)
	head := append([]byte(nil), f.f.files["head.json"]...)
	f.f.files["head.json"] = []byte("bad head")
	f.f.requests = nil
	result, fragment, err := f.e.Data(ctx, ref)
	if err == nil || fragment != nil || result.URL != "" || f.e.Generation() != generation || f.e.manifest != manifest || f.e.opened != opened || !maps.Equal(f.e.cache, committed) || f.e.CacheStats().PendingObjects != 0 || len(f.f.requests) != 1 || f.f.requests[0].Path != "head.json" {
		t.Fatalf("A-SC026-014: failed data refresh changed committed query state: %v", err)
	}
	f.f.files["head.json"] = head
	f.f.requests = nil
	result, fragment, err = f.e.Data(ctx, ref)
	if err != nil || fragment == nil || result.DocID != ref.DocID || f.e.Generation() != generation || f.e.opened != f.now || len(f.f.requests) != 3 || f.f.requests[0].Path != "head.json" {
		t.Fatalf("A-SC026-014: same-head repair failed: %+v %v %v", result, err, f.f.requests)
	}
	m := f.generation.Manifest
	m.Revision++
	raw, d, err := format.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	f.f.files[d.Path()] = raw
	setHead(t, f.f, format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	f.now = f.now.Add(time.Minute)
	f.f.requests = nil
	result, fragment, err = f.e.Data(ctx, ref)
	want := []Need{{Path: "head.json", Limit: format.MaxHeadSize}, {Path: d.Path(), Limit: format.MaxManifestStoredSize}}
	if CodeOf(err) != CodeInconsistent || fragment != nil || result.URL != "" || f.e.Generation() != d.Digest || f.e.CacheStats().ResidentObjects != 0 || f.e.CacheStats().PendingObjects != 0 || !reflect.DeepEqual(f.f.requests, want) {
		t.Fatalf("A-SC026-014: changed-head stale data=%+v err=%v requests=%v", result, err, f.f.requests)
	}
}
