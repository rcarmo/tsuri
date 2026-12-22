package tree

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// layoutClosure follows only node descriptors. It neither uses Edit's delta nor
// rebuilds rows to discover what the returned root actually references.
func layoutClosure(fetch Fetch, c Collection, root format.Root) (map[format.Digest]Object, error) {
	objects := map[format.Digest]Object{}
	var visit func(format.Descriptor) error
	visit = func(d format.Descriptor) error {
		if old, ok := objects[d.Digest]; ok {
			if old.Descriptor != d {
				return fmt.Errorf("conflicting descriptor %s", d.Digest)
			}
			return nil
		}
		raw, err := fetch(testContext, d)
		if err != nil {
			return err
		}
		record, err := format.DecodeRecord(raw, d, c.Context)
		if err != nil {
			return err
		}
		objects[d.Digest] = Object{Descriptor: d, Stored: bytes.Clone(raw)}
		if node, ok := record.(*format.Node); ok {
			for _, entry := range node.Entries {
				if err := visit(entry.Child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, entry := range root.Entries {
		if err := visit(entry.Child); err != nil {
			return nil, err
		}
	}
	return objects, nil
}

func layoutApply(old map[format.Digest]Object, edited Result, full Result) (map[format.Digest]Object, error) {
	next := make(map[format.Digest]Object, len(old)+len(edited.Objects))
	previous := make([]Object, 0, len(old))
	for digest, object := range old {
		next[digest] = object
		previous = append(previous, object)
	}
	want := deltaOracle(previous, full.Objects)
	if !reflect.DeepEqual(edited.Replaced, want.Removed) {
		return nil, fmt.Errorf("release descriptors differ")
	}
	added := []format.Descriptor(nil)
	for _, object := range edited.Objects {
		added = append(added, object.Descriptor)
	}
	sortDescriptors(added)
	if !reflect.DeepEqual(added, want.Added) {
		return nil, fmt.Errorf("added descriptors differ")
	}
	for _, d := range edited.Replaced {
		delete(next, d.Digest)
	}
	for _, object := range edited.Objects {
		next[object.Descriptor.Digest] = object
	}
	if len(next) != len(full.Objects) {
		return nil, fmt.Errorf("closure object count differs")
	}
	for _, object := range full.Objects {
		actual, ok := next[object.Descriptor.Digest]
		if !ok || actual.Descriptor != object.Descriptor || !bytes.Equal(actual.Stored, object.Stored) {
			return nil, fmt.Errorf("closure bytes differ for %s", object.Descriptor.Digest)
		}
	}
	return next, nil
}

func layoutSource(objects map[format.Digest]Object) Fetch {
	return func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		object, ok := objects[d.Digest]
		if !ok || object.Descriptor != d {
			return nil, fmt.Errorf("missing or conflicting %s", d.Digest)
		}
		return bytes.Clone(object.Stored), nil
	}
}

func layoutRows(t *testing.T, c Collection, root format.Root, objects map[format.Digest]Object, want []Item) {
	t.Helper()
	fetch := layoutSource(objects)
	if err := Verify(testContext, fetch, c, root); err != nil {
		t.Fatal(err)
	}
	closure, err := layoutClosure(fetch, c, root)
	if err != nil || !reflect.DeepEqual(closure, objects) {
		t.Fatal("reachable closure differs", err)
	}
	index := 0
	err = Walk(testContext, fetch, c, root, nil, func(row Item) (bool, error) {
		if index >= len(want) || format.Compare(row.Key(), want[index].Key()) != 0 || !bytes.Equal(row.CBOR(), want[index].CBOR()) {
			return false, fmt.Errorf("row bytes differ at %d", index)
		}
		index++
		return true, nil
	})
	if err != nil || index != len(want) {
		t.Fatal("row traversal differs", index, len(want), err)
	}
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

func TestSC070AllRoleClosureTransitions(t *testing.T) {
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
			initial := make([]Item, count)
			current := map[int]Item{}
			for i := range initial {
				initial[i] = layoutItem(t, c, i, 0)
				current[i] = initial[i]
			}
			built, err := Build(testContext, c, initial)
			if err != nil {
				t.Fatal(err)
			}
			original, err := layoutClosure(objectSource(built.Objects), c, built.Root)
			if err != nil {
				t.Fatal(err)
			}
			originalBytes, err := canonical.Marshal(built.Root)
			if err != nil {
				t.Fatal(err)
			}
			root, objects := built.Root, original
			rng := rand.New(rand.NewPCG(uint64(role), 71))
			for generation := 1; generation <= 12; generation++ {
				changes := []Mutation{}
				selected := map[int]bool{}
				for len(changes) < 4 {
					index := rng.IntN(count + 100)
					if selected[index] {
						continue
					}
					selected[index] = true
					item := layoutItem(t, c, index, generation)
					change := Mutation{Key: item.Key()}
					if _, present := current[index]; !present || generation%3 != 0 {
						change.Item = &item
						current[index] = item
					} else {
						delete(current, index)
					}
					changes = append(changes, change)
				}
				sort.Slice(changes, func(i, j int) bool { return format.Compare(changes[i].Key, changes[j].Key) < 0 })
				next := make([]Item, 0, len(current))
				for _, item := range current {
					next = append(next, item)
				}
				sort.Slice(next, func(i, j int) bool { return format.Compare(next[i].Key(), next[j].Key()) < 0 })
				edited, err := Edit(testContext, layoutSource(objects), c, root, changes)
				if err != nil {
					t.Fatal(generation, err)
				}
				full, err := Build(testContext, c, next)
				if err != nil || !sameRoot(edited.Root, full.Root) {
					t.Fatal("full root differs", generation, err)
				}
				objects, err = layoutApply(objects, edited, full)
				if err != nil {
					t.Fatal(generation, err)
				}
				layoutRows(t, c, edited.Root, objects, next)
				layoutRows(t, c, full.Root, objects, next)
				layoutRows(t, c, built.Root, original, initial)
				rootBytes, _ := canonical.Marshal(built.Root)
				if !bytes.Equal(rootBytes, originalBytes) {
					t.Fatal("earlier root mutated")
				}
				equivalent := []Mutation{{Key: next[len(next)/2].Key(), Item: &next[len(next)/2]}}
				noop, err := Edit(testContext, layoutSource(objects), c, edited.Root, equivalent)
				if err != nil || !sameRoot(noop.Root, edited.Root) || len(noop.Objects) != 0 || len(noop.Replaced) != 0 {
					t.Fatal("equivalent row changes closure", err)
				}
				root = edited.Root
			}
			removals := make([]Mutation, 0, len(current))
			for _, item := range current {
				removals = append(removals, Mutation{Key: item.Key()})
			}
			sort.Slice(removals, func(i, j int) bool { return format.Compare(removals[i].Key, removals[j].Key) < 0 })
			empty, err := Edit(testContext, layoutSource(objects), c, root, removals)
			if err != nil {
				t.Fatal(err)
			}
			full, err := Build(testContext, c, nil)
			if err != nil || !sameRoot(empty.Root, full.Root) {
				t.Fatal("complete removal root differs", err)
			}
			objects, err = layoutApply(objects, empty, full)
			if err != nil {
				t.Fatal(err)
			}
			layoutRows(t, c, empty.Root, objects, nil)
			layoutRows(t, c, built.Root, original, initial)
		})
	}
}

func TestSC071ThousandEdits(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	c := keyCollection()
	items := keyItems(t, 10000)
	built, err := Build(testContext, c, items)
	if err != nil {
		t.Fatal(err)
	}
	objects, err := layoutClosure(objectSource(built.Objects), c, built.Root)
	if err != nil {
		t.Fatal(err)
	}
	root := built.Root
	rng := rand.New(rand.NewPCG(70, 71))
	var additions, removals [format.MaxLevels]uint64
	for iteration := 0; iteration < 1000; iteration++ {
		index := rng.IntN(len(items))
		item, err := c.Item(format.KeyRow{SourceKey: items[index].Key().Text, DocID: uint32(10000 + iteration)})
		if err != nil {
			t.Fatal(err)
		}
		edited, err := Edit(testContext, layoutSource(objects), c, root, []Mutation{{Key: item.Key(), Item: &item}})
		if err != nil {
			t.Fatal(iteration, err)
		}
		items[index] = item
		full, err := Build(testContext, c, items)
		if err != nil || !sameRoot(edited.Root, full.Root) {
			t.Fatal("full root differs", iteration, err)
		}
		for _, d := range edited.Replaced {
			level := uint8(0)
			if d.Kind == format.KindNode {
				record, err := format.DecodeRecord(objects[d.Digest].Stored, d, c.Context)
				if err != nil {
					t.Fatal(err)
				}
				level = record.(*format.Node).Level
			}
			removals[level]++
		}
		for _, object := range edited.Objects {
			level := uint8(0)
			if object.Descriptor.Kind == format.KindNode {
				record, err := format.DecodeRecord(object.Stored, object.Descriptor, c.Context)
				if err != nil {
					t.Fatal(err)
				}
				level = record.(*format.Node).Level
			}
			additions[level]++
		}
		objects, err = layoutApply(objects, edited, full)
		if err != nil {
			t.Fatal(iteration, err)
		}
		closure, err := layoutClosure(layoutSource(objects), c, edited.Root)
		if err != nil || !reflect.DeepEqual(closure, objects) {
			t.Fatal("reachable bytes differ", iteration, err)
		}
		root = edited.Root
	}
	layoutRows(t, c, root, objects, items)
	for level := range additions {
		t.Logf("level %d: added %d removed %d over 1000 edits", level, additions[level], removals[level])
		if additions[level] > 3000 || removals[level] > 3000 {
			t.Fatal("more than three replacement chunks per level on average", level, additions[level], removals[level])
		}
	}
}
