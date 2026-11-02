package tree

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestSC070StreamingWalk(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 5000)
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	source := objectSource(built.Objects)
	seen := 0
	if e = Walk(testContext, source, c, built.Root, nil, func(item Item) (bool, error) {
		if !bytes.Equal(item.CBOR(), items[seen].CBOR()) {
			t.Fatal("walk out of order")
		}
		seen++
		return true, nil
	}); e != nil || seen != len(items) {
		t.Fatalf("walk: %d %v", seen, e)
	}
	leafReads := 0
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Kind != format.KindNode {
			leafReads++
		}
		return source(ctx, d)
	}
	lower := items[2500].Key()
	seen = 0
	if e = Walk(testContext, fetch, c, built.Root, &lower, func(item Item) (bool, error) {
		if !bytes.Equal(item.CBOR(), items[2500].CBOR()) {
			t.Fatal("walk ignored lower bound")
		}
		seen++
		return false, nil
	}); e != nil || seen != 1 || leafReads != 1 {
		t.Fatalf("stopped walk: seen=%d leaf reads=%d %v", seen, leafReads, e)
	}
	failVisit := errors.New("visitor failed")
	if e = Walk(testContext, source, c, built.Root, nil, func(Item) (bool, error) { return false, failVisit }); !errors.Is(e, failVisit) {
		t.Fatal("visitor error lost", e)
	}
	count, aggregate, e := Totals(built.Root)
	if e != nil || count != 5000 || len(aggregate) != 0 {
		t.Fatal("root totals", count, aggregate, e)
	}
}
