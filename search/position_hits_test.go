package search

import (
	"reflect"
	"testing"
	"unsafe"
)

func TestPositionHitStorageSize(t *testing.T) {
	if n := unsafe.Sizeof(positionHit{}); n > 16 {
		t.Fatalf("counted position uses %d bytes, want at most 16", n)
	}
}

func TestPositionHitsMerge(t *testing.T) {
	h := positionHits{}
	for _, x := range []positionHit{{position: 7, variant: true, value: 100}, {position: 2, value: 24}, {position: 7, value: 12}, {position: 2, value: 48}, {position: 0, value: 1}, {position: ^uint32(0), value: 3}} {
		h = h.insert(x.position, x.counted(), false)
	}
	want := positionHits{{position: 0, value: 1}, {position: 2, value: 48}, {position: 7, value: 12}, {position: ^uint32(0), value: 3}}
	if !reflect.DeepEqual(h, want) {
		t.Fatalf("%+v want %+v", h, want)
	}
	if _, ok := h.lookup(3); ok {
		t.Fatal("gap matched")
	}
	h = h.insert(7, hit{variant: true, value: 200}, true)
	if x, ok := h.lookup(7); !ok || x.value != 200 {
		t.Fatal(x, ok)
	}
}

func TestPhrasePackedOutputStorage(t *testing.T) {
	all := []hits{{}, {}}
	for id := uint32(0); id < 10000; id++ {
		all[0][id*3] = positionHits{{position: 0, value: 24}, {position: 1, value: 48}}
		all[1][id*3] = positionHits{{position: 1, value: 12, variant: true}, {position: 2, value: 24}}
	}
	allocs := testing.AllocsPerRun(3, func() {
		out := phraseUnits(all)
		if len(out[0]) != 10000 || len(out[1][29997]) != 2 {
			t.Fatal("overlapping phrase matches changed")
		}
	})
	t.Logf("phrase output allocations=%g", allocs)
	if allocs > 500 {
		t.Fatalf("A-SC029-072 phrase output allocations%g;want<=500", allocs)
	}
	out := phraseUnits(all)
	if !reflect.DeepEqual(out[0][0], all[0][0]) || !reflect.DeepEqual(out[1][0], all[1][0]) || cap(out[0][0]) != 2 {
		t.Fatal("phrase output positions, variants or capacity changed")
	}
	out[0][0][0].value = 99
	if all[0][0][0].value != 24 || out[0][3][0].value != 24 || out[1][0][0].value != 12 {
		t.Fatal("phrase output aliases source, neighbour or another unit")
	}
	for _, unit := range phraseUnits([]hits{all[0], {}}) {
		if len(unit) != 0 {
			t.Fatal("absent phrase unit matched")
		}
	}
}

func BenchmarkPhrasePackedOutput10k(b *testing.B) {
	all := []hits{{}, {}}
	for id := uint32(0); id < 10000; id++ {
		all[0][id] = positionHits{{position: 0, value: 24}, {position: 1, value: 48}}
		all[1][id] = positionHits{{position: 1, value: 12}, {position: 2, value: 24}}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := phraseUnits(all)
		if len(out[0]) != 10000 || len(out[1][9999]) != 2 {
			b.Fatal("phrase output changed")
		}
	}
}

func TestPhrasePositionOverflow(t *testing.T) {
	all := []hits{{7: {{position: ^uint32(0), value: 24}}}, {7: {{position: 0, value: 24}}}}
	for _, unit := range phraseUnits(all) {
		if len(unit) != 0 {
			t.Fatal("wrapped position matched phrase", unit)
		}
	}
}
