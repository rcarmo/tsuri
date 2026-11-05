package tree

import (
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestItemTypedValidationAllocations(t *testing.T) {
	c := Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	posting := format.Posting{WordCount: 300, Surfaces: make([]string, 300), Runs: make([]format.Run, 300)}
	for i := range posting.Runs {
		posting.Surfaces[i] = fmt.Sprintf("word%03d", i)
		posting.Runs[i] = format.Run{Weight: 24, Surface: uint32(i), Positions: []uint32{uint32(i)}}
	}
	term := format.Term{Key: "key", DF: 1, Body: format.PostingBody{Postings: []format.Posting{posting}}}
	allocs := testing.AllocsPerRun(30, func() {
		if _, err := c.Item(term); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("allocations = %.0f", allocs)
	if allocs > 500 {
		t.Fatalf("item allocations = %.0f, want <= 500", allocs)
	}
	invalid := term
	invalid.DF = 2
	if _, err := c.Item(invalid); err == nil {
		t.Fatal("invalid term accepted")
	}
}

func TestItemInactiveBodyRejected(t *testing.T) {
	c := Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en", Field: "body"}}
	term := format.Term{Key: "key", DF: 1, Body: format.PostingBody{Postings: []format.Posting{{WordCount: 1, Surfaces: []string{"key"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}, Root: format.Root{Role: format.RolePostings}}}
	if _, err := c.Item(term); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("inactive root: %v", err)
	}
}

func TestItemRejectsOversizedNestedArray(t *testing.T) {
	c := Collection{Role: format.RolePostings, Context: format.Context{Profile: "en", Field: "body", Key: "key"}}
	const n = 131073
	posting := format.Posting{WordCount: n, Surfaces: []string{"key"}, Runs: []format.Run{{Weight: 24, Positions: make([]uint32, n)}}}
	for i := 1; i < n; i++ {
		posting.Runs[0].Positions[i] = 1
	}
	if _, err := c.Item(posting); err == nil {
		t.Fatal("oversized nested array accepted")
	}
}
