package tree

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestSC070CollectionContext(t *testing.T) {
	c := Collection{Role: format.RolePostings, Context: format.Context{Profile: "en", Field: "0", Key: "x"}}
	posting := format.DocPosting{Runs: []format.DocRun{{Positions: []uint32{0}, Surface: ""}}}
	if _, e := c.Item(posting); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("surface outside chunk dictionary accepted: %v", e)
	}
	row, e := c.pack(posting)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Build(testContext, c, []Item{row}); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("invalid posting escaped build validation: %v", e)
	}
	ctx, cancel := context.WithCancel(testContext)
	cancel()
	if _, e = Build(ctx, keyCollection(), nil); !errors.Is(e, context.Canceled) {
		t.Fatal("cancelled build", e)
	}
	good, e := Build(testContext, keyCollection(), keyItems(t, 3))
	if e != nil {
		t.Fatal(e)
	}
	failure := errors.New("failed object fetch")
	fetch := func(context.Context, format.Descriptor) ([]byte, error) { return nil, failure }
	if _, found, e := Lookup(testContext, fetch, keyCollection(), good.Root, keyItems(t, 3)[0].Key()); found || !errors.Is(e, failure) {
		t.Fatal("fetch failure did not abort lookup", e)
	}
}
