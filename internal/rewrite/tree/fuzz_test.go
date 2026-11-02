package tree

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func FuzzEditMatchesBuild(f *testing.F) {
	c := Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en", Field: "body"}}
	term := func(key string, size int) (Item, error) {
		return c.Item(format.Term{Key: key, Surfaces: []string{strings.Repeat("x", size)}, DF: 1, Body: format.PostingBody{Postings: []format.Posting{{WordCount: 1, Runs: []format.Run{{Positions: []uint32{0}}}}}}})
	}
	var original []Item
	for i := 0; i < 200; i++ {
		row, e := term(fmt.Sprintf("k%03d", i), 30+(i*97)%600)
		if e != nil {
			f.Fatal(e)
		}
		original = append(original, row)
	}
	built, e := Build(testContext, c, original)
	if e != nil {
		f.Fatal(e)
	}
	source := objectSource(built.Objects)
	f.Add([]byte{0, 255, 0, 4, 25, 8})
	f.Add([]byte{199, 0, 2, 200, 245, 1})
	f.Add([]byte{55, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 30 {
			data = data[:30]
		}
		mutations := map[string]Mutation{}
		for i := 0; i+2 < len(data); i += 3 {
			index := int(data[i])
			key := fmt.Sprintf("k%03d", index)
			change := Mutation{Key: format.TextKey(key)}
			if data[i+2]%3 != 0 {
				row, e := term(key, 1+int(data[i+1])*100)
				if e != nil {
					t.Fatal(e)
				}
				change.Item = &row
			}
			mutations[key] = change
		}
		changes := make([]Mutation, 0, len(mutations))
		for _, m := range mutations {
			changes = append(changes, m)
		}
		sort.Slice(changes, func(i, j int) bool { return format.Compare(changes[i].Key, changes[j].Key) < 0 })
		edited, e := Edit(testContext, source, c, built.Root, changes)
		if e != nil {
			t.Fatal(e)
		}
		next := map[string]Item{}
		for _, row := range original {
			next[row.key.Text] = row
		}
		for _, m := range changes {
			if m.Item == nil {
				delete(next, m.Key.Text)
			} else {
				next[m.Key.Text] = *m.Item
			}
		}
		var items []Item
		for _, item := range next {
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool { return format.Compare(items[i].key, items[j].key) < 0 })
		full, e := Build(testContext, c, items)
		if e != nil || !sameRoot(edited.Root, full.Root) {
			t.Fatalf("edit diverged from build: %v", e)
		}
		oldFull := Result{Root: built.Root, Objects: built.Objects}
		expected := deltaOracle(oldFull.Objects, full.Objects)
		if len(edited.Objects) != len(expected.Added) || len(edited.Replaced) != len(expected.Removed) {
			t.Fatal("edit closure delta differs from full build")
		}
	})
}
