package search

import (
	"math"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestFieldCandidateRecordStorage(t *testing.T) {
	work := map[uint32]*fieldRankWork{}
	for id := uint32(0); id < 10000; id++ {
		work[id*3] = &fieldRankWork{score: float64(id + 1), fields: []fieldRankSlot{{name: "body", words: 4}}}
	}
	allocs := testing.AllocsPerRun(3, func() {
		got := fieldRankCandidates(work)
		if len(got) != 10000 || got[29997].score != 10000 || got[29997].bodyWords != 4 || got[29997].fieldWork != work[29997] {
			t.Fatal("candidate handoff changed score, length or field work")
		}
	})
	t.Logf("candidate handoff allocations=%g", allocs)
	if allocs > 100 {
		t.Fatalf("A-SC029-075 field candidate allocations%g;want<=100", allocs)
	}
	first, second := fieldRankCandidates(work), fieldRankCandidates(work)
	first[0].score = -1
	if first[3].score != 2 || second[0].score != 1 || work[0].score != 1 {
		t.Fatal("candidate record aliases neighbour, another handoff or ranking work")
	}
}

func TestFieldMultiUnitDirectStorage(t *testing.T) {
	units := []hits{{}, {}}
	words := map[uint32]uint32{}
	for id := uint32(0); id < 10000; id++ {
		units[0][id*3] = positionHits{{position: 0, value: 24}, {position: 2, value: 48}}
		units[1][id*3] = positionHits{{position: 2, value: 168, variant: true}, {position: 3, value: 24}}
		words[id*3] = 4
	}
	clauses := [][]fieldClauseMatch{{{Field: format.FieldRoot{Name: "body", Documents: 10000, TotalWords: 40000}, Units: units, Words: words}}}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			got := rankFieldWork(clauses)
			if len(got) != 10000 || len(got[29997].fields[0].positions) != 3 {
				b.Fatal("multi-unit field intersection changed")
			}
		}
	})
	t.Logf("direct multi-unit field bytes=%d allocs=%d ns=%d", result.AllocedBytesPerOp(), result.AllocsPerOp(), result.NsPerOp())
	if result.AllocedBytesPerOp() > 1900000 {
		t.Fatalf("A-SC029-074 multi-unit field allocated%d;want<=1900000B", result.AllocedBytesPerOp())
	}
	got := rankFieldWork(clauses)
	idf := math.Log(1 + 0.5/10000.5)
	want := idf*3*2.2/4.2 + idf*8*2.2/9.2
	if math.Abs(got[0].score-want) > 1e-15 || got[0].fields[0].positions[1].value != 168 {
		t.Fatal("multi-unit field DF, score or overlap weight changed")
	}
	got[0].fields[0].positions[0].value = 99
	if got[3].fields[0].positions[0].value != 24 || units[0][0][0].value != 24 {
		t.Fatal("multi-unit field output aliases neighbour or input")
	}
}

func TestFieldSparseCrossClauseStorage(t *testing.T) {
	first := hits{}
	words := map[uint32]uint32{}
	for id := uint32(0); id < 10000; id++ {
		first[id] = positionHits{{position: 0, value: 24}}
		words[id] = 1
	}
	second := hits{9999: {{position: 0, value: 48}}}
	clauses := [][]fieldClauseMatch{
		{{Field: format.FieldRoot{Name: "body", Documents: 10000, TotalWords: 10000}, Units: []hits{first}, Words: words}},
		{{Field: format.FieldRoot{Name: "title", Documents: 10000, TotalWords: 10000}, Units: []hits{second}, Words: words}},
	}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			got := rankFieldWork(clauses)
			if len(got) != 1 || got[9999] == nil {
				b.Fatal("cross-field conjunction changed")
			}
		}
	})
	t.Logf("sparse field rank bytes=%d allocs=%d ns=%d", result.AllocedBytesPerOp(), result.AllocsPerOp(), result.NsPerOp())
	if result.AllocedBytesPerOp() > 512<<10 {
		t.Fatalf("A-SC029-064 sparse field rank allocated%d;want<=512KiB", result.AllocedBytesPerOp())
	}
	got := rankFieldWork(clauses)[9999]
	want := math.Log(1+0.5/10000.5) + math.Log(1+9999.5/1.5)*2*2.2/3.2
	if math.Abs(got.score-want) > 1e-12 || len(got.locations()) != 2 {
		t.Fatal("field-local DF or cross-field locations changed")
	}
}

func TestFieldRankCrossClauseLocations(t *testing.T) {
	// Body: N=2, df=2, avgdl=4, dl=2, tf=1. Title:
	// N=4, df=1, avgdl=3, dl=6, tf=2. BM25 uses k1=1.2, b=0.75.
	body := format.FieldRoot{Name: "body", Documents: 2, TotalWords: 8}
	title := format.FieldRoot{Name: "title", Documents: 4, TotalWords: 12}
	a := [][]fieldClauseMatch{
		{{Field: body, Units: []hits{{1: {{position: 0, value: 24}}, 2: {{position: 0, value: 24}}}}, Words: map[uint32]uint32{1: 2, 2: 2}}},
		{{Field: title, Units: []hits{{1: {{position: 0, value: 48}}}}, Words: map[uint32]uint32{1: 6}}},
	}
	got := rankFieldClauses(a)
	if len(got) != 1 {
		t.Fatalf("A-SC029-021 conjunction: %+v", got)
	}
	want := math.Log(1.2)*2.2/1.75 + math.Log(10.0/3.0)*4.4/4.1
	r := got[1]
	if math.IsNaN(r.Score) || math.IsInf(r.Score, 0) || math.Abs(r.Score-want) > 1e-12 {
		t.Fatalf("A-SC029-021 score %.15f want %.15f", r.Score, want)
	}
	if len(r.Locations) != 2 || r.Locations[0].Field != "body" || r.Locations[1].Field != "title" || r.Locations[0].WordCount != 2 || r.Locations[1].WordCount != 6 || len(r.Locations[0].Positions) != 1 || r.Locations[0].Positions[0] != 0 || r.Locations[1].Positions[0] != 0 || r.Locations[1].Weights[0] != 48 {
		t.Fatalf("A-SC029-021 field positions: %+v", r.Locations)
	}
	r.Locations[0].Positions[0] = 9
	if a[0][0].Units[0][1][0].position != 0 {
		t.Fatal("field output aliases matcher")
	}
}

func TestFieldRankSparseSlotsSortedAndOwned(t *testing.T) {
	title := fieldClauseMatch{Field: format.FieldRoot{Name: "title", Documents: 2, TotalWords: 2}, Units: []hits{{7: {{position: 0, value: 48}}}}, Words: map[uint32]uint32{7: 1}}
	meta := fieldClauseMatch{Field: format.FieldRoot{Name: "meta:description", Documents: 1, TotalWords: 2}, Units: []hits{{7: {{position: 1, value: 24}}}}, Words: map[uint32]uint32{7: 2}}
	body := fieldClauseMatch{Field: format.FieldRoot{Name: "body", Documents: 2, TotalWords: 2}, Units: []hits{{9: {{position: 0, value: 24}}}}, Words: map[uint32]uint32{9: 1}}
	work := rankFieldWork([][]fieldClauseMatch{{title, body, meta}, {title, meta}})
	if len(work) != 1 || work[7] == nil {
		t.Fatalf("sparse conjunction: %+v", work)
	}
	var result Result
	work[7].materialise(&result)
	if len(result.Locations) != 2 || result.Locations[0].Field != "meta:description" || result.Locations[1].Field != "title" || len(result.Positions) != 0 {
		t.Fatalf("sparse locations: %+v", result)
	}
	result.Locations[0].Positions[0] = 99
	if meta.Units[0][7][0].position != 1 {
		t.Fatal("sparse result aliases hits")
	}
}

func TestFieldRankRepeatedClauseDeduplicatesLocalLocation(t *testing.T) {
	f := fieldClauseMatch{Field: format.FieldRoot{Name: "body", Documents: 1, TotalWords: 2}, Units: []hits{{1: {{position: 1, value: 24}}}}, Words: map[uint32]uint32{1: 2}}
	got := rankFieldClauses([][]fieldClauseMatch{{f}, {f}})[1]
	if len(got.Locations) != 1 || len(got.Locations[0].Positions) != 1 || got.Locations[0].Positions[0] != 1 || math.Abs(got.Score-2*math.Log(4.0/3.0)) > 1e-12 {
		t.Fatalf("A-SC029-022 repeated clause: %+v", got)
	}
	if f.Units[0][1][0].position != 1 || f.Units[0][1][0].value != 24 {
		t.Fatal("ranking mutated repeated-clause scratch")
	}
	if len(rankFieldClauses(nil)) != 0 || len(rankFieldClauses([][]fieldClauseMatch{{f}, {}})) != 0 {
		t.Fatal("empty clause returned matches")
	}
}
