package search

import (
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func fieldPageCostFixture(n int) [][]fieldClauseMatch {
	fields := []fieldClauseMatch{}
	for _, name := range []string{"body", "title"} {
		unit := hits{}
		words := map[uint32]uint32{}
		for i := 0; i < n; i++ {
			id := uint32(i)
			unit[id] = positionHits{{position: 0, value: 24}}
			words[id] = 1
		}
		fields = append(fields, fieldClauseMatch{Field: format.FieldRoot{Name: name, Documents: uint32(n), TotalWords: uint64(n)}, Units: []hits{unit}, Words: words})
	}
	return [][]fieldClauseMatch{fields}
}

func fieldPageCostRun(clauses [][]fieldClauseMatch, eager bool) []Result {
	work := rankFieldWork(clauses)
	selector := newPageSelector(&Page{Limit: 20}, nil, nil, len(work))
	for id, d := range work {
		r := Result{DocID: id, Score: d.score}
		if eager {
			d.materialise(&r)
		}
		selector.offer(r)
	}
	if !eager {
		for i := range selector.items {
			work[selector.items[i].DocID].materialise(&selector.items[i])
		}
	}
	return selector.items
}

func TestFieldPageAllocationCost(t *testing.T) {
	clauses := fieldPageCostFixture(10000)
	eager := testing.AllocsPerRun(3, func() { fieldPageCostRun(clauses, true) })
	selected := testing.AllocsPerRun(3, func() { fieldPageCostRun(clauses, false) })
	t.Logf("A-SC029-029 10k matches/page20: eager %.0f allocations; selected %.0f allocations", eager, selected)
	if eager-selected < 7*(10000-20)-100 {
		t.Fatalf("field paging saves only %.0f allocations", eager-selected)
	}
	for _, r := range fieldPageCostRun(clauses, false) {
		if r.DocID >= 20 || len(r.Locations) != 2 || len(r.Positions) != 1 {
			t.Fatalf("ties/locations: %+v", r)
		}
	}
}

func TestFieldRankSingleClauseBorrowsScratchCost(t *testing.T) {
	clauses := fieldPageCostFixture(10000)
	allocations := testing.AllocsPerRun(3, func() { rankFieldWork(clauses) })
	if allocations > 11000 {
		t.Fatalf("A-SC029-042 single-clause field rank uses %.0f allocations, want <=11000", allocations)
	}
}

func TestFieldClauseTrackingStorage(t *testing.T) {
	clauses := fieldPageCostFixture(10000)
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			work := rankFieldWork(clauses)
			if len(work) != 10000 {
				b.Fatal("clause tracking lost documents")
			}
			for _, d := range work {
				if d.clauses != 1 || len(d.fields) != 2 || len(d.fields[0].positions) != 1 || len(d.fields[1].positions) != 1 {
					b.Fatal("clause tracking lost a field or counted it twice")
				}
			}
		}
	})
	t.Logf("clause tracking bytes=%d allocs=%d ns=%d", result.AllocedBytesPerOp(), result.AllocsPerOp(), result.NsPerOp())
	if result.AllocedBytesPerOp() > 4000000 {
		t.Fatalf("A-SC029-067 clause tracking allocated%d;want<=4000000B", result.AllocedBytesPerOp())
	}
}

func TestFieldSingleUnitDirectStorage(t *testing.T) {
	clauses := fieldPageCostFixture(10000)
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			work := rankFieldWork(clauses)
			if len(work) != 10000 || work[9999].clauses != 1 || work[9999].score <= 0 {
				b.Fatal("single-unit field matches changed")
			}
		}
	})
	t.Logf("direct field rank bytes=%d allocs=%d ns=%d", result.AllocedBytesPerOp(), result.AllocsPerOp(), result.NsPerOp())
	if result.AllocedBytesPerOp() > 2500000 {
		t.Fatalf("A-SC029-068 single-unit field rank allocated%d;want<=2500000B", result.AllocedBytesPerOp())
	}
}

func BenchmarkFieldPageLocations10k(b *testing.B) {
	clauses := fieldPageCostFixture(10000)
	for _, tc := range []struct {
		name  string
		eager bool
	}{{"eager", true}, {"selected", false}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				fieldPageCostRun(clauses, tc.eager)
			}
		})
	}
}
