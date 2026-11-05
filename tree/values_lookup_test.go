package tree

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestValuesLookupValidatedWindow(t *testing.T) {
	ctx := context.Background()
	_, fragment, err := format.Encode(format.Fragment{URL: "/a"})
	if err != nil {
		t.Fatal(err)
	}
	c := Collection{Role: format.RoleValues, Context: format.Context{Profile: "en"}}
	items := make([]Item, 2000)
	for i := range items {
		items[i], err = c.Item(format.ValueRow{DocDelta: uint32(i * 3), URL: fmt.Sprintf("/%d", i), Fragment: fragment})
		if err != nil {
			t.Fatal(err)
		}
	}
	b, err := Build(ctx, c, items)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	source := objectSource(b.Objects)
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { reads++; return source(ctx, d) }
	lookup, err := NewValuesLookup(ctx, fetch, c, b.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{0, 3, 6, 9, 12} {
		got, ok, err := lookup.Lookup(ctx, id)
		if err != nil || !ok || got.DocDelta != id || got.URL != fmt.Sprintf("/%d", id/3) {
			t.Fatalf("id %d: %+v %v %v", id, got, ok, err)
		}
	}
	if reads != 1 {
		t.Fatalf("repeated lookups read %d objects", reads)
	}
	if _, ok, err := lookup.Lookup(ctx, 1); err != nil || ok {
		t.Fatal("gap is not absent", err)
	}
	if _, ok, err := lookup.Lookup(ctx, 6000); err != nil || ok {
		t.Fatal("outside root is not absent", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := lookup.Lookup(cancelled, 0); err != context.Canceled {
		t.Fatal("cached cancellation ignored", err)
	}
	root := b.Root
	root.Entries = append([]format.Entry(nil), root.Entries...)
	root.Entries[0].Count++
	forged, err := NewValuesLookup(ctx, fetch, c, root)
	if err == nil {
		_, _, err = forged.Lookup(ctx, 0)
	}
	if err == nil {
		t.Fatal("forged count accepted")
	}
	c.Context.Profile = "pt"
	forged, err = NewValuesLookup(ctx, fetch, c, b.Root)
	if err == nil {
		_, _, err = forged.Lookup(ctx, 0)
	}
	if err == nil {
		t.Fatal("wrong profile accepted")
	}
}
