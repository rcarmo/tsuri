package search

import (
	"math"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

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
	// Each field N=2, avgdl=2, df=1. body tf1=>ln2; title tf2=>ln2*1.375.
	body := format.FieldRoot{Name: "body", Documents: 2, TotalWords: 4}
	title := format.FieldRoot{Name: "title", Documents: 2, TotalWords: 4}
	a := [][]fieldClauseMatch{
		{{Field: body, Units: []hits{{1: {{position: 0, value: 24}}, 2: {{position: 0, value: 24}}}}, Words: map[uint32]uint32{1: 2, 2: 2}}},
		{{Field: title, Units: []hits{{1: {{position: 0, value: 48}}}}, Words: map[uint32]uint32{1: 2}}},
	}
	got := rankFieldClauses(a)
	if len(got) != 1 {
		t.Fatalf("A-SC029-021 conjunction: %+v", got)
	}
	// First clause df2 => ln(1.2); second df1 => ln2*1.375.
	want := math.Log(1.2) + math.Log(2)*1.375
	r := got[1]
	if math.Abs(r.Score-want) > 1e-12 {
		t.Fatalf("A-SC029-021 score %.15f want %.15f", r.Score, want)
	}
	if len(r.Locations) != 2 || r.Locations[0].Field != "body" || r.Locations[1].Field != "title" || len(r.Locations[0].Positions) != 1 || r.Locations[0].Positions[0] != 0 || r.Locations[1].Positions[0] != 0 || r.Locations[1].Weights[0] != 48 {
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
