package tree

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestVerifyCanonicalAllRoles(t *testing.T) {
	for _, role := range []format.Role{1, 2, 3, 4, 5, 6, 7, 64, 65, 66} {
		c := Collection{Role: role, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "title", Key: "key", Value: "value"}, FieldCount: 2}
		if role == format.RoleTerms {
			c.Context.Field = ""
		}
		if role >= 64 {
			c.Context.Private = true
		}
		items := make([]Item, 750)
		for i := range items {
			id := uint32(i * 1000000)
			key := fmt.Sprintf("k%06d", i)
			var value any
			posting := format.Posting{DocDelta: id, WordCount: 2, Surfaces: []string{"key"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}
			switch role {
			case format.RoleTerms:
				posting.DocDelta = 0
				value = format.Term{Key: key, Field: "body", DF: 1, Body: format.PostingBody{Postings: []format.Posting{posting}}}
			case format.RolePostings:
				value = posting
			case format.RoleFilters:
				value = format.Membership{Field: "tag", Value: key, Count: 1, Body: format.MemberBody{Docs: []uint32{0}}}
			case format.RoleMembers:
				value = id
			case format.RoleStats:
				value = format.StatRow{DocDelta: id, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}
			case format.RoleValues:
				value = format.ValueRow{DocDelta: id, URL: "/" + key, Fragment: format.Descriptor{Kind: format.KindFragment, Digest: format.Digest(fmt.Sprintf("%064x", i+1)), StoredSize: 100, DecodedSize: 120}}
			case format.RoleSorts:
				value = format.SortRow{DocDelta: id, Value: fmt.Sprint(i)}
			case format.RoleDocs:
				value = format.DocRecord{DocID: id, SourceKey: key, URL: "/" + key, Profile: "en", FieldKeys: []format.FieldKeys{{Field: "body"}, {Field: "title"}}, Fingerprint: format.Digest(fmt.Sprintf("%064x", i+1)), Fragment: format.Descriptor{Kind: format.KindFragment, Digest: format.Digest(fmt.Sprintf("%064x", i+1)), StoredSize: 100, DecodedSize: 120}}
			case format.RoleKeys:
				value = format.KeyRow{SourceKey: key, DocID: id}
			case format.RoleIntervals:
				value = format.IntervalRow{Digest: format.Digest(fmt.Sprintf("%064x", i+1)), Intervals: []format.Interval{{Added: 1}}}
			}
			var err error
			items[i], err = c.Item(value)
			if err != nil {
				t.Fatal(role, err)
			}
		}
		built, err := Build(context.Background(), c, items)
		if err != nil {
			t.Fatal(role, err)
		}
		count := 0
		err = VerifyCanonical(context.Background(), objectSource(built.Objects), c, built.Root, func(item Item) error {
			if !reflect.DeepEqual(item, items[count]) {
				t.Fatal("wrong absolute row", role, count)
			}
			count++
			return nil
		})
		if err != nil || count != len(items) {
			t.Fatal(role, count, err)
		}
	}
}
func TestVerifyCanonicalInternalCuts(t *testing.T) {
	c := keyCollection()
	items := make([]Item, 12000)
	for i := range items {
		item, e := c.Item(format.KeyRow{SourceKey: fmt.Sprintf("%06d-%s", i, strings.Repeat("x", 1200)), DocID: uint32(i)})
		if e != nil {
			t.Fatal(e)
		}
		items[i] = item
	}
	built, err := Build(context.Background(), c, items)
	if err != nil {
		t.Fatal(err)
	}
	if built.Root.Level < 3 {
		t.Fatal("fixture lacks multiple internal levels", built.Root.Level)
	}
	if err = VerifyCanonical(context.Background(), objectSource(built.Objects), c, built.Root, nil); err != nil {
		t.Fatal("valid tall tree", err)
	}
	// Recut the first two level-one nodes at a different boundary. All parent
	// metadata and leaf payloads stay valid; only canonical node cuts differ.
	records := map[format.Digest]format.Record{}
	b := builder{ctx: context.Background(), collection: c, objects: map[format.Digest]Object{}}
	for _, o := range built.Objects {
		b.objects[o.Descriptor.Digest] = o
		rec, e := format.DecodeRecord(o.Stored, o.Descriptor, c.Context)
		if e != nil {
			t.Fatal(e)
		}
		records[o.Descriptor.Digest] = rec
	}
	var levelOne []format.Entry
	var collect func([]format.Entry, uint8)
	collect = func(entries []format.Entry, level uint8) {
		if level == 1 {
			levelOne = append(levelOne, entries...)
			return
		}
		for _, e := range entries {
			collect(records[e.Child.Digest].(*format.Node).Entries, level-1)
		}
	}
	collect(built.Root.Entries, built.Root.Level-1)
	if len(levelOne) < 2 {
		t.Fatal("not enough internal nodes")
	}
	first := records[levelOne[0].Child.Digest].(*format.Node).Entries
	second := records[levelOne[1].Child.Digest].(*format.Node).Entries
	combined := append(append([]format.Entry(nil), first...), second...)
	split := len(first) - 1
	if split == 0 {
		split = 2
	}
	var changed []format.Entry
	for _, part := range [][]format.Entry{combined[:split], combined[split:]} {
		node := format.Node{Role: c.Role, Level: 1, Entries: part}
		d, e := b.emit(node)
		if e != nil {
			t.Fatal(e)
		}
		entry, e := nodeSummary(part, d)
		if e != nil {
			t.Fatal(e)
		}
		changed = append(changed, entry)
	}
	changed = append(changed, levelOne[2:]...)
	root, e := b.finish(2, changed)
	if e != nil {
		t.Fatal(e)
	}
	if err = VerifyCanonical(context.Background(), objectSource(objectsSorted(b.objects)), c, root, nil); err == nil {
		t.Fatal("accepted recut internal nodes")
	}
}
func TestVerifyCanonicalCancellationAndVisitor(t *testing.T) {
	c := keyCollection()
	built, e := Build(context.Background(), c, keyItems(t, 5000))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	count := 0
	err := VerifyCanonical(ctx, objectSource(built.Objects), c, built.Root, func(Item) error {
		count++
		if count == 5 {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || count != 5 {
		t.Fatal("cancellation ignored", count, err)
	}
	sentinel := errors.New("visitor failed")
	err = VerifyCanonical(context.Background(), objectSource(built.Objects), c, built.Root, func(Item) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatal("visitor failure lost", err)
	}
	if err = VerifyCanonical(context.Background(), objectSource(built.Objects), c, built.Root, nil); err != nil {
		t.Fatal("retry failed", err)
	}
}
func FuzzVerifyCanonical(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4}, uint8(20))
	f.Fuzz(func(t *testing.T, raw []byte, width uint8) {
		if len(raw) > 40 {
			raw = raw[:40]
		}
		c := keyCollection()
		items := make([]Item, len(raw)*6)
		for i := range items {
			v := byte(0)
			if len(raw) > 0 {
				v = raw[i%len(raw)]
			}
			item, e := c.Item(format.KeyRow{SourceKey: fmt.Sprintf("%06d-%s", i, strings.Repeat("x", int(width)+int(v))), DocID: uint32(i)})
			if e != nil {
				t.Fatal(e)
			}
			items[i] = item
		}
		built, e := Build(context.Background(), c, items)
		if e != nil {
			t.Fatal(e)
		}
		if err := VerifyCanonical(context.Background(), objectSource(built.Objects), c, built.Root, nil); err != nil {
			t.Fatalf("Build output rejected %v", err)
		}
	})
}
