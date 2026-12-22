package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func selectionTree(t testing.TB, f *queryFixture, c tree.Collection, rows []any) tree.Result {
	t.Helper()
	items := make([]tree.Item, len(rows))
	for i, row := range rows {
		var err error
		items[i], err = c.Item(row)
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := tree.Build(context.Background(), c, items)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range r.Objects {
		f.f.files[o.Descriptor.Path()] = o.Stored
	}
	return r
}
func TestSelectionSortRoutes(t *testing.T) {
	for _, cache := range []int64{-1, 1, 0} {
		f := selectionFixture(t)
		f.e.options.CacheBytes = cache
		// Public ID ranges can be sparse; unrelated rows between candidates must not
		// cause their leaves to be read. An independent descriptor walk gives paths.
		rows := make([]any, 10000)
		for i := range rows {
			rows[i] = format.SortRow{DocDelta: uint32(i), Value: fmt.Sprint(i)}
		}
		col := tree.Collection{Role: format.RoleSorts, SortType: 0, Context: format.Context{Profile: "en", Field: "number"}}
		built := selectionTree(t, f, col, rows)
		mutateProfileIndex(t, f, 0, func(pi *format.ProfileIndex) {
			for i := range pi.Sorts {
				if pi.Sorts[i].Field == "number" {
					pi.Sorts[i].Root = built.Root
				}
			}
		})
		records := map[format.Digest]format.Record{}
		for _, o := range built.Objects {
			r, err := format.DecodeRecord(o.Stored, o.Descriptor, col.Context)
			if err != nil {
				t.Fatal(err)
			}
			records[o.Descriptor.Digest] = r
		}
		want := map[string]bool{}
		var walk func([]format.Entry)
		walk = func(entries []format.Entry) {
			for _, e := range entries {
				if e.Low.ID <= 7 && e.High.ID >= 7 {
					want[e.Child.Path()] = true
					if node, ok := records[e.Child.Digest].(*format.Node); ok {
						walk(node.Entries)
					}
				}
			}
		}
		walk(built.Root.Entries)
		all := map[string]bool{}
		for _, o := range built.Objects {
			all[o.Descriptor.Path()] = true
		}
		req := Request{Text: "red", Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"red"}, None: []string{"blue"}}}, Sort: &Sort{Field: "number"}}
		out, err := driveQuery(t, f.e.BeginQuery(req))
		if err != nil || !reflect.DeepEqual(queryIDs(out), []uint32{7}) {
			t.Fatalf("sparse sort: %v %v", queryIDs(out), err)
		}
		got := map[string]bool{}
		for _, n := range f.f.requests {
			if all[n.Path] {
				got[n.Path] = true
			}
		}
		if !reflect.DeepEqual(got, want) || len(got) >= len(all) {
			t.Fatalf("paths got%d want%d all%d", len(got), len(want), len(all))
		}
	}
}
func chunkedSelection(t testing.TB) (*queryFixture, []format.Descriptor) {
	t.Helper()
	f := selectionFixture(t)
	rows := make([]any, 5000)
	for i := range rows {
		rows[i] = uint32(i)
	}
	members := selectionTree(t, f, tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: "en", Field: "tag", Value: "bulk"}}, rows)
	filters := selectionTree(t, f, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}, []any{format.Membership{Field: "tag", Value: "bulk", Count: 5000, Body: format.MemberBody{Chunked: true, Root: members.Root}}, format.Membership{Field: "tag", Value: "other", Count: 1, Body: format.MemberBody{Docs: []uint32{sparseID}}}})
	fragStored, fragDesc, err := format.Encode(format.Fragment{DocID: 0, URL: "/0"})
	if err != nil {
		t.Fatal(err)
	}
	f.f.files[fragDesc.Path()] = fragStored
	mutateProfileIndex(t, f, 0, func(pi *format.ProfileIndex) {
		fc := len(pi.Fields)
		deltas := make([]uint32, 5001)
		ranks := make([]uint32, 5001)
		fwords := make([]uint32, 5001*fc)
		pageRows := make([]any, 5001)
		for i := 0; i < 5000; i++ {
			if i > 0 {
				deltas[i] = 1
			}
			ranks[i] = uint32(i)
			fwords[i*fc+0], fwords[i*fc+1] = 10, 10
			pageRows[i] = format.PageRow{DocDelta: uint32(i), Digest: fragDesc.Digest, StoredSize: fragDesc.StoredSize, DecodedSize: fragDesc.DecodedSize}
		}
		deltas[5000] = sparseID - 4999
		ranks[5000] = 5000
		fwords[5000*fc+0], fwords[5000*fc+1] = 10, 10
		pageRows[5000] = format.PageRow{DocDelta: sparseID, Digest: fragDesc.Digest, StoredSize: fragDesc.StoredSize, DecodedSize: fragDesc.DecodedSize}
		pi.Documents = 5001
		pi.DocDeltas = deltas
		pi.URLRanks = ranks
		pi.FieldWords = fwords
		pi.Pages = selectionTree(t, f, tree.Collection{Role: format.RolePages, Context: format.Context{Profile: pi.Name}}, pageRows).Root
		for fi := range pi.Fields {
			if fi < 2 {
				pi.Fields[fi].Documents = 5001
				pi.Fields[fi].TotalWords = 50010
			} else {
				pi.Fields[fi].Documents = 0
				pi.Fields[fi].TotalWords = 0
			}
		}
		pi.Filters = filters.Root
	})
	desc := make([]format.Descriptor, len(members.Objects))
	for i, o := range members.Objects {
		desc[i] = o.Descriptor
	}
	return f, desc
}
func TestSelectionChunked(t *testing.T) {
	for _, cache := range []int64{-1, 1, 0} {
		f, desc := chunkedSelection(t)
		f.e.options.CacheBytes = cache
		memberPaths := map[string]bool{}
		for _, d := range desc {
			memberPaths[d.Path()] = true
		}
		counts, err := f.e.FilterValues(context.Background(), "en")
		if err != nil || !reflect.DeepEqual(counts, map[string]map[string]int{"tag": {"bulk": 5000, "other": 1}}) {
			t.Fatal(counts, err)
		}
		for _, n := range f.f.requests {
			if memberPaths[n.Path] {
				t.Fatal("listing loaded members")
			}
		}
		f.f.requests = nil
		out, err := driveQuery(t, f.e.BeginQuery(Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"bulk"}}}, Facets: true, Page: &Page{Offset: 4998, Limit: 3}}))
		if err != nil || out.Total != 5000 || !reflect.DeepEqual(queryIDs(out), []uint32{4998, 4999}) || out.Facets["tag"]["other"] != 0 || out.Facets["tag"]["bulk"] != 5000 {
			t.Fatalf("chunked %+v %v", out, err)
		}
		got := map[string]bool{}
		for _, n := range f.f.requests {
			if memberPaths[n.Path] {
				got[n.Path] = true
			}
		}
		if len(got) != len(memberPaths) {
			t.Fatalf("incomplete chunks %d/%d", len(got), len(memberPaths))
		}
	}
}
func TestSelectionFailureOwnership(t *testing.T) {
	for _, kind := range []string{"member", "sort"} {
		for _, action := range []string{"transport", "foreign", "close", "replace", "cancel"} {
			f, members := chunkedSelection(t)
			ctx, cancel := context.WithCancel(context.Background())
			memberPaths := map[string]bool{}
			for _, d := range members {
				memberPaths[d.Path()] = true
			}
			req := Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"bulk"}}}, Sort: &Sort{Field: "number"}}
			c := f.e.BeginQuery(req)
			for {
				step, err := c.Next(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if step.Done {
					t.Fatal("no requested suspension", kind)
				}
				n := *step.Need
				stop := kind == "member" && memberPaths[n.Path] || kind == "sort" && c.selection != nil && c.selection.phase == 2
				if stop {
					var failureErr error
					switch action {
					case "transport":
						failureErr = c.Supply(ctx, n, nil, errors.New("offline"))
					case "foreign":
						n.Token++
						failureErr = c.Supply(ctx, n, nil, nil)
					case "close":
						c.Close()
						_, failureErr = c.Next(ctx)
					case "cancel":
						cancel()
						_, failureErr = c.Next(ctx)
					case "replace":
						successor := f.e.BeginQuery(Request{Text: "red", Profile: "en"})
						_, failureErr = c.Next(ctx)
						if _, err = driveQuery(t, successor); err != nil {
							t.Fatal("lost successor", err)
						}
					}
					if failureErr == nil || f.e.CacheStats().PendingObjects != 0 {
						t.Fatalf("%s/%s failure=%v stats%+v", kind, action, failureErr, f.e.CacheStats())
					}
					break
				}
				raw, fetchErr := f.f.Fetch(ctx, n.Path, n.Limit)
				if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
		}
	}
}
func TestSelectionEmptyFacetsAndProfiles(t *testing.T) {
	f := selectionFixture(t)
	for _, req := range []Request{{Profile: "en", Facets: true}, {Profile: "en", Text: "nomatch", Facets: true}, {Profile: "en", Facets: true, Filters: []Filter{{Field: "tag", None: []string{"red"}}}}} {
		out, err := f.e.Query(context.Background(), req)
		if err != nil || out.Total != 0 || len(out.Facets) != 2 {
			t.Fatal(out, err)
		}
		for _, values := range out.Facets {
			for _, n := range values {
				if n != 0 {
					t.Fatal("nonzero empty facet")
				}
			}
		}
	}
	out, err := f.e.Query(context.Background(), Request{Profile: "EN", Facets: true, Filters: []Filter{{Field: "tag", Any: []string{"red"}}}, Sort: &Sort{Field: "number"}})
	if err != nil || out.Total != 0 || len(out.Facets) != 0 {
		t.Fatal(out, err)
	}
}
func FuzzSelectionPredicates(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 0, 1, 0, 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 8 {
			return
		}
		if len(b) > 40 {
			b = b[:40]
		}
		fixture := selectionFixture(t)
		fixture.e.options.CacheBytes = []int64{-1, 1, 0}[int(b[0])%3]
		values := []string{"red", "blue", "green", "missing"}
		pred := Filter{Field: "tag", Any: []string{values[int(b[1])%4]}, None: []string{values[int(b[2])%4]}}
		if b[3]%2 == 0 {
			pred.All = []string{values[int(b[4])%4]}
		}
		req := Request{Profile: "en", Filters: []Filter{pred}, Sort: &Sort{Field: "number", Descending: b[5]%2 == 0}, Facets: true, Page: &Page{Offset: int(b[6]) % 6, Limit: int(b[7])%4 + 1}}
		tags := [][]string{{"red", "blue"}, {"red"}, {"blue"}, {"green"}}
		ids := []uint32{0, 7, 99, sparseID}
		numbers := []int{10, 2, 2, 0}
		var want []uint32
		counts := map[string]int{"red": 0, "blue": 0, "green": 0}
		for i, vs := range tags {
			has := func(v string) bool {
				for _, w := range vs {
					if v == w {
						return true
					}
				}
				return false
			}
			pass := has(pred.Any[0]) && !has(pred.None[0])
			for _, v := range pred.All {
				pass = pass && has(v)
			}
			if pass {
				want = append(want, ids[i])
				for _, v := range vs {
					counts[v]++
				}
			}
		}
		sort.Slice(want, func(i, j int) bool {
			a, z := want[i], want[j]
			if a == sparseID || z == sparseID {
				return z == sparseID
			}
			ai := sort.Search(len(ids), func(k int) bool { return ids[k] >= a })
			zi := sort.Search(len(ids), func(k int) bool { return ids[k] >= z })
			if numbers[ai] == numbers[zi] {
				return a < z
			}
			if req.Sort.Descending {
				return numbers[ai] > numbers[zi]
			}
			return numbers[ai] < numbers[zi]
		})
		total := len(want)
		start := min(req.Page.Offset, total)
		want = want[start : start+min(req.Page.Limit, total-start)]
		out, err := driveQuery(t, fixture.e.BeginQuery(req))
		if err != nil || out.Total != total || !reflect.DeepEqual(out.Facets["tag"], counts) || len(out.Results) != len(want) || len(want) > 0 && !reflect.DeepEqual(queryIDs(out), want) {
			t.Fatalf("request%+v out%+v want%v err%v", req, out, want, err)
		}
	})
}
