package index

import (
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestSingletonPagesOwnActiveFields(t *testing.T) {
	var arena singletonArena
	first, err := arena.posting(7, 300, analysis.Term{Key: "a", Surface: "a", Position: 2, Weight: 24, Origin: "body", Kind: analysis.KindWord})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		_, err := arena.posting(uint32(i+8), 300, analysis.Term{Surface: fmt.Sprint(i), Position: uint32(i % 300), Weight: 48, Origin: "heading", Kind: analysis.KindWord})
		if err != nil {
			t.Fatal(err)
		}
	}
	if first.DocDelta != 7 || first.Surfaces[0] != "a" || first.Runs[0].Weight != 24 || first.Runs[0].Positions[0] != 2 {
		t.Fatal("active posting aliases a reused slot")
	}
	arena.reset()
	term := analysis.Term{Surface: "next", Weight: 24, Origin: "body", Kind: analysis.KindWord}
	// The first page is reusable scratch only after its term has been encoded.
	n := testing.AllocsPerRun(30, func() {
		arena.reset()
		for range singletonPage {
			if _, err := arena.posting(0, 1, term); err != nil {
				t.Fatal(err)
			}
		}
	})
	if n != 0 {
		t.Fatalf("singleton scratch allocates %.0f times per reused page", n)
	}
	if len(arena.first) != singletonPage {
		t.Fatal("reusable scratch not bounded")
	}
}
