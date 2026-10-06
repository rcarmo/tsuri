package search

import (
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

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
