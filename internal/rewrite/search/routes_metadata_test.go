package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func TestRouteInvalidPrefixesAndPrivateRoles(t *testing.T) {
	ctx := context.Background()
	e, f, _ := objectFixture(t)
	for _, tc := range []struct {
		name string
		c    tree.Collection
		root format.Root
		span routeSpan
		code format.Code
	}{
		{"invalid utf8", tree.Collection{Role: format.RoleTerms}, format.Root{Role: format.RoleTerms}, routeSpan{Prefix: string([]byte{255})}, format.CodeInvalid},
		{"nul", tree.Collection{Role: format.RoleTerms}, format.Root{Role: format.RoleTerms}, routeSpan{Prefix: "a\x00b"}, format.CodeInvalid},
		{"prefix and bounds", tree.Collection{Role: format.RoleTerms}, format.Root{Role: format.RoleTerms}, routeSpan{Prefix: "word", Low: textKey("word")}, format.CodeInvalid},
		{"filter prefix", tree.Collection{Role: format.RoleFilters}, format.Root{Role: format.RoleFilters}, routeSpan{Prefix: "tag"}, format.CodeInvalid},
		{"private role", tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}, format.Root{Role: format.RoleKeys}, routeSpan{}, format.CodeDescriptor},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.requests = nil
			q := e.beginRequest()
			r, err := newRoute(ctx, q, tc.c, tc.root, tc.span)
			if r != nil || CodeOf(err) != tc.code || q.live || len(f.requests) != 0 {
				t.Fatalf("cursor=%v err=%v requests=%v", r, err, f.requests)
			}
		})
	}
}

func TestRouteCopiesAggregateMetadata(t *testing.T) {
	ctx := context.Background()
	e, f, _ := objectFixture(t)
	c := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 2}
	item, err := c.Item(format.StatRow{DocDelta: 7, Fields: []format.FieldWords{{Field: 0, Words: 3}, {Field: 1, Words: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := tree.Build(ctx, c, []tree.Item{item})
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range b.Objects {
		f.files[object.Descriptor.Path()] = object.Stored
	}
	q := e.beginRequest()
	r, err := newRoute(ctx, q, c, b.Root, routeSpan{})
	if err != nil {
		t.Fatal(err)
	}
	b.Root.Entries[0].Aggregate[1]++
	step, err := r.runNext(ctx)
	if err != nil || step.Leaf == nil {
		t.Fatalf("caller aggregate mutation altered route: %v", err)
	}
	step, err = r.runNext(ctx)
	if err != nil || !step.Done {
		t.Fatal("route not finished", err)
	}
	r.Close()
	r.Close()
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
}
