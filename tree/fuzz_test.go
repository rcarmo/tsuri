package tree

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestHashZeroAllocations(t *testing.T) {
	key := format.TermKey("duckment", "body")
	allocs := testing.AllocsPerRun(50, func() {
		if _, err := Hash(format.RoleTerms, 0, key); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("Hash allocations = %.1f, want 0", allocs)
	}
}

func FuzzCleanLeafReuseMatchesBuild(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	c := Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en"}}
	term := func(key string, size int) (Item, error) {
		return c.Item(format.Term{
			Key:   key,
			Field: "body",
			DF:    1,
			Body: format.PostingBody{Postings: []format.Posting{{
				WordCount: 1,
				Surfaces:  []string{strings.Repeat("x", size)},
				Runs:      []format.Run{{Positions: []uint32{0}}},
			}}},
		})
	}
	var original []Item
	for i := range 200 {
		row, e := term(fmt.Sprintf("k%03d", i), 30+(i*97)%600)
		if e != nil {
			f.Fatal(e)
		}
		original = append(original, row)
	}
	oldLimits := DefaultBounds
	DefaultBounds = Bounds{Target: 4096, Min: 1024, Max: 16384}
	defer func() { DefaultBounds = oldLimits }()

	built, e := Build(testContext, c, original)
	if e != nil {
		f.Fatal(e)
	}
	source := objectSource(built.Objects)
	parentEntries, e := LevelOneEntries(testContext, source, c, built.Root)
	if e != nil {
		f.Fatal(e)
	}
	present := map[format.Digest]bool{}
	for _, o := range built.Objects {
		present[o.Descriptor.Digest] = true
	}

	f.Add([]byte{0, 255, 0, 4, 25, 8})
	f.Add([]byte{199, 0, 2, 200, 245, 1})
	f.Add([]byte{55, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 30 {
			data = data[:30]
		}
		next := map[string]Item{}
		for _, row := range original {
			next[row.key.Text] = row
		}
		var dirty []format.Key
		for i := 0; i+2 < len(data); i += 3 {
			index := int(data[i])
			key := fmt.Sprintf("k%03d", index)
			tk := format.TermKey(key, "body")
			dirty = append(dirty, tk)
			if data[i+2]%3 == 0 {
				delete(next, tk.Text)
			} else {
				row, err := term(key, 1+int(data[i+1])*50)
				if err != nil {
					t.Fatal(err)
				}
				next[tk.Text] = row
			}
		}
		sort.Slice(dirty, func(i, j int) bool { return format.Compare(dirty[i], dirty[j]) < 0 })

		var items []Item
		for _, item := range next {
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool { return format.Compare(items[i].key, items[j].key) < 0 })

		reuse := &ReusePolicy{
			ParentEntries: parentEntries,
			DirtyRange: func(low, high format.Key) bool {
				idx := sort.Search(len(dirty), func(i int) bool { return format.Compare(dirty[i], low) >= 0 })
				return idx < len(dirty) && format.Compare(dirty[idx], high) <= 0
			},
			ObjectExists: func(d format.Descriptor) bool { return present[d.Digest] },
		}
		at := 0
		var emitted []Object
		reusedRoot, err := BuildLazyStream(testContext, c, reuse, func() (LazyItem, bool, error) {
			if at >= len(items) {
				return LazyItem{}, false, nil
			}
			it := items[at]
			at++
			return LazyItem{
				Key:       it.key,
				Size:      it.EncodedSize(),
				Aggregate: it.aggregate,
				Materialise: func() (Item, error) {
					return it, nil
				},
			}, true, nil
		}, func(o Object) error {
			emitted = append(emitted, o)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		full, err := Build(testContext, c, items)
		if err != nil || !sameRoot(reusedRoot, full.Root) {
			t.Fatalf("clean-leaf reuse diverged from full build: err=%v reused=%+v full=%+v", err, reusedRoot, full.Root)
		}
	})
}
