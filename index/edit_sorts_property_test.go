package index

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func FuzzEditSorts(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{255, 255, 0, 1, 2, 3, 4, 5})
	f.Add([]byte{63, 0, 24, 23, 255, 128, 0})
	f.Add([]byte{3, 255, 0, 0, 0, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		if len(data) > 24 {
			data = data[:24]
		}
		count := 1 + int(data[0]%64)
		if data[0] == 255 {
			count = 512
		}
		base := uint32(data[1]) * 1000000
		if data[1] == 255 {
			base = math.MaxUint32 - 1000000
		}
		makeRows := func(value byte, kind uint8) []format.DocSort {
			number := strconv.Itoa(int(value))
			if kind == 1 {
				number = "value-" + number
			}
			rows := []format.DocSort{{Field: "n", Type: kind, Value: number}}
			if value%2 != 0 {
				rows = append(rows, format.DocSort{Field: "s", Type: 1, Value: []string{"café", "東京", strings.Repeat("long", 32)}[value%3]})
			}
			return rows
		}
		docs := make([]sortDocument, 0, count)
		final := make(map[uint32]sortDocument, count)
		for i := range count {
			doc := sortDocument{id: base + uint32(i)*257, rows: makeRows(byte(i)+data[1], 0)}
			docs = append(docs, doc)
			final[doc.id] = doc
		}
		before := fullSorts(t, docs)
		fetch := fetchObjects(tree.Result{Objects: before.Objects})
		byID := map[uint32]SortChange{}
		kind := uint8(0)
		if data[0]%5 == 0 {
			kind = 1
			for i, doc := range docs {
				rows := makeRows(byte(i)+data[1], kind)
				byID[doc.id] = SortChange{ID: doc.id, Before: doc.rows, After: rows}
				final[doc.id] = sortDocument{id: doc.id, rows: rows}
			}
		}
		for i, value := range data[2:] {
			doc := docs[(i+int(value))%len(docs)]
			change := SortChange{ID: doc.id, Before: doc.rows}
			if value%3 != 0 {
				change.After = makeRows(value, kind)
				final[doc.id] = sortDocument{id: doc.id, rows: change.After}
			} else {
				delete(final, doc.id)
			}
			byID[doc.id] = change
		}
		rows := makeRows(data[1], kind)
		byID[math.MaxUint32] = SortChange{ID: math.MaxUint32, After: rows}
		final[math.MaxUint32] = sortDocument{id: math.MaxUint32, rows: rows}
		ids := make([]uint32, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		changes := make([]SortChange, 0, len(ids))
		for _, id := range ids {
			changes = append(changes, byID[id])
		}
		finalDocs := make([]sortDocument, 0, len(final))
		for _, doc := range final {
			finalDocs = append(finalDocs, doc)
		}
		snapshot, err := json.Marshal(changes)
		if err != nil {
			t.Fatal(err)
		}
		got, err := EditSorts(context.Background(), fetch, "en", before.Roots, changes)
		if err != nil {
			t.Fatal(err)
		}
		requireSortDelta(t, before, finalDocs, got)
		afterSnapshot, err := json.Marshal(changes)
		if err != nil || !bytes.Equal(snapshot, afterSnapshot) {
			t.Fatal("sort editor mutated caller contributions")
		}
		slices.Reverse(changes)
		got, err = EditSorts(context.Background(), fetch, "en", before.Roots, changes)
		if err != nil {
			t.Fatal(err)
		}
		requireSortDelta(t, before, finalDocs, got)
	})
}
