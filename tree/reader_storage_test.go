package tree

import (
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestCheckedLeafAvoidsRowEncoding(t *testing.T) {
	leaf := format.TermLeaf{Analyser: format.Analyser, Profile: "en"}
	for i := 0; i < 500; i++ {
		leaf.Terms = append(leaf.Terms, format.Term{Key: fmt.Sprintf("word%04d", i), Field: "body", DF: 1, Body: format.PostingBody{Postings: []format.Posting{{DocDelta: 7, WordCount: 1, Surfaces: []string{"word"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}})
	}
	raw, d, err := format.Encode(leaf)
	if err != nil {
		t.Fatal(err)
	}
	c := Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en"}}
	checked, err := format.DecodeRecord(raw, d, c.Context)
	if err != nil {
		t.Fatal(err)
	}
	entry := format.Entry{Low: leaf.Terms[0].TreeKey(), High: leaf.Terms[len(leaf.Terms)-1].TreeKey(), Child: d, Count: uint32(len(leaf.Terms))}
	n := testing.AllocsPerRun(3, func() {
		if err := CheckChild(c, entry, 0, checked); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("checked leaf %.0f allocs", n)
	if n > 8 {
		t.Fatalf("checked leaf encodes/copies rows: %.0f allocations; want <=8", n)
	}
}
