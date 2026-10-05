package search

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// IDs are sparse; membership Docs contain deltas, not absolute IDs.
func filterBaseline(t *testing.T) (*filterSets, map[string][]byte, []format.Descriptor) {
	t.Helper()
	files := map[string][]byte{}
	members := [][]format.FilterMembership{
		{{Field: "tag", Value: "a", Docs: []uint32{7}}},
		{{Field: "tag", Value: "b", Docs: []uint32{0xffffffff}}, {Field: "tag", Value: "bz", Docs: []uint32{7}}},
		{{Field: "tag", Value: "c", Docs: []uint32{7, 0xfffffff8}}},
		{{Field: "tag", Value: "d", Docs: []uint32{0xffffffff}}},
		{{Field: "tag", Value: "z", Docs: []uint32{7}}},
	}
	var leaves []format.Descriptor
	var entries []format.DirEntry
	for _, ms := range members {
		d := boundaryEncode(t, files, &format.FilterLeaf{Memberships: ms})
		leaves = append(leaves, d)
		entries = append(entries, stagedEntry(d, ms[0].Key(), ms[len(ms)-1].Key()))
	}
	root := stagedDir(t, files, entries...)
	lang := format.LanguageRoot{Profile: "en", Filters: &root}
	e := prefixMatcher(files, lang).e // Disabled object cache makes each route visible.
	return &filterSets{e: e, lang: lang, ids: map[string]map[uint32]bool{}}, files, append([]format.Descriptor{root}, leaves...)
}

func TestFilterCharacterizationDocs(t *testing.T) {
	f, _, ds := filterBaseline(t)
	defer f.e.end(nil)
	for _, tc := range []struct {
		field, value string
		want         map[uint32]bool
		leaf         int
	}{
		{"tag", "a", map[uint32]bool{7: true}, 1},
		{"tag", "b", map[uint32]bool{0xffffffff: true}, 2},
		{"tag", "bz", map[uint32]bool{7: true}, 2},
		{"tag", "c", map[uint32]bool{7: true, 0xffffffff: true}, 3},
		{"tag", "bm", map[uint32]bool{}, 2}, // Absent inside a leaf's range.
		{"tag", "cz", map[uint32]bool{}, 0}, // Directory gap.
		{"unknown", "a", map[uint32]bool{}, 0},
	} {
		t.Run(tc.field+"/"+tc.value, func(t *testing.T) {
			fetcher := f.e.fetcher.(*MapFetcher)
			before := len(fetcher.Requests)
			got, err := f.docs(context.Background(), tc.field, tc.value)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("docs: %v, %v; want %v", got, err, tc.want)
			}
			want := []string{ds[0].Path()}
			if tc.leaf != 0 {
				want = append(want, ds[tc.leaf].Path())
			}
			if !reflect.DeepEqual(fetcher.Requests[before:], want) {
				t.Fatalf("paths %v; want %v", fetcher.Requests[before:], want)
			}
			// Mutation proves map identity for both positive and negative entries.
			got[42] = true
			again, err := f.docs(context.Background(), tc.field, tc.value)
			if err != nil || !again[42] || !f.ids[format.FilterKey(tc.field, tc.value)][42] || len(fetcher.Requests) != before+len(want) {
				t.Fatalf("per-key map not reused: %v, %v", again, err)
			}
			delete(got, 42)
		})
	}
	if len(f.ids) != 7 || f.ids[format.FilterKey("tag", "b")][7] || f.ids[format.FilterKey("tag", "bm")][0xffffffff] {
		t.Fatalf("keys shared membership maps: %v", f.ids)
	}
}

func TestFilterCharacterizationPassOrder(t *testing.T) {
	for _, tc := range []struct {
		name    string
		filters []Filter
		want    bool
		leaves  []int
	}{
		{"any-late-hit", []Filter{{Field: "tag", Any: []string{"b", "a", "z"}}}, true, []int{2, 1}},
		{"any-miss", []Filter{{Field: "tag", Any: []string{"b", "d"}, All: []string{"z"}}}, false, []int{2, 4}},
		{"all-late-miss", []Filter{{Field: "tag", All: []string{"a", "c", "d", "z"}}}, false, []int{1, 3, 4}},
		{"none-late-hit", []Filter{{Field: "tag", None: []string{"b", "d", "a", "z"}}}, false, []int{2, 4, 1}},
		{"phases-and-predicates", []Filter{
			{Field: "tag", Any: []string{"b", "a", "z"}, All: []string{"c", "a"}, None: []string{"d"}},
			{Field: "tag", All: []string{"bz", "c"}, None: []string{"b"}},
		}, true, []int{2, 1, 3, 4, 2}},
		{"predicate-stop", []Filter{{Field: "tag", All: []string{"b"}}, {Field: "tag", Any: []string{"z"}}}, false, []int{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, ds := filterBaseline(t)
			defer f.e.end(nil)
			got, err := f.pass(context.Background(), tc.filters, 7)
			if err != nil || got != tc.want {
				t.Fatalf("pass: %v, %v; want %v", got, err, tc.want)
			}
			var want []string
			for _, i := range tc.leaves {
				want = append(want, ds[0].Path(), ds[i].Path())
			}
			boundaryPaths(t, f.e, want)
		})
	}
}

func TestFilterCharacterizationLateCorruption(t *testing.T) {
	f, files, ds := filterBaseline(t)
	defer f.e.end(nil)
	good := files[ds[5].Path()]
	bad := append([]byte(nil), good...)
	bad[len(bad)-1] ^= 1 // Same size, wrong digest.
	files[ds[5].Path()] = bad
	for i, flt := range []Filter{
		{Field: "tag", Any: []string{"a", "z"}},
		{Field: "tag", All: []string{"b", "z"}},
		{Field: "tag", None: []string{"a", "z"}},
	} {
		if got, err := f.pass(context.Background(), []Filter{flt}, 7); err != nil || got != (i == 0) {
			t.Fatalf("unvisited corrupt branch: %v", err)
		}
	}
	boundaryPaths(t, f.e, []string{ds[0].Path(), ds[1].Path(), ds[0].Path(), ds[2].Path()})
	flt := []Filter{{Field: "tag", All: []string{"a", "c", "z"}}}
	got, err := f.pass(context.Background(), flt, 7)
	boundaryError(t, err, format.CodeDigest, ds[5].Path())
	wantIDs := map[string]map[uint32]bool{
		format.FilterKey("tag", "a"): {7: true},
		format.FilterKey("tag", "b"): {0xffffffff: true},
		format.FilterKey("tag", "c"): {7: true, 0xffffffff: true},
	}
	if got || !reflect.DeepEqual(f.ids, wantIDs) {
		t.Fatalf("late failure changed successful keys: %v, %v", got, f.ids)
	}
	if _, ok := f.ids[format.FilterKey("tag", "z")]; ok {
		t.Fatal("failed key memoised")
	}
	boundaryPaths(t, f.e, []string{ds[0].Path(), ds[1].Path(), ds[0].Path(), ds[2].Path(), ds[0].Path(), ds[3].Path(), ds[0].Path(), ds[5].Path()})
	files[ds[5].Path()] = good
	got, err = f.pass(context.Background(), flt, 7)
	if err != nil || !got || !reflect.DeepEqual(f.ids[format.FilterKey("tag", "z")], map[uint32]bool{7: true}) {
		t.Fatalf("retry: %v, %v, keys %v", got, err, f.ids)
	}
	boundaryPaths(t, f.e, []string{ds[0].Path(), ds[1].Path(), ds[0].Path(), ds[2].Path(), ds[0].Path(), ds[3].Path(), ds[0].Path(), ds[5].Path(), ds[0].Path(), ds[5].Path()})
}

// Fail even if a cancellation check ignores its result.
type filterNoErrContext struct{ context.Context }

func (filterNoErrContext) Err() error { panic("cached filter consulted cancellation") }

func TestFilterCharacterizationCachedAndAbsentRoot(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	ctx := filterNoErrContext{cancelled}
	f := &filterSets{lang: format.LanguageRoot{Filters: &format.Descriptor{}}, ids: map[string]map[uint32]bool{
		format.FilterKey("tag", "a"):       {7: true, 0xffffffff: true},
		format.FilterKey("tag", "b"):       {0xffffffff: true},
		format.FilterKey("tag", "missing"): {},
	}}
	for _, value := range []string{"a", "missing"} {
		got, err := f.docs(ctx, "tag", value)
		want := map[uint32]bool{}
		if value == "a" {
			want = map[uint32]bool{7: true, 0xffffffff: true}
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("cached docs %s: %v, %v", value, got, err)
		}
	}
	for _, id := range []uint32{7, 0xffffffff, 8} {
		for _, tc := range []struct {
			filters []Filter
			want    bool
		}{
			{nil, true},
			{[]Filter{{Field: "unused"}}, true},
			{[]Filter{{Field: "tag", All: []string{"a", "b"}}}, id == 0xffffffff},
			{[]Filter{{Field: "tag", None: []string{"a", "b"}}}, id == 8},
			{[]Filter{{Field: "tag", Any: []string{"missing", "a"}}, {Field: "tag", None: []string{"b"}}}, id == 7},
		} {
			got, err := f.pass(ctx, tc.filters, id)
			if err != nil || got != tc.want {
				t.Fatalf("cached pass %d/%+v: %v, %v; want %v", id, tc.filters, got, err, tc.want)
			}
		}
	}
	absent := &filterSets{ids: map[string]map[uint32]bool{}}
	got, err := absent.docs(ctx, "tag", "a")
	if err != nil || !reflect.DeepEqual(got, map[uint32]bool{}) {
		t.Fatalf("absent root: %v, %v", got, err)
	}
	for _, positive := range []bool{false, true} {
		flt := Filter{Field: "unknown", None: []string{"v"}}
		if positive {
			flt = Filter{Field: "unknown", All: []string{"v"}}
		}
		if pass, err := absent.pass(ctx, []Filter{flt}, 7); err != nil || pass == positive {
			t.Fatalf("absent-root pass: %v, %v", pass, err)
		}
	}
	got[42] = true
	again, err := absent.docs(ctx, "tag", "a")
	if err != nil || !again[42] || !absent.ids[format.FilterKey("tag", "a")][42] {
		t.Fatal("absent-root map not reused")
	}
}
