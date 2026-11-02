package tree

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func unionSource(groups ...[]Object) Fetch {
	var all []Object
	for _, objects := range groups {
		all = append(all, objects...)
	}
	return objectSource(all)
}
func deltaOracle(old, next []Object) Delta {
	a, b := map[format.Digest]format.Descriptor{}, map[format.Digest]format.Descriptor{}
	for _, o := range old {
		a[o.Descriptor.Digest] = o.Descriptor
	}
	for _, o := range next {
		b[o.Descriptor.Digest] = o.Descriptor
	}
	var d Delta
	for k, v := range a {
		if _, ok := b[k]; !ok {
			d.Removed = append(d.Removed, v)
		}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			d.Added = append(d.Added, v)
		}
	}
	sortDescriptors(d.Added)
	sortDescriptors(d.Removed)
	return d
}
func TestSC071EditMatchesFullBuild(t *testing.T) {
	c := keyCollection()
	initial := keyItems(t, 6000)
	built, e := Build(testContext, c, initial)
	if e != nil {
		t.Fatal(e)
	}
	current := initial
	root := built.Root
	objects := built.Objects
	rng := rand.New(rand.NewPCG(42, 27))
	for iteration := 0; iteration < 25; iteration++ {
		var changes []Mutation
		values := map[string]Item{}
		for _, row := range current {
			values[row.Key().Text] = row
		}
		for n := 0; n < 1+iteration%5; n++ {
			i := rng.IntN(len(initial))
			key := initial[i].Key()
			if _, already := values[key.Text]; iteration%3 == 0 || !already {
				item, e := c.Item(format.KeyRow{SourceKey: key.Text, DocID: uint32(9000 + iteration*10 + n)})
				if e != nil {
					t.Fatal(e)
				}
				changes = append(changes, Mutation{Key: key, Item: &item})
				values[key.Text] = item
			} else {
				changes = append(changes, Mutation{Key: key})
				delete(values, key.Text)
			}
		}
		// Include inserts before/after the stored range and between stored rows.
		if iteration%4 == 0 {
			for _, key := range []string{fmt.Sprintf("a%04d", iteration), fmt.Sprintf("z%04d", iteration), initial[iteration].Key().Text + "-insert"} {
				item, e := c.Item(format.KeyRow{SourceKey: key, DocID: uint32(iteration)})
				if e != nil {
					t.Fatal(e)
				}
				changes = append(changes, Mutation{Key: item.Key(), Item: &item})
				values[key] = item
			}
		}
		sort.Slice(changes, func(i, j int) bool { return format.Compare(changes[i].Key, changes[j].Key) < 0 })
		next := make([]Item, 0, len(values))
		for _, item := range values {
			next = append(next, item)
		}
		sort.Slice(next, func(i, j int) bool { return format.Compare(next[i].Key(), next[j].Key()) < 0 })
		edited, e := Edit(testContext, objectSource(objects), c, root, changes)
		if e != nil {
			t.Fatalf("iteration %d: %v", iteration, e)
		}
		full, e := Build(testContext, c, next)
		if e != nil {
			t.Fatal(e)
		}
		if !sameRoot(edited.Root, full.Root) {
			t.Fatalf("iteration %d: edit root differs from full build", iteration)
		}
		previous, e := Build(testContext, c, current)
		if e != nil {
			t.Fatal(e)
		}
		delta := deltaOracle(previous.Objects, full.Objects)
		if !reflect.DeepEqual(edited.Replaced, delta.Removed) {
			t.Fatalf("iteration %d: replaced set differs", iteration)
		}
		var added []format.Descriptor
		for _, o := range edited.Objects {
			added = append(added, o.Descriptor)
		}
		sortDescriptors(added)
		if !reflect.DeepEqual(added, delta.Added) {
			t.Fatalf("iteration %d: added set differs", iteration)
		}
		objects = append(objects, edited.Objects...)
		if e = Verify(testContext, objectSource(objects), c, edited.Root); e != nil {
			t.Fatalf("iteration %d: %v", iteration, e)
		}
		root, current = edited.Root, next
	}
}
func TestSC071NoOpAndDiffLocality(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 10000)
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	source := objectSource(built.Objects)
	fetched, leafReads := 0, 0
	counted := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		fetched++
		if d.Kind != format.KindNode {
			leafReads++
		}
		return source(ctx, d)
	}
	noop, e := Edit(testContext, counted, c, built.Root, nil)
	if e != nil || fetched != 0 || !sameRoot(noop.Root, built.Root) || len(noop.Objects) != 0 || len(noop.Replaced) != 0 {
		t.Fatalf("no-op fetched=%d result=%v error=%v", fetched, noop, e)
	}
	row, e := c.Item(format.KeyRow{SourceKey: items[5000].Key().Text, DocID: 1234567})
	if e != nil {
		t.Fatal(e)
	}
	edited, e := Edit(testContext, counted, c, built.Root, []Mutation{{Key: row.Key(), Item: &row}})
	if e != nil {
		t.Fatal(e)
	}
	if leafReads > 10 {
		t.Fatalf("point edit read %d leaves", leafReads)
	}
	t.Logf("point edit: %d object reads, %d leaf reads", fetched, leafReads)
	fetched, leafReads = 0, 0
	left, e := c.Item(format.KeyRow{SourceKey: items[1000].Key().Text, DocID: 999999})
	if e != nil {
		t.Fatal(e)
	}
	right, e := c.Item(format.KeyRow{SourceKey: items[9000].Key().Text, DocID: 999999})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Edit(testContext, counted, c, built.Root, []Mutation{{Key: left.Key(), Item: &left}, {Key: right.Key(), Item: &right}}); e != nil {
		t.Fatal(e)
	}
	if leafReads > 24 {
		t.Fatalf("separate edit windows read %d leaves", leafReads)
	}
	t.Logf("separate edit windows: %d object reads, %d leaf reads", fetched, leafReads)
	fetched, leafReads = 0, 0
	combined := unionSource(built.Objects, edited.Objects)
	diffFetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		fetched++
		if d.Kind != format.KindNode {
			leafReads++
		}
		return combined(ctx, d)
	}
	delta, e := Diff(testContext, diffFetch, c, built.Root, edited.Root)
	if e != nil {
		t.Fatal(e)
	}
	if len(delta.Added) == 0 || len(delta.Removed) == 0 || leafReads != 0 {
		t.Fatalf("structural diff decoded leaf payloads: %+v reads %d", delta, leafReads)
	}
	fetched = 0
	_, e = Diff(testContext, counted, c, built.Root, built.Root)
	if e != nil || fetched != 0 {
		t.Fatalf("identity diff fetched %d %v", fetched, e)
	}
}
func TestSC071DeleteAllAndGrow(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 1200)
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	changes := make([]Mutation, len(items))
	for i, item := range items {
		changes[i] = Mutation{Key: item.Key()}
	}
	empty, e := Edit(testContext, objectSource(built.Objects), c, built.Root, changes)
	if e != nil {
		t.Fatal(e)
	}
	if empty.Root.Level != 0 || len(empty.Objects) != 0 || len(empty.Replaced) != len(built.Objects) {
		t.Fatalf("delete all: root=%+v added=%d removed=%d", empty.Root, len(empty.Objects), len(empty.Replaced))
	}
	for i := range changes {
		changes[i].Item = &items[i]
	}
	grown, e := Edit(testContext, nil, c, empty.Root, changes)
	if e != nil || !sameRoot(grown.Root, built.Root) {
		t.Fatal("grow empty", e)
	}
	badItem := items[0]
	_, e = Edit(testContext, objectSource(built.Objects), c, built.Root, []Mutation{{Key: items[1].Key(), Item: &badItem}})
	if format.CodeOf(e) != format.CodeInvalid {
		t.Fatalf("mismatched mutation key: %v", e)
	}
}
func TestSC071StatsAggregateEdit(t *testing.T) {
	c := Collection{Role: format.RoleStats, Context: format.Context{Profile: "pt"}, FieldCount: 3}
	var items []Item
	for i := 0; i < 5000; i++ {
		row, e := c.Item(format.StatRow{DocDelta: uint32(i * 7), Fields: []format.FieldWords{{Field: 0, Words: 10}, {Field: 1, Words: 2}, {Field: 2, Words: 3}}})
		if e != nil {
			t.Fatal(e)
		}
		items = append(items, row)
	}
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	row, e := c.Item(format.StatRow{DocDelta: items[2500].Key().ID, Fields: []format.FieldWords{{Field: 0, Words: 9}, {Field: 1, Words: 0}}})
	if e != nil {
		t.Fatal(e)
	}
	edited, e := Edit(testContext, objectSource(built.Objects), c, built.Root, []Mutation{{Key: row.Key(), Item: &row}})
	if e != nil {
		t.Fatal(e)
	}
	items[2500] = row
	full, e := Build(testContext, c, items)
	if e != nil || !sameRoot(edited.Root, full.Root) {
		t.Fatal("aggregate edit differs", e)
	}
	for _, o := range edited.Objects {
		for _, f := range full.Objects {
			if o.Descriptor == f.Descriptor && !bytes.Equal(o.Stored, f.Stored) {
				t.Fatal("non-deterministic changed object")
			}
		}
	}
}
