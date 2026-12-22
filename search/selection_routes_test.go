package search

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestSelectionRouteIDInputs(t *testing.T) {
	for _, ids := range [][]uint32{{7, 7}, {99, 7}} {
		f := selectionFixture(t)
		q := f.e.beginRequest()
		root := profileIndexOf(t, f, 0).Sorts[0]
		_, err := newRoute(context.Background(), q, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: "en", Field: root.Field}}, root.Root, routeSpan{IDs: ids})
		if err == nil || len(f.f.requests) != 0 {
			t.Fatal("bad IDs accepted", ids, err)
		}
	}
	// The public ID domain is the full uint32 range, including its high bit.
	f := selectionFixture(t)
	q := f.e.beginRequest()
	root := profileIndexOf(t, f, 0).Sorts[0]
	r, err := newRoute(context.Background(), q, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: "en", Field: root.Field}}, root.Root, routeSpan{IDs: []uint32{^uint32(0)}})
	if err != nil {
		t.Fatal(err)
	}
	if step, e := r.runNext(context.Background()); e != nil || !step.Done {
		t.Fatal("high ID should be valid and absent", e)
	}
	q.abort()
	for _, empty := range []bool{false, true} {
		f := selectionFixture(t)
		q := f.e.beginRequest()
		root := profileIndexOf(t, f, 0).Sorts[0]
		ids := []uint32{7}
		if empty {
			ids = []uint32{}
		}
		r, err := newRoute(context.Background(), q, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: "en", Field: root.Field}}, root.Root, routeSpan{IDs: ids})
		if err != nil {
			t.Fatal(err)
		}
		if !empty {
			ids[0] = sparseID
		}
		leaves := 0
		for {
			step, e := r.runNext(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			if step.Done {
				break
			}
			leaves++
		}
		if empty && leaves != 0 || !empty && leaves == 0 {
			t.Fatal("route IDs not copied or empty set became all", empty, leaves)
		}
		if err = q.finish(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSelectionNamedFilterPaths(t *testing.T) {
	f := selectionFixture(t)
	rows := make([]any, 20000)
	for i := range rows {
		rows[i] = format.Membership{Field: "tag", Value: fmt.Sprintf("v%05d", i), Count: 1, Body: format.MemberBody{Docs: []uint32{7}}}
	}
	col := tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}
	built := selectionTree(t, f, col, rows)
	mutateProfileIndex(t, f, 0, func(pi *format.ProfileIndex) { pi.Filters = built.Root })
	want := map[string]bool{}
	all := map[string]bool{}
	records := map[format.Digest]format.Record{}
	for _, o := range built.Objects {
		all[o.Descriptor.Path()] = true
		r, e := format.DecodeRecord(o.Stored, o.Descriptor, col.Context)
		if e != nil {
			t.Fatal(e)
		}
		records[o.Descriptor.Digest] = r
	}
	key := "tag\x00v00400"
	var walk func([]format.Entry)
	walk = func(entries []format.Entry) {
		for _, e := range entries {
			if e.Low.Text <= key && e.High.Text >= key {
				want[e.Child.Path()] = true
				if n, ok := records[e.Child.Digest].(*format.Node); ok {
					walk(n.Entries)
				}
			}
		}
	}
	walk(built.Root.Entries)
	out, err := driveQuery(t, f.e.BeginQuery(Request{Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"v00400"}}}}))
	if err != nil || !reflect.DeepEqual(queryIDs(out), []uint32{7}) {
		t.Fatal(out, err)
	}
	got := map[string]bool{}
	for _, n := range f.f.requests {
		if all[n.Path] {
			got[n.Path] = true
		}
	}
	if !reflect.DeepEqual(got, want) || len(got) >= len(all) {
		t.Fatal("named membership read unrelated routes", len(got), len(want), len(all))
	}
}
