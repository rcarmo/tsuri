package tree

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// A wide middle interval must remain unread and byte-identical while two far
// apart windows are updated. The interval is selected from the built tree,
// before edits, rather than inferred from the fetches made by the editor.
func TestSC071SeparateWindowsSkipMiddle(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 10000)
	built, err := Build(testContext, c, items)
	if err != nil {
		t.Fatal(err)
	}
	original, err := layoutClosure(objectSource(built.Objects), c, built.Root)
	if err != nil {
		t.Fatal(err)
	}
	if built.Root.Level < 2 {
		t.Fatal("fixture lacks an internal level")
	}
	var middle []format.Descriptor
	for _, object := range original {
		if object.Descriptor.Kind != c.Role.LeafKind() {
			continue
		}
		record, err := format.DecodeRecord(object.Stored, object.Descriptor, c.Context)
		if err != nil {
			t.Fatal(err)
		}
		leaf := record.(*format.KeyLeaf)
		if len(leaf.Rows) == 0 {
			t.Fatal("empty leaf")
		}
		if leaf.Rows[0].SourceKey > items[2500].Key().Text && leaf.Rows[len(leaf.Rows)-1].SourceKey < items[7500].Key().Text {
			middle = append(middle, object.Descriptor)
		}
	}
	if len(middle) < 3 {
		t.Fatal("fixture lacks independently selected middle leaves", len(middle))
	}
	middleSet := map[format.Digest]bool{}
	for _, d := range middle {
		middleSet[d.Digest] = true
	}
	fetch := layoutSource(original)
	visited := map[format.Digest]bool{}
	counted := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		visited[d.Digest] = true
		return fetch(ctx, d)
	}
	var changes []Mutation
	for _, index := range []int{1000, 9000} {
		item, err := c.Item(format.KeyRow{SourceKey: items[index].Key().Text, DocID: uint32(900000 + index)})
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, Mutation{Key: item.Key(), Item: &item})
		items[index] = item
	}
	edited, err := Edit(testContext, counted, c, built.Root, changes)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range middle {
		if visited[d.Digest] {
			t.Fatal("intervening unchanged leaf was read", d.Digest)
		}
	}
	for _, d := range edited.Replaced {
		if middleSet[d.Digest] {
			t.Fatal("intervening unchanged leaf was released", d.Digest)
		}
	}
	for _, object := range edited.Objects {
		if middleSet[object.Descriptor.Digest] {
			t.Fatal("intervening unchanged leaf was emitted", object.Descriptor.Digest)
		}
	}
	full, err := Build(testContext, c, items)
	if err != nil || !sameRoot(edited.Root, full.Root) {
		t.Fatal("full root differs", err)
	}
	next, err := layoutApply(original, edited, full)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range middle {
		if got, ok := next[d.Digest]; !ok || got.Descriptor != d || string(got.Stored) != string(original[d.Digest].Stored) {
			t.Fatal("intervening leaf changed", fmt.Sprint(d.Digest))
		}
	}
}
