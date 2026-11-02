package search

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"github.com/cucumber/godog"
)

func selectionFixture(t testing.TB) *queryFixture {
	t.Helper()
	ids := []uint32{0, 7, 99, sparseID}
	tags := [][]string{{"red", "blue"}, {"red"}, {"blue"}, {"green"}}
	nums := []string{"10", "2", "2", ""}
	names := []string{"z", "é", "a", ""}
	docs := make([]index.Document, 4)
	for i, id := range ids {
		docs[i] = queryDocument(t, id, "red blue", "", nil)
		sorts := map[string]analysis.SortValue{}
		if nums[i] != "" {
			sorts["number"] = analysis.SortValue{Type: "number", Value: nums[i]}
			sorts["name"] = analysis.SortValue{Type: "string", Value: names[i]}
		}
		docs[i].Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": tags[i], "group": {fmt.Sprint(i % 2)}}, Sorts: sorts}
	}
	return queryFixtureFor(t, docs, nil)
}
func TestSelectionPredicates(t *testing.T) {
	for _, cache := range []int64{-1, 1, 0} {
		f := selectionFixture(t)
		f.e.options.CacheBytes = cache
		base, err := f.e.Query(context.Background(), Request{Text: "red", Profile: "en"})
		if err != nil {
			t.Fatal(err)
		}
		tests := []struct {
			filters []Filter
			want    []uint32
		}{
			{[]Filter{{Field: "tag", Any: []string{"red", "missing"}}}, []uint32{0, 7}},
			{[]Filter{{Field: "tag", All: []string{"red", "blue", "red"}}}, []uint32{0}},
			{[]Filter{{Field: "tag", Any: []string{"red", "blue"}, None: []string{"blue"}}}, []uint32{7}},
			{[]Filter{{Field: "tag", All: []string{"missing"}}}, nil},
			{[]Filter{{Field: "absent", None: []string{"red"}}}, []uint32{0, 7, 99, sparseID}},
			{[]Filter{{Field: "tag", Any: []string{"red"}}, {Field: "group", All: []string{"1"}}}, []uint32{7}},
		}
		for _, tt := range tests {
			req := Request{Text: "red", Profile: "en", Filters: tt.filters}
			out, err := driveQuery(t, f.e.BeginQuery(req))
			if err != nil || !reflect.DeepEqual(queryIDs(out), tt.want) {
				t.Fatalf("%+v: %v want %v err %v", req, queryIDs(out), tt.want, err)
			}
			for _, r := range out.Results {
				for _, b := range base.Results {
					if r.DocID == b.DocID && !reflect.DeepEqual(r, b) {
						t.Fatal("filter changed text result")
					}
				}
			}
		}
		out, err := f.e.Query(context.Background(), Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"red"}}}})
		if err != nil || !reflect.DeepEqual(queryIDs(out), []uint32{0, 7}) {
			t.Fatalf("filter-only %v %v", queryIDs(out), err)
		}
		for _, r := range out.Results {
			if r.Score != 0 || len(r.Locations) != 0 || r.Reference().Generation == "" {
				t.Fatal("invalid filter-only result")
			}
		}
		out, err = f.e.Query(context.Background(), Request{Profile: "en", Filters: []Filter{{Field: "tag", None: []string{"red"}}}})
		if err != nil || out.Total != 0 {
			t.Fatal("negation selected index", out, err)
		}
	}
}
func TestSelectionSorts(t *testing.T) {
	tests := []struct {
		field string
		desc  bool
		want  []uint32
	}{
		{"number", false, []uint32{7, 99, 0, sparseID}}, {"number", true, []uint32{0, 7, 99, sparseID}},
		{"name", false, []uint32{99, 0, 7, sparseID}}, {"name", true, []uint32{7, 0, 99, sparseID}},
		{"absent", true, []uint32{0, 7, 99, sparseID}},
	}
	for _, tt := range tests {
		for _, cache := range []int64{-1, 1, 0} {
			f := selectionFixture(t)
			f.e.options.CacheBytes = cache
			for _, page := range []*Page{nil, {Offset: 1, Limit: 2}, {Offset: 9, Limit: 2}} {
				out, err := driveQuery(t, f.e.BeginQuery(Request{Text: "red", Profile: "en", Sort: &Sort{Field: tt.field, Descending: tt.desc}, Page: page}))
				want := tt.want
				if page != nil {
					start := min(page.Offset, len(want))
					want = want[start : start+min(page.Limit, len(want)-start)]
				}
				if err != nil || out.Total != 4 || len(out.Results) != len(want) || len(want) > 0 && !reflect.DeepEqual(queryIDs(out), want) {
					t.Fatalf("%+v page%+v got%v want%v err%v", tt, page, queryIDs(out), want, err)
				}
			}
		}
	}
}
func TestSelectionFacets(t *testing.T) {
	f := selectionFixture(t)
	out, err := driveQuery(t, f.e.BeginQuery(Request{Text: "red", Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"red"}}}, Facets: true, Page: &Page{Limit: 1}}))
	want := map[string]map[string]int{"tag": {"red": 2, "blue": 1, "green": 0}, "group": {"0": 1, "1": 1}}
	if err != nil || out.Total != 2 || len(out.Results) != 1 || !reflect.DeepEqual(out.Facets, want) {
		t.Fatalf("facets %+v %v", out, err)
	}
	values, err := f.e.FilterValues(context.Background(), "en")
	want["tag"]["blue"] = 2
	want["tag"]["green"] = 1
	want["group"]["0"] = 2
	want["group"]["1"] = 2
	if err != nil || !reflect.DeepEqual(values, want) {
		t.Fatalf("values %v want%v %v", values, want, err)
	}
	out.Facets["tag"]["red"] = 999
	again, err := f.e.FilterValues(context.Background(), "en")
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Fatal("facet aliases cached data")
	}
}
func TestSelectionOwnership(t *testing.T) {
	f := selectionFixture(t)
	ctx := context.Background()
	req := Request{Text: "red", Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"red"}}}, Sort: &Sort{Field: "number"}}
	c := f.e.BeginQuery(req)
	step, err := c.Next(ctx)
	if err != nil || step.Need == nil {
		t.Fatal("no suspension", err)
	}
	req.Filters[0].Any[0] = "green"
	req.Filters[0].Field = "absent"
	req.Sort.Field = "absent"
	out, err := driveQuery(t, c)
	if err != nil || !reflect.DeepEqual(queryIDs(out), []uint32{7, 0}) {
		t.Fatal("uncopied selection", queryIDs(out), err)
	}
	for _, bad := range []Request{{Profile: "en", Filters: []Filter{{Field: ""}}}, {Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{""}}}}, {Profile: "en", Sort: &Sort{Field: "bad\x00name"}}} {
		f.f.requests = nil
		out, err := f.e.Query(ctx, bad)
		if err == nil || out.Total != 0 || len(f.f.requests) != 0 {
			t.Fatalf("invalid selection accepted %+v %v", bad, err)
		}
	}
}
func TestSelectionScenarios(t *testing.T) {
	s := godog.TestSuite{Name: "selection", Options: &godog.Options{Format: "progress", Paths: []string{"specs/selection.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a profile with sparse IDs and overlapping filter values$`, func() {})
		sc.Step(`^native and suspended queries combine any, all and none predicates$`, func() {})
		sc.Step(`^only passing IDs have unchanged scores and owned positions$`, func() { TestSelectionPredicates(t) })
		sc.Step(`^positive filter-only queries have zero scores while negation alone selects nothing$`, func() { TestSelectionPredicates(t) })
		sc.Step(`^surviving candidates with numeric, string and missing sort values$`, func() {})
		sc.Step(`^ascending and descending queries select result pages$`, func() {})
		sc.Step(`^missing values follow present values and ties use ascending IDs$`, func() { TestSelectionSorts(t) })
		sc.Step(`^sort routing reads only intervals containing surviving IDs$`, func() { TestSelectionSortRoutes(t) })
		sc.Step(`^a filtered page requests facets and the profile lists filter values$`, func() {})
		sc.Step(`^facets include zero counts and count all filtered matches before the page$`, func() { TestSelectionFacets(t) })
		sc.Step(`^listing values does not fetch member chunks$`, func() { TestSelectionChunked(t) })
		sc.Step(`^a query suspended while loading membership and sort dependencies$`, func() {})
		sc.Step(`^predicates are mutated or a dependency fails or work is replaced$`, func() {})
		sc.Step(`^copied inputs survive and failed queries admit no pending objects$`, func() { TestSelectionOwnership(t); TestSelectionFailureOwnership(t) })
	}}
	if s.Run() != 0 {
		t.Fatal("selection scenarios failed")
	}
}
