package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func filterCursorReject(t *testing.T, bad bool, message string) {
	t.Helper()
	if bad {
		t.Fatal(message)
	}
}
func filterCursorClosed(t *testing.T, c *filterCursor) {
	t.Helper()
	filterCursorReject(t, !c.done || c.route != nil || c.need != nil || c.filters != nil || c.key != "", "filter retained state")
	filterCursorReject(t, c.f.e != nil && len(c.f.e.fetcher.(*MapFetcher).Requests) != 0, "staged filter called Fetch")
}
func filterCursorTerminal(t *testing.T, c *filterCursor, n recordNeed, err error) {
	t.Helper()
	filterCursorReject(t, err == nil, "missing terminal error")
	s, again := c.next(context.Background())
	filterCursorReject(t, again != err || s.Need != nil || s.Done || s.IDs != nil || s.Pass || c.supply(context.Background(), n, nil, nil) != err, "terminal identity changed")
	filterCursorClosed(t, c)
}
func filterCursorNext(t *testing.T, c *filterCursor) filterStep {
	t.Helper()
	s, err := c.next(context.Background())
	filterCursorReject(t, err != nil, "unexpected error")
	if s.Need != nil {
		n := *s.Need
		a, err := c.next(context.Background())
		filterCursorReject(t, err != nil || a.Need == nil || a.Need == s.Need || *a.Need != n || n.Token == 0 || s.Done || s.IDs != nil || s.Pass || a.Done || a.IDs != nil || a.Pass, "unstable need")
		a.Need.Token++
		a.Need.Desc.StoredSize++
		b, err := c.next(context.Background())
		filterCursorReject(t, err != nil || b.Need == nil || *b.Need != n, "need alias escaped")
	}
	return s
}
func filterCursorDrive(t *testing.T, c *filterCursor) (filterStep, []string) {
	t.Helper()
	var paths []string
	var last uint64
	for i := 0; i < 40; i++ {
		s := filterCursorNext(t, c)
		if s.Done {
			filterCursorReject(t, s.Need != nil, "done with need")
			filterCursorClosed(t, c)
			a := filterCursorNext(t, c)
			filterCursorReject(t, !a.Done || a.Need != nil || a.IDs != nil || a.Pass, "output delivered twice")
			filterCursorReject(t, c.f.e != nil && (c.f.e.request != c.request || c.f.e.pending == nil), "outer request ended")
			return s, paths
		}
		filterCursorReject(t, s.Need == nil, "no progress")
		n := *s.Need
		filterCursorReject(t, n.Token <= last, "token did not advance")
		last = n.Token
		paths = append(paths, n.Desc.Path())
		filterCursorReject(t, c.supply(context.Background(), n, c.f.e.fetcher.(*MapFetcher).Files[n.Desc.Path()], nil) != nil, "supply failed")
	}
	t.Fatal("filter did not finish")
	return filterStep{}, nil
}
func TestFilterCursorMembership(t *testing.T) {
	f, _, ds := filterBaseline(t)
	defer f.e.end(nil)
	for _, tc := range []struct {
		value string
		ids   map[uint32]bool
		leaf  int
	}{
		{"a", map[uint32]bool{7: true}, 1}, {"b", map[uint32]bool{0xffffffff: true}, 2},
		{"c", map[uint32]bool{7: true, 0xffffffff: true}, 3}, {"bm", map[uint32]bool{}, 2}, {"cz", map[uint32]bool{}, 0},
	} {
		s, paths := filterCursorDrive(t, newFilterDocsCursor(f, "tag", tc.value))
		want := []string{ds[0].Path()}
		if tc.leaf != 0 {
			want = append(want, ds[tc.leaf].Path())
		}
		filterCursorReject(t, s.Pass || !reflect.DeepEqual(s.IDs, tc.ids) || !reflect.DeepEqual(paths, want), "unexpected result or paths")
		s.IDs[42] = true
		a, paths := filterCursorDrive(t, newFilterDocsCursor(f, "tag", tc.value))
		filterCursorReject(t, !a.IDs[42] || len(paths) != 0, "membership not memoised")
		delete(s.IDs, 42)
	}
	filterCursorReject(t, f.ids[format.FilterKey("tag", "b")][7] || f.ids[format.FilterKey("tag", "bm")][0xffffffff], "membership maps shared")
	absent := &filterSets{ids: map[string]map[uint32]bool{}}
	s, paths := filterCursorDrive(t, newFilterDocsCursor(absent, "tag", "a"))
	filterCursorReject(t, s.IDs == nil || len(s.IDs) != 0 || len(paths) != 0, "nil root")
	for _, positive := range []bool{false, true} {
		flt := Filter{Field: "tag", None: []string{"a"}}
		if positive {
			flt = Filter{Field: "tag", All: []string{"a"}}
		}
		s, _ := filterCursorDrive(t, newFilterCursor(absent, []Filter{flt}, 7))
		filterCursorReject(t, s.Pass == positive || s.IDs != nil, "nil-root predicate")
	}
}
func TestFilterCursorPredicates(t *testing.T) {
	for _, tc := range []struct {
		filters []Filter
		pass    bool
		leaves  []int
	}{
		{[]Filter{{Field: "tag", Any: []string{"b", "a", "z"}}}, true, []int{2, 1}},
		{[]Filter{{Field: "tag", Any: []string{"b", "d"}, All: []string{"z"}}}, false, []int{2, 4}},
		{[]Filter{{Field: "tag", All: []string{"a", "c", "d", "z"}}}, false, []int{1, 3, 4}},
		{[]Filter{{Field: "tag", None: []string{"b", "d", "a", "z"}}}, false, []int{2, 4, 1}},
		{[]Filter{{Field: "tag", Any: []string{"b", "a", "z"}, All: []string{"c", "a"}, None: []string{"d"}}, {Field: "tag", All: []string{"bz", "c"}, None: []string{"b"}}}, true, []int{2, 1, 3, 4, 2}},
		{[]Filter{{Field: "tag", All: []string{"b"}}, {Field: "tag", Any: []string{"z"}}}, false, []int{2}},
		{nil, true, nil},
	} {
		f, _, ds := filterBaseline(t)
		defer f.e.end(nil)
		c := newFilterCursor(f, tc.filters, 7)
		for i := range tc.filters {
			for _, vs := range [][]string{tc.filters[i].Any, tc.filters[i].All, tc.filters[i].None} {
				for j := range vs {
					vs[j] = "changed"
				}
			}
			tc.filters[i].Field = "changed"
		}
		s, paths := filterCursorDrive(t, c)
		var want []string
		for _, leaf := range tc.leaves {
			want = append(want, ds[0].Path(), ds[leaf].Path())
		}
		filterCursorReject(t, s.Pass != tc.pass || s.IDs != nil || !reflect.DeepEqual(paths, want), "unexpected result or paths")
	}
}
func TestFilterCursorLateFailure(t *testing.T) {
	f, files, ds := filterBaseline(t)
	defer f.e.end(nil)
	filters := []Filter{{Field: "tag", All: []string{"a", "c", "z"}}}
	c := newFilterCursor(f, filters, 7)
	for _, d := range []format.Descriptor{ds[0], ds[1], ds[0], ds[3], ds[0], ds[5]} {
		n := *filterCursorNext(t, c).Need
		filterCursorReject(t, n.Desc != d, "unexpected late-failure route")
		b := files[d.Path()]
		if d == ds[5] {
			b = append([]byte(nil), b...)
			b[len(b)-1] ^= 1
		}
		err := c.supply(context.Background(), n, b, nil)
		if d == ds[5] {
			boundaryError(t, err, format.CodeDigest, d.Path())
			filterCursorTerminal(t, c, n, err)
		} else {
			filterCursorReject(t, err != nil, "unexpected error")
		}
	}
	want := map[string]map[uint32]bool{format.FilterKey("tag", "a"): {7: true}, format.FilterKey("tag", "c"): {7: true, 0xffffffff: true}}
	filterCursorReject(t, !reflect.DeepEqual(f.ids, want), "unexpected result or paths")
	s, paths := filterCursorDrive(t, newFilterCursor(f, filters, 7))
	filterCursorReject(t, !s.Pass || !reflect.DeepEqual(paths, []string{ds[0].Path(), ds[5].Path()}), "retry did not retain successful keys")
}
func TestFilterCursorBadSupplyAndClose(t *testing.T) {
	for _, mode := range []string{"wrong", "duplicate", "stale", "close", "newer-close"} {
		f, files, ds := filterBaseline(t)
		defer f.e.end(nil)
		c := newFilterDocsCursor(f, "tag", "a")
		n := *filterCursorNext(t, c).Need
		switch mode {
		case "wrong":
			n.Token++
		case "duplicate", "stale":
			filterCursorReject(t, c.supply(context.Background(), n, files[n.Desc.Path()], nil) != nil, "supply failed")
			if mode == "stale" {
				filterCursorNext(t, c)
			}
		case "newer-close":
			f.e.end(nil)
			f.e.begin()
			fallthrough
		case "close":
			owner := f.e.request
			c.close()
			c.close()
			filterCursorClosed(t, c)
			filterCursorReject(t, f.e.request != owner || f.e.pending == nil, "close ended outer/newer request")
		}
		owner := f.e.request
		err := c.supply(context.Background(), n, files[n.Desc.Path()], nil)
		boundaryError(t, err, CodeInconsistent, ds[0].Path())
		filterCursorTerminal(t, c, n, err)
		filterCursorReject(t, f.e.request != owner || f.e.pending == nil, "failure ended request")
	}
}
func TestFilterCursorIdentityAndCancellation(t *testing.T) {
	for _, mode := range []string{"replace", "request", "transition", "dataOwner", "cancel-cache", "cancel-supply", "supply-request", "supply-transition", "supply-dataOwner"} {
		f, files, ds := filterBaseline(t)
		defer f.e.end(nil)
		f.e.opt.CacheBytes = 0
		f.ids[format.FilterKey("tag", "a")] = map[uint32]bool{7: true}
		supply := len(mode) >= 7 && mode[:7] == "supply-" || mode == "cancel-supply"
		value := "a"
		if supply {
			value = "z"
		}
		c := newFilterDocsCursor(f, "tag", value)
		var n recordNeed
		if supply {
			n = *filterCursorNext(t, c).Need
		}
		mutate := func() {
			switch mode {
			case "replace", "request", "supply-request":
				f.e.end(nil)
				f.e.begin()
			case "transition", "supply-transition":
				f.e.markTransition()
			case "dataOwner", "supply-dataOwner":
				f.e.dataOwner = &dataState{live: true}
			}
		}
		ctx := context.Context(reviewContext(1, mutate))
		if mode == "replace" {
			mutate()
			ctx = context.Background()
		}
		if mode == "cancel-cache" || mode == "cancel-supply" {
			base, cancel := context.WithCancel(context.Background())
			cancel()
			ctx = base
		}
		var err error
		if supply {
			err = c.supply(ctx, n, files[n.Desc.Path()], nil)
		} else {
			var s filterStep
			s, err = c.next(ctx)
			filterCursorReject(t, s.IDs != nil || s.Pass || s.Done || s.Need != nil, "stale output")
		}
		code := CodeInconsistent
		if mode == "cancel-cache" || mode == "cancel-supply" {
			code = CodeFetch
			filterCursorReject(t, !errors.Is(err, context.Canceled), "lost cancellation")
		}
		boundaryError(t, err, code, ds[0].Path())
		filterCursorTerminal(t, c, n, err)
		filterCursorReject(t, f.e.request == nil || f.e.pending == nil || len(f.e.pending) != 0, "identity/cancellation admitted data or ended request")
	}
}
func TestFilterCursorNativeFinalLeafCancellation(t *testing.T) {
	f, _, ds := filterBaseline(t)
	defer f.e.end(nil)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &routeCancelCheckpoint{Context: base, cancel: cancel}
	fetcher := &routeCancelFetcher{MapFetcher: f.e.fetcher.(*MapFetcher), ctx: ctx, path: ds[3].Path()}
	f.e.fetcher = fetcher
	ids, err := f.docs(ctx, "tag", "c")
	filterCursorReject(t, base.Err() != context.Canceled || err != nil || !reflect.DeepEqual(ids, map[uint32]bool{7: true, 0xffffffff: true}), "unexpected result or paths")
	filterCursorReject(t, !reflect.DeepEqual(fetcher.Requests, []string{ds[0].Path(), ds[3].Path()}), "native route paths")
}
