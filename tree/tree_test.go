package tree

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

var testContext = context.Background()

func keyCollection() Collection {
	return Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}
}
func keyItems(t *testing.T, n int) []Item {
	t.Helper()
	c := keyCollection()
	rows := make([]Item, n)
	for i := range rows {
		r, e := c.Item(format.Membership{
			Field: "tag",
			Value: fmt.Sprintf("k%08d-", i) + strings.Repeat("x", 200),
			Count: 1,
			Body:  format.MemberBody{Docs: []uint32{uint32(i)}},
		})
		if e != nil {
			t.Fatal(e)
		}
		rows[i] = r
	}
	return rows
}
func objectSource(objects []Object) Fetch {
	m := map[format.Digest]Object{}
	for _, o := range objects {
		m[o.Descriptor.Digest] = o
	}
	return func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		o, ok := m[d.Digest]
		if !ok {
			return nil, fmt.Errorf("missing %s", d.Digest)
		}
		return bytes.Clone(o.Stored), nil
	}
}
func TestSC070BuildRouteVerify(t *testing.T) {
	c := keyCollection()
	rows := keyItems(t, 5000)
	built, e := Build(testContext, c, rows)
	if e != nil {
		t.Fatal(e)
	}
	if built.Root.Level < 2 {
		t.Fatal("fixture must exercise internal nodes")
	}
	source := objectSource(built.Objects)
	if e = Verify(testContext, source, c, built.Root); e != nil {
		t.Fatal(e)
	}
	for _, i := range []int{0, 4999, 2499} {
		item, found, e := Lookup(testContext, source, c, built.Root, rows[i].Key())
		if e != nil || !found || !bytes.Equal(item.CBOR(), rows[i].CBOR()) {
			t.Fatalf("lookup %d: %v %v", i, found, e)
		}
	}
	fetched := 0
	counted := func(ctx context.Context, d format.Descriptor) ([]byte, error) { fetched++; return source(ctx, d) }
	if _, found, e := Lookup(testContext, counted, c, built.Root, format.TextKey("tag\x00z")); e != nil || found || fetched != 0 {
		t.Fatalf("outside range fetched objects: %v %v %d", found, e, fetched)
	}
	repeated, e := Build(testContext, c, append([]Item(nil), rows...))
	if e != nil || !reflect.DeepEqual(built, repeated) {
		t.Fatal("build depends on input allocation", e)
	}
	empty, e := Build(testContext, c, nil)
	if e != nil || empty.Root.Level != 0 || len(empty.Root.Entries) != 0 || len(empty.Objects) != 0 {
		t.Fatal("empty collection", empty, e)
	}
	wrong := built.Root
	wrong.Entries = append([]format.Entry(nil), wrong.Entries...)
	wrong.Entries[0].Count++
	if _, _, e = Lookup(testContext, source, c, wrong, rows[0].Key()); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("unchecked parent count: %v", e)
	}
}
func TestSC070AllCollections(t *testing.T) {
	for _, role := range []format.Role{format.RoleTerms, format.RolePostings, format.RoleFilters, format.RoleMembers, format.RoleSorts, format.RolePages} {
		t.Run(fmt.Sprint(role), func(t *testing.T) {
			c := Collection{Role: role, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "0", Key: "term", Value: "fish"}, SortType: 1}
			if role == format.RoleTerms {
				c.Context.Field = ""
			}
			var items []Item
			for i := 0; i < 500; i++ {
				id := uint32(i * 2)
				key := fmt.Sprintf("k%05d", i)
				posting := format.DocPosting{DocID: id, Runs: []format.DocRun{{Weight: 24, Surface: "term", Positions: []uint32{0, 2}}}}
				var v any
				switch role {
				case format.RoleTerms:
					v = format.Term{Key: key, Field: 0, DF: 1, Body: format.PostingBody{Postings: []format.Posting{{DocDelta: 0, Runs: []format.Run{{Weight: 24, Positions: []uint32{0, 2}}}}}}}
				case format.RolePostings:
					v = posting
				case format.RoleFilters:
					v = format.Membership{Field: "tag", Value: key, Count: 1, Body: format.MemberBody{Docs: []uint32{0}}}
				case format.RoleMembers:
					v = id
				case format.RoleSorts:
					v = format.SortRow{DocDelta: id, Value: fmt.Sprint(i)}
				case format.RolePages:
					v = format.PageRow{DocDelta: id, Digest: format.Digest(strings.Repeat("a", 64)), StoredSize: 100, DecodedSize: 200}
				}
				item, e := c.Item(v)
				if e != nil {
					t.Fatal(e)
				}
				items = append(items, item)
			}
			built, e := Build(testContext, c, items)
			if e != nil {
				t.Fatal(e)
			}
			if e = Verify(testContext, objectSource(built.Objects), c, built.Root); e != nil {
				t.Fatal(e)
			}
			for _, i := range []int{0, 250, 499} {
				item, found, e := Lookup(testContext, objectSource(built.Objects), c, built.Root, items[i].Key())
				if e != nil || !found {
					t.Fatalf("lookup %d: %v %v", i, found, e)
				}
				got, e := c.Value(item)
				if e != nil {
					t.Fatal(e)
				}
				want, _ := c.Value(items[i])
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("value %d: got %+v want %+v", i, got, want)
				}
			}
		})
	}
}
