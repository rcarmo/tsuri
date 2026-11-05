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
	return Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
}
func keyItems(t *testing.T, n int) []Item {
	t.Helper()
	c := keyCollection()
	rows := make([]Item, n)
	for i := range rows {
		r, e := c.Item(format.KeyRow{SourceKey: fmt.Sprintf("k%08d-", i) + strings.Repeat("x", 120), DocID: uint32(i)})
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
	if _, found, e := Lookup(testContext, counted, c, built.Root, format.TextKey("z")); e != nil || found || fetched != 0 {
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
	digest := format.Digest(strings.Repeat("a", 64))
	fragment := format.Descriptor{Kind: format.KindFragment, Digest: digest, StoredSize: 100, DecodedSize: 200}
	for _, role := range []format.Role{1, 2, 3, 4, 5, 6, 7, 64, 65, 66} {
		t.Run(fmt.Sprint(role), func(t *testing.T) {
			c := Collection{Role: role, Context: format.Context{Private: role >= 64, Analyser: format.Analyser, Profile: "en", Field: "body", Key: "term", Value: "fish"}, FieldCount: 3, SortType: 1}
			if role == format.RoleTerms {
				c.Context.Field = ""
			}
			var items []Item
			for i := 0; i < 500; i++ {
				id := uint32(i * 2)
				key := fmt.Sprintf("k%05d", i)
				posting := format.Posting{DocDelta: id, WordCount: 5, Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0, 2}}}}
				var v any
				switch role {
				case format.RoleTerms:
					v = format.Term{Key: key, Field: "body", DF: 1, Body: format.PostingBody{Postings: []format.Posting{posting}}}
				case format.RolePostings:
					v = posting
				case format.RoleFilters:
					v = format.Membership{Field: "tag", Value: key, Count: 1, Body: format.MemberBody{Docs: []uint32{id}}}
				case format.RoleMembers:
					v = id
				case format.RoleStats:
					v = format.StatRow{DocDelta: id, Fields: []format.FieldWords{{Field: 0, Words: uint32(i)}, {Field: 1, Words: 2}}}
				case format.RoleValues:
					v = format.ValueRow{DocDelta: id, URL: "/" + key, Fragment: fragment}
				case format.RoleSorts:
					v = format.SortRow{DocDelta: id, Value: key}
				case format.RoleDocs:
					v = format.DocRecord{DocID: id, SourceKey: key, Fingerprint: digest, Profile: "en", URL: "/" + key, FieldKeys: []format.FieldKeys{{Field: "body", Keys: []string{key}}, {Field: "title"}}, Fragment: fragment}
				case format.RoleKeys:
					v = format.KeyRow{SourceKey: key, DocID: id}
				case format.RoleIntervals:
					v = format.IntervalRow{Digest: format.Digest(fmt.Sprintf("%064x", i)), Intervals: []format.Interval{{Added: 1}}}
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
			for _, entry := range built.Root.Entries {
				found, err := HasReference(testContext, nil, c, built.Root, built.Root.Level-1, entry)
				if err != nil || !found {
					t.Fatal("embedded reference differs for collection role", role, err)
				}
			}
			for _, index := range []int{0, 251, 499} {
				item, found, e := Lookup(testContext, objectSource(built.Objects), c, built.Root, items[index].Key())
				if e != nil || !found || !bytes.Equal(item.CBOR(), items[index].CBOR()) {
					t.Fatalf("row round trip %d: %v %v", index, found, e)
				}
			}
			edited, e := Edit(testContext, objectSource(built.Objects), c, built.Root, []Mutation{{Key: items[100].Key()}, {Key: items[101].Key()}, {Key: items[251].Key(), Item: &items[251]}})
			if e != nil {
				t.Fatal(e)
			}
			remaining := append(append([]Item(nil), items[:100]...), items[102:]...)
			full, e := Build(testContext, c, remaining)
			if e != nil || !sameRoot(edited.Root, full.Root) {
				t.Fatal("role edit differs from full build", e)
			}
			if role == format.RoleStats {
				var count, words uint64
				for _, entry := range built.Root.Entries {
					count += entry.Aggregate[0]
					words += entry.Aggregate[1]
				}
				if count != 500 || words != 499*500/2 {
					t.Fatalf("stats aggregate count=%d words=%d", count, words)
				}
			}
		})
	}
}
