package tree

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestSC070CollectionContext(t *testing.T) {
	a := Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 3}
	b := a
	b.FieldCount = 2
	item, e := a.Item(format.StatRow{Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Build(testContext, b, []Item{item}); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("statistics width mismatch accepted: %v", e)
	}
	count := uint32(1)
	c := Collection{Role: format.RolePostings, Context: format.Context{Profile: "en", Field: "body", Key: "x", SurfaceCount: &count}}
	posting := format.Posting{WordCount: 1, Runs: []format.Run{{Positions: []uint32{0}, Surface: 1}}}
	if _, e = c.Item(posting); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("surface outside parent dictionary accepted: %v", e)
	}
	c.Context.SurfaceCount = nil
	row, e := c.Item(posting)
	if e != nil {
		t.Fatal(e)
	}
	c.Context.SurfaceCount = &count
	if _, e = Build(testContext, c, []Item{row}); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("moved posting escaped parent context: %v", e)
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
