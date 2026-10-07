package search

import (
	"context"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func BenchmarkRankSparseConjunction(b *testing.B) {
	first, second := hits{}, hits{}
	words := map[uint32]uint32{}
	for id := uint32(0); id < 10000; id++ {
		first[id] = positionHits{{position: 0, value: 24}}
		words[id] = 1
	}
	second[9999] = positionHits{{position: 0, value: 24}}
	units := []hits{first, second}
	lang := format.LanguageRoot{Documents: 10000, TotalWords: 10000}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(rank(units, lang, words)) != 1 {
			b.Fatal("wrong conjunction")
		}
	}
}

func TestRankSparseConjunctionStorage(t *testing.T) {
	first, second := hits{}, hits{}
	words := map[uint32]uint32{}
	for id := uint32(0); id < 10000; id++ {
		first[id] = positionHits{{position: 0, value: 24}}
		words[id] = 1
	}
	second[9999] = positionHits{{position: 0, value: 24}}
	units := []hits{first, second}
	lang := format.LanguageRoot{Documents: 10000, TotalWords: 10000}
	allocations := testing.AllocsPerRun(3, func() {
		got := rank(units, lang, words)
		if len(got) != 1 || got[9999] == nil {
			panic("wrong conjunction")
		}
	})
	if allocations > 100 {
		t.Fatalf("A-SC029-063 sparse conjunction allocations%.0f;want<=100", allocations)
	}
	got := rank(units, lang, words)
	want := math.Log(1+0.5/10000.5) + math.Log(1+9999.5/1.5)
	if math.Abs(got[9999].score-want) > 1e-12 {
		t.Fatal("document frequencies changed")
	}
	if first[9999][0].value != 24 || second[9999][0].value != 24 {
		t.Fatal("matching scratch changed")
	}
}

func TestRankPackedMultiUnitStorage(t *testing.T) {
	units := []hits{{}, {}}
	words := map[uint32]uint32{}
	for id := uint32(0); id < 10000; id++ {
		units[0][id*3] = positionHits{{position: 0, value: 24}, {position: 2, value: 48}}
		units[1][id*3] = positionHits{{position: 2, value: 168, variant: true}, {position: 3, value: 24}}
		words[id*3] = 4
	}
	lang := format.LanguageRoot{Documents: 10000, TotalWords: 40000}
	allocs := testing.AllocsPerRun(3, func() {
		got := rank(units, lang, words)
		if len(got) != 10000 || len(got[29997].positions) != 3 {
			t.Fatal("multi-unit intersection or overlap changed")
		}
	})
	t.Logf("multi-unit rank allocations=%g", allocs)
	if allocs > 250 {
		t.Fatalf("A-SC029-073 multi-unit rank allocations%g;want<=250", allocs)
	}
	got := rank(units, lang, words)
	idf := math.Log(1 + 0.5/10000.5)
	want := idf*3*2.2/4.2 + idf*8*2.2/9.2
	if math.Abs(got[0].score-want) > 1e-15 || got[0].positions[1].value != 168 || got[0].positions[2].position != 3 {
		t.Fatal("full-unit DF, score or max-weight merge changed")
	}
	got[0].positions[0].value = 99
	if got[3].positions[0].value != 24 || units[0][0][0].value != 24 {
		t.Fatal("multi-unit buffer aliases neighbour or input")
	}
}

func TestRankWorkingSet(t *testing.T) {
	const id = ^uint32(0)
	lang := format.LanguageRoot{Documents: 2, TotalWords: 8}
	words := map[uint32]uint32{id: 4, 7: 4}
	one := hits{id: {{position: 2, value: 24}, {position: 3, value: 48}}, 7: {{position: 0, value: 24}}}
	snapshot := hits{id: {{position: 2, value: 24}, {position: 3, value: 48}}, 7: {{position: 0, value: 24}}}
	got := rank([]hits{one}, lang, words)
	idf := math.Log(1 + 0.5/2.5)
	want := idf * 3 * 2.2 / 4.2
	if len(got) != 2 || math.Abs(got[id].score-want) > 1e-15 || !reflect.DeepEqual(got[id].positions, one[id]) {
		t.Fatalf("single unit: %+v", got)
	}
	// Different variant status must not suppress the maximum excerpt weight.
	two := hits{id: {{position: 2, variant: true, value: 168}, {position: 4, value: 24}}, 88: {{position: 0, value: 24}}}
	words[88] = 4
	got = rank([]hits{one, two}, lang, words)
	want += idf * 8 * 2.2 / 9.2
	if len(got) != 1 || math.Abs(got[id].score-want) > 1e-15 || got[id].positions[0].value != 168 || got[id].positions[1].value != 48 || got[id].positions[2].value != 24 {
		t.Fatalf("multiple units: %+v", got[id])
	}
	got[id].positions[0].value = 1
	if !reflect.DeepEqual(one, snapshot) || two[id][0].value != 168 {
		t.Fatal("multi-unit ranking mutated matching scratch")
	}
	if len(rank(nil, lang, words)) != 0 {
		t.Fatal("empty rank")
	}
}

func TestQueryDropsMatchingScratchBeforeValues(t *testing.T) {
	e, f := queryCursorFixture(t)
	c := newQueryCursor(e, Request{Text: "salmon", Profile: "en"}, false)
	resp := queryDrive(t, c, f)
	if c.units != nil || c.ranked != nil || c.ids != nil {
		t.Fatal("completed query retains matching or ranking scratch")
	}
	if len(resp.Results) != 3 {
		t.Fatalf("results: %+v", resp)
	}
	resp.Results[0].Positions[0] = 999
	again, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en"})
	if err != nil || again.Results[0].Positions[0] == 999 {
		t.Fatalf("public positions alias private scratch: %+v %v", again, err)
	}
}
