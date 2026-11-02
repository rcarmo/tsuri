package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
	"github.com/cucumber/godog"
)

type routeFixture struct {
	e       *Engine
	f       *metadataFixture
	c       tree.Collection
	root    format.Root
	keys    []string
	records map[format.Digest]format.Record
}

func routedFixture(t testing.TB) *routeFixture {
	t.Helper()
	f, _, _ := fixture(t)
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	var keys []string
	for _, prefix := range []string{"alpha", "βήτα", "魚", "\U0010ffff"} {
		for i := range 400 {
			keys = append(keys, fmt.Sprintf("%s%04d-", prefix, i)+strings.Repeat("x", 64))
		}
	}
	sort.Strings(keys)
	var items []tree.Item
	for i, key := range keys {
		item, err := c.Item(format.Term{Key: key, DF: 1, Body: format.PostingBody{Postings: []format.Posting{{DocDelta: uint32(i), WordCount: 1, Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	b, err := tree.Build(context.Background(), c, items)
	if err != nil {
		t.Fatal(err)
	}
	if b.Root.Level < 2 {
		t.Fatal("fixture has no internal node")
	}
	records := map[format.Digest]format.Record{}
	for _, o := range b.Objects {
		f.files[o.Descriptor.Path()] = o.Stored
		r, err := format.DecodeRecord(o.Stored, o.Descriptor, c.Context)
		if err != nil {
			t.Fatal(err)
		}
		records[o.Descriptor.Digest] = r
	}
	f.requests = nil
	return &routeFixture{e: e, f: f, c: c, root: b.Root, keys: keys, records: records}
}
func textKey(s string) *format.Key { k := format.TextKey(s); return &k }
func oracleIntersects(e format.Entry, s routeSpan) bool {
	if s.Low != nil && format.Compare(e.High, *s.Low) < 0 {
		return false
	}
	if s.High != nil && format.Compare(e.Low, *s.High) > 0 {
		return false
	}
	if s.Prefix == "" {
		return true
	}
	// Independent byte interval oracle; this comparison sentinel is never a wire key.
	upper := []byte(s.Prefix)
	for i := len(upper) - 1; i >= 0; i-- {
		if upper[i] != 255 {
			upper[i]++
			upper = upper[:i+1]
			return e.High.Text >= s.Prefix && e.Low.Text < string(upper)
		}
	}
	return e.High.Text >= s.Prefix
}
func oraclePaths(f *routeFixture, s routeSpan) (paths, leaves []string) {
	var walk func([]format.Entry)
	walk = func(entries []format.Entry) {
		for _, entry := range entries {
			if !oracleIntersects(entry, s) {
				continue
			}
			paths = append(paths, entry.Child.Path())
			if n, ok := f.records[entry.Child.Digest].(*format.Node); ok {
				walk(n.Entries)
			} else {
				leaves = append(leaves, entry.Child.Path())
			}
		}
	}
	walk(f.root.Entries)
	return
}
func spanHas(key string, s routeSpan) bool {
	return (s.Low == nil || key >= s.Low.Text) && (s.High == nil || key <= s.High.Text) && (s.Prefix == "" || strings.HasPrefix(key, s.Prefix))
}
func readRoute(t *testing.T, c *routeCursor, staged bool) (keys, leaves []string) {
	t.Helper()
	ctx := context.Background()
	for {
		var s routeStep
		var err error
		if staged {
			s, err = c.Next(ctx)
		} else {
			s, err = c.runNext(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		if s.Need != nil {
			n := *s.Need
			again, err := c.Next(ctx)
			if err != nil || again.Need == nil || *again.Need != n {
				t.Fatalf("route need changed: %v", err)
			}
			raw, fetchErr := c.q.e.fetcher.Fetch(ctx, n.Path, n.Limit)
			if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if s.Done {
			return
		}
		leaf, ok := s.Leaf.(*format.TermLeaf)
		if !ok {
			t.Fatalf("not a term leaf: %T", s.Leaf)
		}
		leaves = append(leaves, s.Descriptor.Path())
		for _, term := range leaf.Terms {
			if spanHas(term.Key, c.span) {
				keys = append(keys, term.Key)
			}
		}
		bounded(t, c.q.e)
	}
}

func TestStagedRouteOracle(t *testing.T) {
	f := routedFixture(t)
	ctx := context.Background()
	spans := []routeSpan{
		{Low: textKey(f.keys[300]), High: textKey(f.keys[300])},
		{Low: textKey(f.keys[350]), High: textKey(f.keys[450])},
		{Low: textKey(f.keys[5] + "a"), High: textKey(f.keys[5] + "a")},
		{Prefix: "βήτα01"}, {Prefix: "魚"}, {Prefix: "\U0010ffff"}, {Low: textKey("!"), High: textKey("!")}, {},
	}
	for _, budget := range []int64{-1, 1, 0} {
		for i, s := range spans {
			t.Run(fmt.Sprintf("%d-%d", budget, i), func(t *testing.T) {
				f.e.resetObjects()
				f.e.options.CacheBytes = budget
				wantPaths, wantLeaves := oraclePaths(f, s)
				var wantKeys []string
				for _, k := range f.keys {
					if spanHas(k, s) {
						wantKeys = append(wantKeys, k)
					}
				}
				for _, staged := range []bool{false, true} {
					f.f.requests = nil
					q := f.e.beginRequest()
					r, err := newRoute(ctx, q, f.c, f.root, s)
					if err != nil {
						t.Fatal(err)
					}
					keys, leaves := readRoute(t, r, staged)
					if !reflect.DeepEqual(keys, wantKeys) || !reflect.DeepEqual(leaves, wantLeaves) {
						t.Fatalf("route differs from oracle: keys=%d/%d leaves=%v/%v", len(keys), len(wantKeys), leaves, wantLeaves)
					}
					var gotPaths []string
					for _, request := range f.f.requests {
						gotPaths = append(gotPaths, request.Path)
					}
					if !staged || budget < 0 || budget == 1 {
						if !reflect.DeepEqual(gotPaths, wantPaths) {
							t.Fatalf("fetch paths=%v want=%v", gotPaths, wantPaths)
						}
					} else if len(gotPaths) != 0 {
						t.Fatal("warm route fetched objects", gotPaths)
					}
					if err = q.finish(ctx); err != nil {
						t.Fatal(err)
					}
					assertCacheState(t, f.e)
				}
			})
		}
	}
}

func TestStagedRouteForgeries(t *testing.T) {
	ctx := context.Background()
	f := routedFixture(t)
	key := f.keys[0]
	span := routeSpan{Low: textKey(key), High: textKey(key)}
	// Warm every dependency so context attacks also exercise resident records.
	q := f.e.beginRequest()
	r, err := newRoute(ctx, q, f.c, f.root, span)
	if err != nil {
		t.Fatal(err)
	}
	readRoute(t, r, false)
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"count", "low", "high", "level", "profile", "field", "role", "depth", "key", "inverted", "prefix-role", "oversized-root"} {
		t.Run(mode, func(t *testing.T) {
			root := f.root
			root.Entries = append([]format.Entry(nil), root.Entries...)
			c, s := f.c, span
			want := format.CodeInvalid
			noFetch := false
			switch mode {
			case "count":
				root.Entries[0].Count++
			case "low":
				root.Entries[0].Low = format.TextKey("a")
			case "high":
				root.Entries[0].High = format.TextKey(root.Entries[0].High.Text + "z")
			case "level":
				root.Level++
			case "profile":
				c.Context.Profile = "pt"
				want = format.CodeAnalyser
			case "field":
				c.Context.Field = "title"
				want = format.CodeAnalyser
			case "role":
				c.Role = format.RoleFilters
				noFetch = true
			case "depth":
				root.Level = format.MaxLevels
				noFetch = true
			case "key":
				s.Low = &format.Key{Type: format.IDKeyType, ID: 1}
				noFetch = true
			case "inverted":
				s.Low = textKey("z")
				s.High = textKey("a")
				noFetch = true
			case "prefix-role":
				s = routeSpan{Prefix: "tag"}
				c.Role = format.RoleFilters
				noFetch = true
			case "oversized-root":
				root.Level = 1
				root.Entries = nil
				var collect func([]format.Entry)
				collect = func(es []format.Entry) {
					for _, entry := range es {
						if n, ok := f.records[entry.Child.Digest].(*format.Node); ok {
							collect(n.Entries)
						} else {
							root.Entries = append(root.Entries, entry)
						}
					}
				}
				collect(f.root.Entries)
				noFetch = true
			}
			f.f.requests = nil
			q := f.e.beginRequest()
			r, err := newRoute(ctx, q, c, root, s)
			if err == nil {
				var step routeStep
				step, err = r.runNext(ctx)
				if step.Leaf != nil {
					t.Fatal("forged context returned a leaf")
				}
			}
			if CodeOf(err) != want || f.e.CacheStats().PendingObjects != 0 {
				t.Fatalf("err=%v want=%s cache=%+v", err, want, f.e.CacheStats())
			}
			if noFetch && len(f.f.requests) != 0 {
				t.Fatal("invalid root/bounds fetched a child")
			}
			if !noFetch && len(f.f.requests) != 0 {
				t.Fatal("cached attack unexpectedly fetched")
			}
		})
	}
	// Statistics aggregate forgery uses an actual checked leaf and matching shape.
	c := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 2}
	item, err := c.Item(format.StatRow{DocDelta: 7, Fields: []format.FieldWords{{Field: 0, Words: 3}, {Field: 1, Words: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := tree.Build(ctx, c, []tree.Item{item})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range b.Objects {
		f.f.files[o.Descriptor.Path()] = o.Stored
	}
	b.Root.Entries[0].Aggregate[1]++
	q = f.e.beginRequest()
	r, err = newRoute(ctx, q, c, b.Root, routeSpan{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := r.runNext(ctx)
	if CodeOf(err) != format.CodeInvalid || step.Leaf != nil || f.e.CacheStats().PendingObjects != 0 {
		t.Fatalf("stats aggregate: %v", err)
	}
}

func TestStagedRouteOwnership(t *testing.T) {
	ctx := context.Background()
	f := routedFixture(t)
	for _, mode := range []string{"cancel-need", "cancel-leaf", "replacement", "close", "unfinished", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			f.e.resetObjects()
			q := f.e.beginRequest()
			r, err := newRoute(ctx, q, f.c, f.root, routeSpan{})
			if err != nil {
				t.Fatal(err)
			}
			s, err := r.Next(ctx)
			if err != nil || s.Need == nil {
				t.Fatalf("initial need=%v", err)
			}
			n := *s.Need
			switch mode {
			case "cancel-need":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				err = r.Supply(cancelled, n, f.f.files[n.Path], nil)
			case "cancel-leaf":
				s, err = r.runNext(ctx)
				if err != nil || s.Leaf == nil {
					t.Fatalf("leaf=%v", err)
				}
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				_, err = r.Next(cancelled)
			case "replacement":
				newer := f.e.beginRequest()
				err = r.Supply(ctx, n, f.f.files[n.Path], nil)
				if !newer.live {
					t.Fatal("stale cursor destroyed newer request")
				}
				newer.abort()
			case "close":
				r.Close()
				_, err = r.Next(ctx)
			case "unfinished":
				s, err = r.runNext(ctx)
				if err != nil || s.Leaf == nil {
					t.Fatal("missing leaf", err)
				}
				err = q.finish(ctx)
			case "foreign":
				bad := n
				bad.Token++
				err = r.Supply(ctx, bad, f.f.files[n.Path], nil)
			}
			if strings.HasPrefix(mode, "cancel") {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel=%v", err)
				}
			} else if CodeOf(err) != CodeInconsistent {
				t.Fatalf("interruption=%v", err)
			}
			if f.e.CacheStats().PendingObjects != 0 {
				t.Fatal("interrupted route admitted objects")
			}
		})
	}
	// The route owns its root and bounds, and releases its previous leaf cursor.
	q := f.e.beginRequest()
	root := f.root
	root.Entries = append([]format.Entry(nil), root.Entries...)
	low, high := format.TextKey(f.keys[0]), format.TextKey(f.keys[800])
	span := routeSpan{Low: &low, High: &high}
	r, err := newRoute(ctx, q, f.c, root, span)
	if err != nil {
		t.Fatal(err)
	}
	root.Entries[0].Count++
	low.Text = "z"
	high.Text = "z"
	first, err := r.runNext(ctx)
	if err != nil || first.Leaf == nil {
		t.Fatalf("owned metadata=%v", err)
	}
	previous := r.loading
	if _, err = r.runNext(ctx); err != nil || previous.record != nil {
		t.Fatalf("leaf borrow retained after advance: %v", err)
	}
	readRoute(t, r, false)
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStagedNestedRoutes(t *testing.T) {
	ctx := context.Background()
	f := routedFixture(t)
	q := f.e.beginRequest()
	outer, err := newRoute(ctx, q, f.c, f.root, routeSpan{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := outer.runNext(ctx)
	if err != nil || first.Leaf == nil {
		t.Fatal("outer leaf missing", err)
	}
	before := first.Leaf.(*format.TermLeaf).Terms[0].Key
	inner, err := newRoute(ctx, q, f.c, f.root, routeSpan{Low: textKey(f.keys[900]), High: textKey(f.keys[900])})
	if err != nil {
		t.Fatal(err)
	}
	readRoute(t, inner, false)
	inner.Close()
	inner.Close()
	if first.Leaf.(*format.TermLeaf).Terms[0].Key != before {
		t.Fatal("nested route changed outer borrowed data")
	}
	readRoute(t, outer, false)
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRouteScenarios(t *testing.T) {
	ran := false
	suite := godog.TestSuite{Name: "routes", Options: &godog.Options{Format: "progress", Paths: []string{"specs/routes.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a public multi-level tree with reviewed ordered keys$`, func() { ran = false })
		for _, tc := range []struct {
			pattern, name string
			test          func(*testing.T)
		}{{`^native and staged routes read selected keys and ranges$`, "oracle", TestStagedRouteOracle}, {`^a parent role range level count aggregate or context is forged$`, "forgeries", TestStagedRouteForgeries}, {`^a route is suspended cancelled replaced or closed$`, "ownership", TestStagedRouteOwnership}} {
			s.Step(tc.pattern, func() error {
				ran = t.Run(tc.name, tc.test)
				if !ran {
					return fmt.Errorf("%s assertions failed", tc.name)
				}
				return nil
			})
		}
		check := func() error {
			if !ran {
				return errors.New("route assertions not executed")
			}
			return nil
		}
		for _, p := range []string{`^the results and fetch paths equal the independent range oracle$`, `^disabled tiny and warm caches preserve routed results$`, `^routing fails with no leaf and no new cache admission$`, `^excessive depth and invalid bounds fetch no child$`, `^copied route metadata preserves ownership and releases leaf borrows$`, `^an unfinished route cannot complete its outer request$`} {
			s.Step(p, check)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("route scenarios failed")
	}
}
