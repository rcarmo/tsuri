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

func TestPhrasePositionOverflow(t *testing.T) {
	all := []hits{{7: {{position: ^uint32(0), value: 24}}}, {7: {{position: 0, value: 24}}}}
	for _, unit := range phraseUnits(all) {
		if len(unit) != 0 {
			t.Fatal("wrapped position matched phrase", unit)
		}
	}
}
