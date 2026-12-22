package querydriver

import (
	"fmt"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"math"
	"reflect"
	"slices"
)

type indexHit struct {
	URL       string   `json:"url"`
	Score     float64  `json:"score"`
	Positions []uint32 `json:"positions"`
}
type indexVector struct {
	Query   string     `json:"query"`
	Profile string     `json:"profile"`
	Results []indexHit `json:"results"`
}
type indexQueryObservation struct {
	want   indexVector
	actual []indexHit
	total  int
	err    error
}
type indexObservation struct {
	first, second, again        map[string][]byte
	expected, written, verified []string
	headUnchanged               bool
	queries                     []indexQueryObservation
	termsLeaves                 int
	requests, route             []string
	response                    search.Response
	data                        search.Result
	fragment                    *format.Fragment
	err                         error
}

func indexPathsEqual(a, b []string) bool {
	a = slices.Clone(a)
	b = slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
func checkIndexIdentical(o indexObservation) error {
	if len(o.first) < 2 || len(o.first["head.json"]) == 0 || !reflect.DeepEqual(o.first, o.second) {
		return fmt.Errorf("A-SC026-001 canonical builds differ or are empty")
	}
	return nil
}
func checkIndexClosure(o indexObservation) error {
	if len(o.expected) < 2 || !slices.Contains(o.expected, "head.json") || !indexPathsEqual(o.expected, o.written) || !indexPathsEqual(o.expected, o.verified) || !o.headUnchanged || !reflect.DeepEqual(o.first, o.again) {
		return fmt.Errorf("A-SC026-002 closure or identical-export mismatch: expected=%v written=%v verified=%v sameHead=%v", o.expected, o.written, o.verified, o.headUnchanged)
	}
	return nil
}
func checkIndexQueries(o indexObservation) error {
	if len(o.queries) != 10 {
		return fmt.Errorf("A-SC026-003 observed %d reviewed requests, want ten", len(o.queries))
	}
	seen := map[string]bool{}
	for _, q := range o.queries {
		key := q.want.Profile + "\x00" + q.want.Query
		if seen[key] || q.err != nil || q.total != len(q.want.Results) || len(q.actual) != len(q.want.Results) {
			return fmt.Errorf("A-SC026-003 incomplete/repeated request %q: %+v", key, q)
		}
		seen[key] = true
		for i, want := range q.want.Results {
			got := q.actual[i]
			if got.URL != want.URL || !slices.Equal(got.Positions, want.Positions) || math.IsNaN(got.Score) || math.IsInf(got.Score, 0) || got.Score <= 0 || math.Abs(got.Score-want.Score) > 1e-9*math.Max(math.Abs(got.Score), math.Abs(want.Score)) {
				return fmt.Errorf("A-SC026-003 request%q result%d: got%+v want%+v", key, i, got, want)
			}
		}
	}
	return nil
}
func checkIndexQueryRoute(o indexObservation) error {
	if o.err != nil || o.termsLeaves < 3 || len(o.route) < 1 || !indexPathsEqual(o.requests, o.route) || o.response.Total != 1 || len(o.response.Results) != 1 || o.response.Results[0].DocID != 0 {
		return fmt.Errorf("A-SC026-004 routed query mismatch: leaves=%d requests=%v route=%v response=%+v error=%v", o.termsLeaves, o.requests, o.route, o.response, o.err)
	}
	return nil
}
func checkIndexDataRoute(o indexObservation) error {
	if o.err != nil || (len(o.route) < 1 || len(o.route) > 4) || !indexPathsEqual(o.requests, o.route) || o.data.DocID != 0 || o.data.URL != "/boats/" || o.fragment == nil || o.fragment.DocID != 0 || o.fragment.URL != "/boats/" || o.fragment.Text != "boats" {
		return fmt.Errorf("A-SC026-005 routed data mismatch: requests=%v route=%v data=%+v fragment=%+v error=%v", o.requests, o.route, o.data, o.fragment, o.err)
	}
	return nil
}
