package tree

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestSC070ContextAndShape(t *testing.T) {
	c := keyCollection()
	rows := keyItems(t, 3)
	b := builder{ctx: testContext, collection: c, objects: map[format.Digest]Object{}}
	var entries []format.Entry
	for _, row := range rows {
		chunk, e := b.leaves([]Item{row})
		if e != nil {
			t.Fatal(e)
		}
		entries = append(entries, chunk...)
	}
	root := format.Root{Role: c.Role, Level: 1, Entries: entries}
	source := objectSource(objectsSorted(b.objects))
	if e := Verify(testContext, source, c, root); format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("noncanonical cuts accepted: %v", e)
	}
	reads := 0
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { reads++; return source(ctx, d) }
	if _, found, e := Lookup(testContext, fetch, c, root, format.TextKey(rows[0].Key().Text+"-gap")); found || e != nil || reads != 0 {
		t.Fatalf("gap fetched %d objects: %v", reads, e)
	}
	conflict := cloneRoot(root)
	conflict.Entries[1].Child = conflict.Entries[0].Child
	conflict.Entries[1].Child.StoredSize++
	if e := Verify(testContext, source, c, conflict); format.CodeOf(e) != format.CodeDescriptor {
		t.Fatalf("descriptor conflict accepted: %v", e)
	}
	tooDeep := cloneRoot(root)
	tooDeep.Level = 8
	reads = 0
	if _, _, e := Lookup(testContext, fetch, c, tooDeep, rows[0].Key()); format.CodeOf(e) != format.CodeInvalid || reads != 0 {
		t.Fatalf("excess depth fetched %d objects: %v", reads, e)
	}
	if _, e := sumAggregates([][]uint64{{math.MaxUint64, 0}, {1, 0}}); format.CodeOf(e) != format.CodeOverflow {
		t.Fatalf("aggregate overflow: %v", e)
	}
}

func TestSC070ItemOwnership(t *testing.T) {
	c := Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 2}
	row := format.StatRow{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 7}, {Field: 1, Words: 1}}}
	item, e := c.Item(row)
	if e != nil {
		t.Fatal(e)
	}
	row.Fields[0].Words = 999
	v, e := c.Value(item)
	if e != nil || v.(format.StatRow).Fields[0].Words != 7 {
		t.Fatalf("caller mutation changed item: %+v %v", v, e)
	}
	item.CBOR()[0] ^= 0xff
	v, e = c.Value(item)
	if e != nil || v.(format.StatRow).Fields[0].Words != 7 {
		t.Fatalf("borrowed CBOR mutated item: %+v %v", v, e)
	}
	item.Aggregate()[0] = 999
	if item.Aggregate()[0] != 1 {
		t.Fatal("borrowed aggregate mutated item")
	}
}

func cloneRoot(root format.Root) format.Root {
	out := root
	out.Entries = append([]format.Entry(nil), root.Entries...)
	for i := range out.Entries {
		out.Entries[i].Aggregate = append([]uint64(nil), root.Entries[i].Aggregate...)
	}
	return out
}

func layoutItem(t *testing.T, c Collection, index, revision int) Item {
	t.Helper()
	id := uint32(index * 13)
	key := fmt.Sprintf("k%06d", index)
	digest := format.Digest(strings.Repeat("a", 64))
	fragment := format.Descriptor{Kind: format.KindFragment, Digest: digest, StoredSize: 100, DecodedSize: 200}
	posting := format.Posting{DocDelta: id, WordCount: 300, Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(revision % 200)}}}}
	var value any
	switch c.Role {
	case format.RoleTerms:
		value = format.Term{Key: key, Field: "body", DF: 1, Body: format.PostingBody{Postings: []format.Posting{posting}}}
	case format.RolePostings:
		value = posting
	case format.RoleFilters:
		value = format.Membership{Field: "tag", Value: key, Count: 1, Body: format.MemberBody{Docs: []uint32{uint32(index + revision)}}}
	case format.RoleMembers:
		value = id
	case format.RoleStats:
		value = format.StatRow{DocDelta: id, Fields: []format.FieldWords{{Field: 0, Words: uint32(revision + index)}, {Field: 1, Words: 2}}}
	case format.RoleValues:
		value = format.ValueRow{DocDelta: id, URL: fmt.Sprintf("/%s/%d", key, revision), Fragment: fragment}
	case format.RoleSorts:
		value = format.SortRow{DocDelta: id, Value: fmt.Sprintf("%s-%d", key, revision)}
	case format.RoleDocs:
		value = format.DocRecord{DocID: id, SourceKey: key, Fingerprint: digest, Profile: "en", URL: fmt.Sprintf("/%s/%d", key, revision), FieldKeys: []format.FieldKeys{{Field: "body", Keys: []string{key}}, {Field: "title"}}, Fragment: fragment}
	case format.RoleKeys:
		value = format.KeyRow{SourceKey: key, DocID: uint32(index + revision)}
	case format.RoleIntervals:
		value = format.IntervalRow{Digest: format.Digest(fmt.Sprintf("%064x", index)), Intervals: []format.Interval{{Added: uint64(revision + 1)}}}
	default:
		t.Fatal("unsupported fixture role", c.Role)
	}
	item, err := c.Item(value)
	if err != nil {
		t.Fatal(err)
	}
	return item
}
