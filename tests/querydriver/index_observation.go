package querydriver

import (
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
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

func checkIndexIdentical(o indexObservation) error  { return nil }
func checkIndexClosure(o indexObservation) error    { return nil }
func checkIndexQueries(o indexObservation) error    { return nil }
func checkIndexQueryRoute(o indexObservation) error { return nil }
func checkIndexDataRoute(o indexObservation) error  { return nil }
