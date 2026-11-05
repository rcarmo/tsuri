package tree

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func streamItems(items []Item) func() (Item, bool, error) {
	i := 0
	return func() (Item, bool, error) {
		if i == len(items) {
			return Item{}, false, nil
		}
		item := items[i]
		i++
		return item, true, nil
	}
}

func TestStreamAllRoles(t *testing.T) {
	for _, role := range []format.Role{1, 2, 3, 4, 5, 6, 7, 64, 65, 66} {
		t.Run(fmt.Sprint(role), func(t *testing.T) {
			c := Collection{Role: role, Context: format.Context{Private: role >= format.RoleDocs, Analyser: format.Analyser, Profile: "en", Field: "body", Key: "term", Value: "fish"}, FieldCount: 3, SortType: 1}
			if role == format.RoleTerms {
				c.Context.Field = ""
			}
			count := 600
			if role == format.RoleMembers {
				count = 6000
			}
			items := make([]Item, count)
			for i := range items {
				items[i] = layoutItem(t, c, i, 0)
			}
			for _, n := range []int{0, 1, count} {
				want, err := Build(testContext, c, items[:n])
				if err != nil {
					t.Fatal(err)
				}
				objects := map[format.Digest]Object{}
				root, err := BuildStream(testContext, c, streamItems(items[:n]), func(o Object) error {
					objects[o.Descriptor.Digest] = o
					return nil
				})
				if err != nil || !sameRoot(root, want.Root) {
					t.Fatalf("%d rows: root differs: %v", n, err)
				}
				expected := map[format.Digest]Object{}
				for _, o := range want.Objects {
					expected[o.Descriptor.Digest] = o
				}
				if !reflect.DeepEqual(objects, expected) {
					t.Fatalf("%d rows: object closure differs", n)
				}
				if err := Verify(testContext, objectSource(want.Objects), c, root); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestStreamEarlyEmission(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 4000)
	next := streamItems(items)
	read := 0
	first := -1
	_, err := BuildStream(testContext, c, func() (Item, bool, error) {
		item, ok, err := next()
		if ok {
			read++
		}
		return item, ok, err
	}, func(o Object) error {
		if first < 0 {
			first = read
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if first < 0 || first >= len(items) {
		t.Fatalf("first chunk emitted only after reading %d of %d rows", first, len(items))
	}
}

func TestStreamFailures(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 600)
	sentinel := errors.New("stream failure")
	for _, tc := range []struct {
		name string
		ctx  context.Context
		next func() (Item, bool, error)
		sink func(Object) error
		want error
		code format.Code
	}{
		{name: "duplicate", ctx: testContext, next: streamItems([]Item{items[0], items[0]}), code: format.CodeDuplicate},
		{name: "duplicate after chunk", ctx: testContext, next: streamItems(append(append([]Item{}, items...), items[len(items)-1])), code: format.CodeDuplicate},
		{name: "unordered", ctx: testContext, next: streamItems([]Item{items[1], items[0]}), code: format.CodeOrder},
		{name: "wrong role", ctx: testContext, next: streamItems([]Item{{role: format.RoleMembers, key: format.IDKey(0), data: []byte{1}}}), code: format.CodeInvalid},
		{name: "source", ctx: testContext, next: func() (Item, bool, error) { return Item{}, false, sentinel }, want: sentinel},
		{name: "sink", ctx: testContext, next: streamItems(items), sink: func(Object) error { return sentinel }, want: sentinel},
		{name: "cancelled", ctx: cancelledContext(), next: streamItems(items), want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := tc.sink
			if sink == nil {
				sink = func(Object) error { return nil }
			}
			root, err := BuildStream(tc.ctx, c, tc.next, sink)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || tc.code != "" && format.CodeOf(err) != tc.code {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(root, format.Root{}) {
				t.Fatalf("failure returned a root: %+v", root)
			}
		})
	}
}

func TestStreamCancellationDuringCallbacks(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 5000)
	for _, at := range []string{"source", "leaf sink", "node sink"} {
		t.Run(at, func(t *testing.T) {
			ctx, cancel := context.WithCancel(testContext)
			defer cancel()
			next := streamItems(items)
			root, err := BuildStream(ctx, c, func() (Item, bool, error) {
				item, ok, err := next()
				if at == "source" && !ok {
					cancel()
				}
				return item, ok, err
			}, func(object Object) error {
				if at == "leaf sink" && object.Descriptor.Kind == c.Role.LeafKind() || at == "node sink" && object.Descriptor.Kind == format.KindNode {
					cancel()
				}
				return nil
			})
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(root, format.Root{}) {
				t.Fatalf("cancellation returned root %+v and error %v", root, err)
			}
		})
	}
}

func cancelledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
