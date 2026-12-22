package tree

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestSC071VariableSizedRows(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	c := Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en"}}
	makeTerm := func(key string, size int) Item {
		item, e := c.Item(format.Term{Key: key, Field: "body", DF: 1, Body: format.PostingBody{Postings: []format.Posting{{DocDelta: 9999, WordCount: 1, Surfaces: []string{strings.Repeat("a", size)}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}})
		if e != nil {
			t.Fatal(e)
		}
		return item
	}
	var items []Item
	for i := 0; i < 700; i++ {
		items = append(items, makeTerm(fmt.Sprintf("t%04d", i), 20+i*97%1800))
	}
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	root, objects := built.Root, built.Objects
	for iteration := 0; iteration < 45; iteration++ {
		index := (iteration * 137) % len(items)
		key, _, _ := strings.Cut(items[index].Key().Text, "\x00")
		size := 10
		if iteration%2 == 0 {
			size = 22000
		}
		row := makeTerm(key, size)
		changes := []Mutation{{Key: row.Key(), Item: &row}}
		items[index] = row
		// The adjacent deletion can change a maximum-size cut immediately before
		// the edited item, including when it is the first row of an old chunk.
		if iteration%3 == 0 && index > 0 {
			changes = append(changes, Mutation{Key: items[index-1].Key()})
			items = append(items[:index-1:index-1], items[index:]...)
		}
		sort.Slice(changes, func(i, j int) bool { return format.Compare(changes[i].Key, changes[j].Key) < 0 })
		edited, e := Edit(testContext, objectSource(objects), c, root, changes)
		if e != nil {
			t.Fatalf("iteration %d: %v", iteration, e)
		}
		full, e := Build(testContext, c, items)
		if e != nil || !sameRoot(edited.Root, full.Root) {
			t.Fatalf("iteration %d: size-dependent edit is not canonical: %v", iteration, e)
		}
		objects = append(objects, edited.Objects...)
		root = edited.Root
	}
}
func TestSC071RootCollapse(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	c := keyCollection()
	items := keyItems(t, 8000)
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	changes := make([]Mutation, len(items)-8)
	for i := range changes {
		changes[i] = Mutation{Key: items[i].Key()}
	}
	edited, e := Edit(testContext, objectSource(built.Objects), c, built.Root, changes)
	if e != nil {
		t.Fatal(e)
	}
	full, e := Build(testContext, c, items[len(items)-8:])
	if e != nil || !sameRoot(edited.Root, full.Root) || edited.Root.Level != 1 {
		t.Fatalf("root did not collapse canonically: %+v %v", edited.Root, e)
	}
	delta, e := Diff(testContext, unionSource(built.Objects, edited.Objects), c, built.Root, edited.Root)
	if e != nil || !reflect.DeepEqual(delta, deltaOracle(built.Objects, full.Objects)) {
		t.Fatal("height-changing diff", e)
	}
}
func TestSC070ContextAndShape(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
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
	if testing.Short() {
		t.Skip("full suite")
	}
	c := Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 2}
	row := format.StatRow{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 7}, {Field: 1, Words: 1}}}
	item, e := c.Item(row)
	if e != nil {
		t.Fatal(e)
	}
	row.Fields[0].Words = 1000
	data := item.CBOR()
	data[0] ^= 255
	aggregate := item.Aggregate()
	aggregate[1] = 1000
	v, e := c.Value(item)
	if e != nil || v.(format.StatRow).Fields[0].Words != 7 || item.Aggregate()[1] != 7 {
		t.Fatal("item retained caller-owned memory", e)
	}
}
