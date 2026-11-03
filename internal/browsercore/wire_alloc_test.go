package browsercore

import (
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func TestQueryWireReferenceIsolation(t *testing.T) {
	resp := queryFixture(2)
	v := Query(resp)
	resp.Results[0].Positions[0] = 90
	resp.Results[0].Weights[0] = 90
	a, b := &v.Results[0].Ref, &v.Results[1].Ref
	if a.Positions[0] != 0 || a.Weights[0] != 24 {
		t.Fatal("source mutation changed wire reference")
	}
	a.Positions[0] = 10
	a.Weights[0] = 10
	if resp.Results[0].Positions[0] != 90 || resp.Results[0].Weights[0] != 90 {
		t.Fatal("wire mutation changed source")
	}
	a.Positions = append(a.Positions, 99)
	a.Weights = append(a.Weights, 99)
	if b.Positions[0] != 0 || b.Weights[0] != 24 {
		t.Fatal("append corrupted next reference")
	}
	// Absent reference slices must remain JSON null, not [] after aggregation.
	empty := Query(search.Response{Results: []search.Result{{DocID: 1, URL: "/empty"}}})
	if empty.Results[0].Ref.Positions != nil || empty.Results[0].Ref.Weights != nil {
		t.Fatal("empty reference shape changed")
	}
}

func TestQueryWireAllocationCeiling(t *testing.T) {
	r := queryFixture(1000)
	n := testing.AllocsPerRun(20, func() { wireSink = Query(r) })
	// Hit array, position array, weight array, empty facets and boxed response.
	if n > 5 {
		t.Fatalf("query wire allocations = %.0f, want <= 5", n)
	}
}
