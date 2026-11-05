package search

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestRouteAllPublicRoles(t *testing.T) {
	ctx := context.Background()
	for role := format.RoleTerms; role <= format.RoleSorts; role++ {
		t.Run(fmt.Sprint(role), func(t *testing.T) {
			e, f, _ := objectFixture(t)
			fragment, fd, err := format.Encode(format.Fragment{DocID: 0, URL: "/zero"})
			if err != nil {
				t.Fatal(err)
			}
			f.files[fd.Path()] = fragment
			c := tree.Collection{Role: role, Context: format.Context{Profile: "en", Field: "body", Key: "key", Value: "set"}, FieldCount: 2, SortType: 1}
			if role == format.RoleTerms {
				c.Context.Field = ""
			}
			var items []tree.Item
			for i := range 120 {
				id := uint32(i * 2)
				key := fmt.Sprintf("k%03d", i)
				posting := format.Posting{DocDelta: id, WordCount: 3, Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0, 1}}}}
				var row any
				switch role {
				case format.RoleTerms:
					row = format.Term{Key: key, Field: "body", DF: 1, Body: format.PostingBody{Postings: []format.Posting{posting}}}
				case format.RolePostings:
					row = posting
				case format.RoleFilters:
					row = format.Membership{Field: "body", Value: key, Count: 1, Body: format.MemberBody{Docs: []uint32{id}}}
				case format.RoleMembers:
					row = id
				case format.RoleStats:
					row = format.StatRow{DocDelta: id, Fields: []format.FieldWords{{Field: 0, Words: uint32(i)}, {Field: 1, Words: 2}}}
				case format.RoleValues:
					row = format.ValueRow{DocDelta: id, URL: "/" + key, Fragment: fd}
				case format.RoleSorts:
					row = format.SortRow{DocDelta: id, Value: key}
				}
				item, err := c.Item(row)
				if err != nil {
					t.Fatal(err)
				}
				items = append(items, item)
			}
			b, err := tree.Build(ctx, c, items)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range b.Objects {
				f.files[o.Descriptor.Path()] = o.Stored
			}
			key := items[58].Key()
			q := e.beginRequest()
			r, err := newRoute(ctx, q, c, b.Root, routeSpan{Low: &key, High: &key})
			if err != nil {
				t.Fatal(err)
			}
			s, err := r.runNext(ctx)
			if err != nil || s.Leaf == nil || s.Leaf.Kind() != role.LeafKind() {
				t.Fatalf("leaf=%T err=%v", s.Leaf, err)
			}
			next, err := r.runNext(ctx)
			if err != nil || !next.Done {
				t.Fatalf("route not finished: %v", err)
			}
			if err = q.finish(ctx); err != nil {
				t.Fatal(err)
			}
			empty, err := tree.Build(ctx, c, nil)
			if err != nil {
				t.Fatal(err)
			}
			f.requests = nil
			q = e.beginRequest()
			r, err = newRoute(ctx, q, c, empty.Root, routeSpan{})
			if err != nil {
				t.Fatal(err)
			}
			s, err = r.runNext(ctx)
			if err != nil || !s.Done || s.Leaf != nil || len(f.requests) != 0 {
				t.Fatalf("empty route fetched child: %v", err)
			}
			if err = q.finish(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRouteMaximumDepthAndRangeGap(t *testing.T) {
	ctx := context.Background()
	e, f, _ := objectFixture(t)
	c := tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: "en", Field: "body", Value: "set"}}
	raw, d, err := format.Encode(format.MemberChunk{Profile: "en", Field: "body", Value: "set", Docs: []uint32{7}})
	if err != nil {
		t.Fatal(err)
	}
	f.files[d.Path()] = raw
	entry := format.Entry{Low: format.IDKey(7), High: format.IDKey(7), Child: d, Count: 1}
	for level := uint8(1); level < format.MaxLevels-1; level++ {
		raw, d, err = format.Encode(format.Node{Role: c.Role, Level: level, Entries: []format.Entry{entry}})
		if err != nil {
			t.Fatal(err)
		}
		f.files[d.Path()] = raw
		entry.Child = d
	}
	root := format.Root{Role: c.Role, Level: format.MaxLevels - 1, Entries: []format.Entry{entry}}
	f.requests = nil
	q := e.beginRequest()
	r, err := newRoute(ctx, q, c, root, routeSpan{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.runNext(ctx)
	if err != nil || s.Leaf == nil || len(f.requests) != format.MaxLevels-1 {
		t.Fatalf("maximum valid depth: err=%v fetches=%d", err, len(f.requests))
	}
	s, err = r.runNext(ctx)
	if err != nil || !s.Done {
		t.Fatal("unfinished depth fixture", err)
	}
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	// A gap between two references is absent without fetching either leaf.
	root = format.Root{Role: c.Role, Level: 1}
	for _, id := range []uint32{1, 3} {
		raw, d, err = format.Encode(format.MemberChunk{Profile: "en", Field: "body", Value: "set", Docs: []uint32{id}})
		if err != nil {
			t.Fatal(err)
		}
		f.files[d.Path()] = raw
		root.Entries = append(root.Entries, format.Entry{Low: format.IDKey(id), High: format.IDKey(id), Child: d, Count: 1})
	}
	key := format.IDKey(2)
	f.requests = nil
	q = e.beginRequest()
	r, err = newRoute(ctx, q, c, root, routeSpan{Low: &key, High: &key})
	if err != nil {
		t.Fatal(err)
	}
	s, err = r.runNext(ctx)
	if err != nil || !s.Done || len(f.requests) != 0 {
		t.Fatalf("gap fetched child: %v", err)
	}
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRoutePartialFailureAndSupplyAfterLeaf(t *testing.T) {
	ctx := context.Background()
	f := routedFixture(t)
	for _, mode := range []string{"bad-second-leaf", "late-supply"} {
		t.Run(mode, func(t *testing.T) {
			f.e.resetObjects()
			q := f.e.beginRequest()
			r, err := newRoute(ctx, q, f.c, f.root, routeSpan{})
			if err != nil {
				t.Fatal(err)
			}
			s, err := r.runNext(ctx)
			if err != nil || s.Leaf == nil || f.e.CacheStats().PendingObjects == 0 || f.e.CacheStats().ResidentObjects != 0 {
				t.Fatalf("early leaf/admission: %v", err)
			}
			want := CodeInconsistent
			if mode == "bad-second-leaf" {
				_, leaves := oraclePaths(f, routeSpan{})
				original := f.f.files[leaves[1]]
				bad := append([]byte(nil), original...)
				bad[0] ^= 1
				f.f.files[leaves[1]] = bad
				s, err = r.runNext(ctx)
				f.f.files[leaves[1]] = original
				want = format.CodeDigest
			} else {
				err = r.Supply(ctx, Need{}, nil, nil)
				s = routeStep{}
			}
			if CodeOf(err) != want || s.Leaf != nil || q.live || len(q.routes) != 0 || f.e.CacheStats().PendingObjects != 0 || f.e.CacheStats().ResidentObjects != 0 {
				t.Fatalf("partial failure=%v stats=%+v", err, f.e.CacheStats())
			}
			if r.loading != nil || len(r.stack) != 0 {
				t.Fatal("failed route retained borrowed records or metadata")
			}
		})
	}
}
