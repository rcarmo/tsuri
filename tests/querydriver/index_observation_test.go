package querydriver

import (
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"os"
	"strings"
	"testing"
)

func indexObservationFixture() indexObservation {
	queries := make([]indexQueryObservation, 10)
	for i := range queries {
		queries[i] = indexQueryObservation{want: indexVector{Query: string(rune('a' + i)), Profile: "en", Results: []indexHit{{URL: "/a/", Score: 1, Positions: []uint32{1}}}}, actual: []indexHit{{URL: "/a/", Score: 1, Positions: []uint32{1}}}, total: 1}
	}
	return indexObservation{first: map[string][]byte{"head.json": []byte("head"), "object": []byte("stored")}, second: map[string][]byte{"head.json": []byte("head"), "object": []byte("stored")}, again: map[string][]byte{"head.json": []byte("head"), "object": []byte("stored")}, expected: []string{"head.json", "object"}, written: []string{"head.json", "object"}, verified: []string{"head.json", "object"}, headUnchanged: true, queries: queries, termsLeaves: 3, requests: []string{"terms"}, route: []string{"terms"}, response: search.Response{Total: 1, Results: []search.Result{{DocID: 0}}}, data: search.Result{DocID: 0, URL: "/boats/"}, fragment: &format.Fragment{DocID: 0, URL: "/boats/", Text: "boats"}}
}
func TestIndexFixtureContracts(t *testing.T) {
	w := &indexWorld{root: "../.."}
	defer func() {
		if w.tmp != "" {
			os.RemoveAll(w.tmp)
		}
	}()
	steps := []func() error{func() error { return w.corpus("testdata/fixtures/index/corpus.json") }, w.buildTwice, w.identical, w.reachable, func() error { return w.reviewedQueries("testdata/fixtures/index/expected.json") }, w.locality, w.dataFetchesFragment}
	for _, step := range steps {
		if e := step(); e != nil {
			t.Fatal(e)
		}
	}
}

func TestIndexReviewedMismatches(t *testing.T) {
	cases := []struct {
		name, id      string
		check         func(indexObservation) error
		valid, mutate func(*indexObservation)
	}{
		{"different-bytes", "A-SC026-001", checkIndexIdentical, nil, func(o *indexObservation) { o.second["object"] = []byte("changed") }},
		{"empty-builds", "A-SC026-001", checkIndexIdentical, nil, func(o *indexObservation) { o.first = nil; o.second = nil }},
		{"missing-written", "A-SC026-002", checkIndexClosure, nil, func(o *indexObservation) { o.written = o.written[:1] }},
		{"orphan", "A-SC026-002", checkIndexClosure, nil, func(o *indexObservation) { o.written = append(o.written, "orphan") }},
		{"verify-closure", "A-SC026-002", checkIndexClosure, nil, func(o *indexObservation) { o.verified = o.verified[:1] }},
		{"rewritten-head", "A-SC026-002", checkIndexClosure, nil, func(o *indexObservation) { o.headUnchanged = false }},
		{"changed-reexport", "A-SC026-002", checkIndexClosure, nil, func(o *indexObservation) { o.again["object"] = []byte("changed") }},
		{"wrong-score", "A-SC026-003", checkIndexQueries, nil, func(o *indexObservation) { o.queries[0].actual[0].Score = 2 }},
		{"wrong-position", "A-SC026-003", checkIndexQueries, nil, func(o *indexObservation) { o.queries[0].actual[0].Positions = []uint32{2} }},
		{"wrong-url", "A-SC026-003", checkIndexQueries, nil, func(o *indexObservation) { o.queries[0].actual[0].URL = "/other/" }},
		{"wrong-total", "A-SC026-003", checkIndexQueries, nil, func(o *indexObservation) { o.queries[0].total = 0 }},
		{"missing-vector", "A-SC026-003", checkIndexQueries, nil, func(o *indexObservation) { o.queries = o.queries[:9] }},
		{"duplicate-vector", "A-SC026-003", checkIndexQueries, nil, func(o *indexObservation) { o.queries[1].want = o.queries[0].want }},
		{"eager-values", "A-SC026-004", checkIndexQueryRoute, nil, func(o *indexObservation) { o.requests = append(o.requests, "values") }},
		{"missing-term-route", "A-SC026-004", checkIndexQueryRoute, nil, func(o *indexObservation) { o.requests = nil }},
		{"repeated-read", "A-SC026-004", checkIndexQueryRoute, nil, func(o *indexObservation) { o.requests = append(o.requests, "terms") }},
		{"no-routing-proof", "A-SC026-004", checkIndexQueryRoute, nil, func(o *indexObservation) { o.termsLeaves = 1 }},
		{"eager-term-data", "A-SC026-005", checkIndexDataRoute, func(o *indexObservation) {
			o.route = []string{"stats", "values", "fragment"}
			o.requests = []string{"stats", "values", "fragment"}
		}, func(o *indexObservation) { o.requests = append(o.requests, "terms") }},
		{"wrong-fragment", "A-SC026-005", checkIndexDataRoute, func(o *indexObservation) {
			o.route = []string{"stats", "values", "fragment"}
			o.requests = []string{"stats", "values", "fragment"}
		}, func(o *indexObservation) { o.fragment.DocID = 1 }},
		{"wrong-resolved-url", "A-SC026-005", checkIndexDataRoute, func(o *indexObservation) {
			o.route = []string{"stats", "values", "fragment"}
			o.requests = []string{"stats", "values", "fragment"}
		}, func(o *indexObservation) { o.data.URL = "/other/" }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			o := indexObservationFixture()
			if tt.valid != nil {
				tt.valid(&o)
			}
			if e := tt.check(o); e != nil {
				t.Fatal("valid observation:", e)
			}
			tt.mutate(&o)
			if e := tt.check(o); e == nil || !strings.Contains(e.Error(), tt.id) {
				t.Fatalf("mismatch accepted or unnamed: %v", e)
			}
		})
	}
}
