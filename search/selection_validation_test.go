package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestSelectionCountsAndContext(t *testing.T) {
	for _, mode := range []string{"count", "member-context", "sort-type", "missing-member", "missing-sort"} {
		f, desc := chunkedSelection(t)
		req := Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"bulk"}}}, Sort: &Sort{Field: "number"}}
		switch mode {
		case "count":
			// Forge Manifest.Profiles[0].Documents != ProfileIndex.Documents (or membership > Documents)
			f.e.manifest.Profiles[0].Documents = 4999
		case "member-context":
			pi := profileIndexOf(t, f, 0)
			entry := pi.Filters.Entries[0]
			r, err := format.DecodeRecord(f.f.files[entry.Child.Path()], entry.Child, format.Context{Profile: "en"})
			if err != nil {
				t.Fatal(err)
			}
			leaf := r.(*format.FilterLeaf)
			bulk := &leaf.Memberships[0]
			bulk.Body.Root = selectionTree(t, f, tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: "en", Field: "wrong", Value: "bulk"}}, []any{uint32(0)}).Root
			bulk.Count = 1
			fresh := selectionTree(t, f, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}, []any{*bulk})
			mutateProfileIndex(t, f, 0, func(p *format.ProfileIndex) { p.Filters = fresh.Root })
		case "sort-type":
			mutateProfileIndex(t, f, 0, func(p *format.ProfileIndex) {
				for i := range p.Sorts {
					if p.Sorts[i].Field == "number" {
						p.Sorts[i].Type = 1
					}
				}
			})
		case "missing-member":
			delete(f.f.files, desc[0].Path())
		case "missing-sort":
			pi := profileIndexOf(t, f, 0)
			for _, r := range pi.Sorts {
				if r.Field == "number" {
					delete(f.f.files, r.Root.Entries[0].Child.Path())
				}
			}
		}
		out, err := driveQuery(t, f.e.BeginQuery(req))
		if err == nil || out.Total != 0 || len(out.Results) != 0 || f.e.CacheStats().PendingObjects != 0 {
			t.Fatalf("%s: %+v %v", mode, out, err)
		}
	}
}
func TestSelectionCachedReentrancy(t *testing.T) {
	for _, kind := range []string{"member", "sort"} {
		for _, action := range []string{"replace", "cancel"} {
			f, _ := chunkedSelection(t)
			req := Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"bulk"}}}, Sort: &Sort{Field: "number"}}
			if _, err := f.e.Query(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			base, cancel := context.WithCancel(context.Background())
			c := f.e.BeginQuery(req)
			fired := false
			var successor *QueryCursor
			ctx := queryCallbackContext{Context: base, call: func() error {
				if !fired && c.selection != nil && (kind == "member" && c.selection.count > 0 || kind == "sort" && c.selection.sortRow > 0) {
					fired = true
					if action == "cancel" {
						cancel()
					} else {
						successor = f.e.BeginQuery(Request{Text: "red", Profile: "en"})
					}
				}
				return base.Err()
			}}
			out, err := driveQueryWithContext(ctx, c)
			if !fired || err == nil || out.Total != 0 || f.e.CacheStats().PendingObjects != 0 {
				t.Fatalf("%s/%s fired%v total%d err%v", kind, action, fired, out.Total, err)
			}
			if successor != nil {
				next, e := driveQuery(t, successor)
				if e != nil || next.Total != 4 {
					t.Fatal("successor lost", e)
				}
			}
			cancel()
		}
	}
}
func driveQueryWithContext(ctx context.Context, c *QueryCursor) (Response, error) {
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return Response{}, err
		}
		if step.Done {
			return step.Response, nil
		}
		n := *step.Need
		raw, e := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, e); err != nil {
			return Response{}, err
		}
	}
}
func TestSelectionInvalidPreservesWork(t *testing.T) {
	f := selectionFixture(t)
	c := f.e.BeginQuery(Request{Text: "red", Profile: "en"})
	if step, err := c.Next(context.Background()); err != nil || step.Need == nil {
		t.Fatal(err)
	}
	for _, req := range []Request{{Filters: []Filter{{Field: "tag", All: []string{"\x00"}}}}, {Sort: &Sort{Field: string([]byte{255})}}} {
		bad := f.e.BeginQuery(req)
		if _, err := bad.Next(context.Background()); err == nil {
			t.Fatal("accepted bad options")
		}
	}
	out, err := driveQuery(t, c)
	if err != nil || !reflect.DeepEqual(queryIDs(out), []uint32{0, sparseID, 7, 99}) {
		t.Fatal("invalid query replaced work", err)
	}
}
func TestSelectionAbortedSupplyReentrancy(t *testing.T) {
	f, _ := chunkedSelection(t)
	c := f.e.BeginQuery(Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"bulk"}}}})
	ctx := context.Background()
	for {
		step, err := c.Next(ctx)
		if err != nil || step.Done {
			t.Fatal("missing dependency", err)
		}
		n := *step.Need
		if c.selection != nil && c.selection.member != nil {
			successor := f.e.BeginQuery(Request{Text: "red", Profile: "en"})
			if err = c.Supply(ctx, n, nil, errors.New("late failure")); err == nil {
				t.Fatal("late supply accepted")
			}
			if out, e := driveQuery(t, successor); e != nil || out.Total != 4 {
				t.Fatal("late failure destroyed successor", e)
			}
			break
		}
		raw, e := f.f.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, e); err != nil {
			t.Fatal(err)
		}
	}
}
