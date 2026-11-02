package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

func objectFixture(t *testing.T) (*Engine, *metadataFixture, []format.Descriptor) {
	t.Helper()
	f, _, _ := fixture(t)
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	var ds []format.Descriptor
	for i := range 3 {
		raw, d, err := format.Encode(format.Fragment{DocID: uint32(i), URL: fmt.Sprintf("/%d", i), Title: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		ds = append(ds, d)
		f.files[d.Path()] = raw
	}
	f.requests = nil
	return e, f, ds
}
func loadObject(t *testing.T, q *objectRequest, d format.Descriptor) format.Record {
	t.Helper()
	r, err := q.recordCursor(d, format.Context{}, nil).run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func objectNeed(t *testing.T, c *recordCursor) Need {
	t.Helper()
	s, err := c.Next(context.Background())
	if err != nil || s.Need == nil || s.Done {
		t.Fatalf("step=%v err=%v", s, err)
	}
	return *s.Need
}
func bounded(t *testing.T, e *Engine) {
	t.Helper()
	s := e.CacheStats()
	if s.ResidentBytes < 0 || s.PendingBytes < 0 || s.ResidentBytes+s.PendingBytes > s.LimitBytes {
		t.Fatalf("bad cache accounting: %+v", s)
	}
}

func TestObjectAdmission(t *testing.T) {
	ctx := context.Background()
	for _, budget := range []int64{-1, 1, 2048, 0} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			e, f, ds := objectFixture(t)
			e.options.CacheBytes = budget
			q := e.beginRequest()
			for _, d := range ds {
				c := q.recordCursor(d, format.Context{}, nil)
				n := objectNeed(t, c)
				if n.Path != d.Path() || n.Limit != int64(d.StoredSize) {
					t.Fatal("unbounded object need", n)
				}
				again := objectNeed(t, c)
				if again != n {
					t.Fatal("need changed before supply")
				}
				if err := c.Supply(ctx, n, f.files[n.Path], nil); err != nil {
					t.Fatal(err)
				}
				s, err := c.Next(ctx)
				if err != nil || !s.Done || s.Record == nil {
					t.Fatalf("step=%v err=%v", s, err)
				}
				if e.CacheStats().ResidentObjects != 0 {
					t.Fatal("pending object admitted early")
				}
				bounded(t, e)
			}
			pending := e.CacheStats().PendingObjects
			if budget <= 0 && budget != -1 && pending != 3 {
				t.Fatalf("default cache lost objects: %d", pending)
			}
			if err := q.finish(ctx); err != nil {
				t.Fatal(err)
			}
			stats := e.CacheStats()
			if stats.PendingObjects != 0 || stats.ResidentObjects != pending {
				t.Fatalf("admission: %+v", stats)
			}
			bounded(t, e)
			f.requests = nil
			q = e.beginRequest()
			loadObject(t, q, ds[2])
			if err := q.finish(ctx); err != nil {
				t.Fatal(err)
			}
			if stats.ResidentObjects > 0 && len(f.requests) != 0 {
				t.Fatal("resident record fetched again")
			}
			if stats.ResidentObjects == 0 && len(f.requests) != 1 {
				t.Fatal("uncached record did not fetch")
			}
		})
	}
}

func TestObjectFailureAtomicity(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"digest", "size", "conflict", "context", "parent", "cancel", "replacement", "foreign", "duplicate", "wrong-need", "unfinished"} {
		t.Run(mode, func(t *testing.T) {
			e, f, ds := objectFixture(t)
			q := e.beginRequest()
			loadObject(t, q, ds[0])
			c := q.recordCursor(ds[1], format.Context{}, nil)
			n := objectNeed(t, c)
			var err error
			want := CodeInconsistent
			switch mode {
			case "digest":
				raw := append([]byte(nil), f.files[n.Path]...)
				raw[0] ^= 1
				err = c.Supply(ctx, n, raw, nil)
				want = format.CodeDigest
			case "size":
				err = c.Supply(ctx, n, append(f.files[n.Path], 0), nil)
				want = format.CodeSize
			case "conflict":
				d := ds[0]
				d.DecodedSize++
				c = q.recordCursor(d, format.Context{}, nil)
				_, err = c.Next(ctx)
				want = format.CodeDescriptor
			case "context":
				q.abort()
				raw, d, e2 := format.Encode(format.StatsLeaf{Profile: "en", Rows: []format.StatRow{{DocDelta: 1, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}}})
				if e2 != nil {
					t.Fatal(e2)
				}
				f.files[d.Path()] = raw
				q = e.beginRequest()
				loadObject(t, q, ds[0])
				_, err = q.recordCursor(d, format.Context{Profile: "pt"}, nil).run(ctx)
				want = format.CodeAnalyser
			case "parent":
				q.abort()
				q = e.beginRequest()
				loadObject(t, q, ds[0])
				_, err = q.recordCursor(ds[1], format.Context{}, func(format.Record) error {
					return &format.Error{Code: format.CodeInvalid, Message: "wrong parent range"}
				}).run(ctx)
				want = format.CodeInvalid
			case "cancel":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				err = c.Supply(cancelled, n, f.files[n.Path], nil)
			case "replacement":
				newer := e.beginRequest()
				_, err = c.Next(ctx)
				if !newer.live || e.request != newer {
					t.Fatal("old failure destroyed newer request")
				}
				newer.abort()
			case "foreign":
				other := q.recordCursor(ds[1], format.Context{}, nil)
				foreign := objectNeed(t, other)
				err = c.Supply(ctx, foreign, f.files[n.Path], nil)
			case "duplicate":
				if err = c.Supply(ctx, n, f.files[n.Path], nil); err != nil {
					t.Fatal(err)
				}
				err = c.Supply(ctx, n, f.files[n.Path], nil)
			case "wrong-need":
				n.Limit++
				err = c.Supply(ctx, n, f.files[ds[1].Path()], nil)
			case "unfinished":
				err = q.finish(ctx)
			}
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel=%v", err)
				}
			} else if CodeOf(err) != want {
				t.Fatalf("err=%v want=%s", err, want)
			}
			if s := e.CacheStats(); s.PendingObjects != 0 || s.ResidentObjects != 0 {
				t.Fatalf("failed request retained objects: %+v", s)
			}
		})
	}
}

func TestObjectRefreshIdentity(t *testing.T) {
	ctx := context.Background()
	e, f, ds := objectFixture(t)
	now := time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC)
	e.options.Now = func() time.Time { return now }
	e.options.SnapshotLifetime = time.Minute
	e.opened = now
	q := e.beginRequest()
	loadObject(t, q, ds[0])
	if err := q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	q = e.beginRequest()
	c := q.recordCursor(ds[1], format.Context{}, nil)
	n := objectNeed(t, c)
	before := e.CacheStats()
	now = now.Add(time.Minute)
	if err := e.Refresh(ctx); err != nil || e.request != q || !q.live || !reflect.DeepEqual(e.CacheStats(), before) {
		t.Fatalf("unchanged refresh destroyed request: %v", err)
	}
	if err := c.Supply(ctx, n, f.files[n.Path], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Next(ctx); err != nil {
		t.Fatal(err)
	}
	before = e.CacheStats()
	now = now.Add(time.Minute)
	head := f.files["head.json"]
	f.files["head.json"] = []byte("bad")
	if err := e.Refresh(ctx); err == nil || e.request != q || !q.live || !reflect.DeepEqual(e.CacheStats(), before) {
		t.Fatalf("failed refresh destroyed request: %v", err)
	}
	f.files["head.json"] = head
	_, _, h2 := fixture(t)
	setHead(t, f, h2)
	now = now.Add(time.Minute)
	if err := e.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if q.live || e.request != nil || len(q.seen) != 0 || e.CacheStats().PendingObjects != 0 || e.CacheStats().ResidentObjects != 0 {
		t.Fatal("changed snapshot retained request or cache")
	}
	if err := q.finish(ctx); CodeOf(err) != CodeInconsistent {
		t.Fatalf("stale finish=%v", err)
	}
}

func TestObjectCacheContextAndLRU(t *testing.T) {
	ctx := context.Background()
	e, f, ds := objectFixture(t)
	raw, d, err := format.Encode(format.StatsLeaf{Profile: "en", Rows: []format.StatRow{{DocDelta: 1, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}}})
	if err != nil {
		t.Fatal(err)
	}
	f.files[d.Path()] = raw
	q := e.beginRequest()
	_, err = q.recordCursor(d, format.Context{Profile: "en"}, nil).run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	f.requests = nil
	q = e.beginRequest()
	_, err = q.recordCursor(d, format.Context{Profile: "pt"}, nil).run(ctx)
	if CodeOf(err) != format.CodeAnalyser || len(f.requests) != 0 || e.CacheStats().ResidentObjects != 1 {
		t.Fatalf("resident context check=%v requests=%v stats=%+v", err, f.requests, e.CacheStats())
	}
	// The budget is determined from one accounted fragment, not its wire size.
	e, f, ds = objectFixture(t)
	q = e.beginRequest()
	loadObject(t, q, ds[0])
	cost := e.CacheStats().PendingBytes
	if cost <= int64(ds[0].DecodedSize) {
		t.Fatal("decoded object overhead not counted")
	}
	q.abort()
	e.options.CacheBytes = cost * 2
	q = e.beginRequest()
	loadObject(t, q, ds[0])
	loadObject(t, q, ds[1])
	loadObject(t, q, ds[0])
	loadObject(t, q, ds[2])
	bounded(t, e)
	if len(q.seen) != 3 {
		t.Fatal("eviction erased descriptor history")
	}
	bad := ds[1]
	bad.StoredSize++
	_, err = q.recordCursor(bad, format.Context{}, nil).run(ctx)
	if CodeOf(err) != format.CodeDescriptor || e.CacheStats().PendingObjects != 0 {
		t.Fatalf("evicted descriptor conflict=%v", err)
	}
	q = e.beginRequest()
	loadObject(t, q, ds[0])
	loadObject(t, q, ds[1])
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	q = e.beginRequest()
	loadObject(t, q, ds[0])
	loadObject(t, q, ds[2])
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	if e.cache[ds[1].Digest] != nil || e.cache[ds[0].Digest] == nil || e.cache[ds[2].Digest] == nil {
		t.Fatal("LRU evicted a recently used record")
	}
}

func TestObjectCallbacks(t *testing.T) {
	ctx := context.Background()
	e, f, ds := objectFixture(t)
	q := e.beginRequest()
	c := q.recordCursor(ds[0], format.Context{}, nil)
	f.callback = func(string) {
		f.callback = nil
		newer := e.beginRequest()
		loadObject(t, newer, ds[1])
		if err := newer.finish(ctx); err != nil {
			t.Fatal(err)
		}
	}
	r, err := c.run(ctx)
	if r != nil || CodeOf(err) != CodeInconsistent || e.CacheStats().ResidentObjects != 1 {
		t.Fatalf("reentrant fetch=%v stats=%+v", err, e.CacheStats())
	}
	q = e.beginRequest()
	c = q.recordCursor(ds[0], format.Context{}, func(format.Record) error {
		newer := e.beginRequest()
		loadObject(t, newer, ds[2])
		return newer.finish(ctx)
	})
	r, err = c.run(ctx)
	if r != nil || CodeOf(err) != CodeInconsistent || e.CacheStats().PendingObjects != 0 {
		t.Fatalf("reentrant validator=%v stats=%+v", err, e.CacheStats())
	}
	q = e.beginRequest()
	c = q.recordCursor(ds[0], format.Context{}, func(format.Record) error {
		newer := e.beginRequest()
		loadObject(t, newer, ds[2])
		if err := newer.finish(ctx); err != nil {
			t.Fatal(err)
		}
		return &format.Error{Code: format.CodeInvalid, Message: "old validator failed after replacement"}
	})
	r, err = c.run(ctx)
	if r != nil || CodeOf(err) != CodeInconsistent || e.CacheStats().PendingObjects != 0 {
		t.Fatalf("reentrant failing validator=%v stats=%+v", err, e.CacheStats())
	}
}

func TestObjectScenarios(t *testing.T) {
	ran := false
	suite := godog.TestSuite{Name: "objects", Options: &godog.Options{Format: "progress", Paths: []string{"specs/objects.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a public generation and several immutable records$`, func() { ran = false })
		for _, tc := range []struct {
			pattern, name string
			test          func(*testing.T)
		}{
			{`^staged object requests complete under several cache budgets$`, "admission", TestObjectAdmission},
			{`^bad bytes conflicting descriptors or context checks fail$`, "failure", TestObjectFailureAtomicity},
			{`^refresh observes unchanged changed or invalid metadata$`, "refresh", TestObjectRefreshIdentity},
		} {
			s.Step(tc.pattern, func() error {
				ran = t.Run(tc.name, tc.test)
				if !ran {
					return fmt.Errorf("%s failed", tc.name)
				}
				return nil
			})
		}
		check := func() error {
			if !ran {
				return errors.New("object assertions not executed")
			}
			return nil
		}
		for _, p := range []string{`^pending and resident accounting never exceeds the budget$`, `^retained records are reused only after successful request completion$`, `^no newly loaded object survives the failed request$`, `^cancelled replaced and foreign supplies cannot complete it$`, `^unchanged and failed refresh preserve object request identity$`, `^changed metadata discards pending resident and descriptor state$`} {
			s.Step(p, check)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("object scenarios failed")
	}
}
