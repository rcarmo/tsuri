package search

import (
	"math"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestForwardPrefixPackedStorage(t *testing.T) {
	tp := &format.TermPostings{Surfaces: []string{"heron"}}
	for i := 0; i < 10000; i++ {
		tp.Docs = append(tp.Docs, format.DocPosting{DocDelta: 3, Runs: []format.Run{{Weight: 24, Positions: []uint32{0, 2}}}})
	}
	allocs := testing.AllocsPerRun(3, func() {
		h := hits{}
		addPrefixHits(tp, "her", false, h)
		if len(h) != 10000 || len(h[30000]) != 2 || h[30000][1].position != 2 || math.Abs(h[30000][1].value-14.4) > 1e-12 {
			t.Fatal("forward prefix membership, positions or factor changed")
		}
	})
	t.Logf("forward prefix allocations=%g", allocs)
	if allocs > 11000 {
		t.Fatalf("A-SC029-070 forward prefix allocations%g;want<=11000", allocs)
	}
	h := hits{}
	addPrefixHits(tp, "her", false, h)
	h[3][0].value = 99
	if math.Abs(h[6][0].value-14.4) > 1e-12 || cap(h[3]) != 2 {
		t.Fatal("forward prefix storage exposes neighbouring document")
	}
	addPrefixHits(tp, "her", false, h)
	if len(h[3]) != 2 || h[3][0].value != 99 || math.Abs(h[6][0].value-14.4) > 1e-12 {
		t.Fatal("repeated prefix reset or duplicated positions")
	}
	inverse := hits{}
	addPrefixHits(tp, "heronry", true, inverse)
	if len(inverse) != 0 {
		t.Fatal("inverse prefix invented nonmatching documents")
	}
}

func TestPrefixSurfaceFactorReuse(t *testing.T) {
	tp := &format.TermPostings{Key: "her", Surfaces: []string{"héron", "heronry", "tern"}}
	for i := 0; i < 10000; i++ {
		tp.Docs = append(tp.Docs, format.DocPosting{DocDelta: 3, Runs: []format.Run{
			{Surface: 0, Weight: 24, Positions: []uint32{0}},
			{Surface: 1, Weight: 48, Flags: format.VariantFlag, Positions: []uint32{1}},
			{Surface: 2, Weight: 24, Positions: []uint32{2}},
		}})
	}
	allocs := testing.AllocsPerRun(3, func() {
		h := hits{}
		addPrefixHits(tp, "her", false, h)
		if len(h) != 10000 || len(h[30000]) != 3 {
			t.Fatal("mixed prefix membership changed")
		}
	})
	t.Logf("surface factor allocations=%g", allocs)
	if allocs > 250 {
		t.Fatalf("A-SC029-071 surface factors allocations%g;want<=250", allocs)
	}
	forward := hits{}
	addPrefixHits(tp, "her", false, forward)
	want := []float64{24 * (3.0 / 5.0), 48 * (3.0 / 7.0) * 0.5, 24}
	for i, value := range want {
		if got := forward[3][i]; got.position != uint32(i) || math.Abs(got.value-value) > 1e-12 || got.variant != (i == 1) {
			t.Fatalf("mixed surface %d: %+v want%g", i, got, value)
		}
	}
	inverse := hits{}
	addPrefixHits(tp, "hero", true, inverse)
	if len(inverse) != 10000 || len(inverse[3]) != 2 || math.Abs(inverse[3][0].value-19.2) > 1e-12 || math.Abs(inverse[3][1].value-48*(4.0/7.0)*0.5) > 1e-12 {
		t.Fatal("inverse surface eligibility or factor changed")
	}
}

func TestPackedPositionStorageIsolation(t *testing.T) {
	tp := &format.TermPostings{Docs: []format.DocPosting{
		{DocDelta: 7, Runs: []format.Run{{Positions: []uint32{0, 2}}}},
		{DocDelta: ^uint32(0) - 7, Runs: []format.Run{{Positions: []uint32{1, 3}}}},
	}}
	h := hits{}
	reserveTermPositions(tp, h)
	h.add(7, 0, hit{value: 24})
	h.add(7, 2, hit{value: 48})
	h.add(^uint32(0), 1, hit{value: 12})
	h.add(^uint32(0), 4, hit{value: 24})
	if cap(h[7]) != 2 || cap(h[^uint32(0)]) != 2 {
		t.Fatal("shared capacity", h)
	}
	h.add(7, 1, hit{value: 99})
	if x, ok := h[^uint32(0)].lookup(1); !ok || x.value != 12 {
		t.Fatal("expanded doc overwrote neighbour", h)
	}
	h[7][0].value = 1
	if x, _ := h[^uint32(0)].lookup(1); x.value != 12 {
		t.Fatal("mutation overwrote neighbour")
	}
	reserveTermPositions(tp, h)
	if len(h[7]) != 3 || len(h[^uint32(0)]) != 2 {
		t.Fatal("existing storage reset")
	}
}
