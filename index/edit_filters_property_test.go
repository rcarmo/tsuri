package index

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"testing"
)

func FuzzEditFilters(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{255, 0, 1, 23, 24, 255, 128})
	f.Add([]byte{63, 255, 1, 2, 3, 4, 5, 6, 7, 8})
	f.Add([]byte{3, 1, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		if len(data) > 24 {
			data = data[:24]
		}
		ctx := context.Background()
		count := 1 + int(data[0]%64)
		if data[0] == 255 {
			count = 4200
		}
		base := uint32(data[1]) * 1000000
		if data[1] == 255 {
			base = math.MaxUint32 - 2000000
		}
		makeFilters := func(value byte) map[string][]string {
			return map[string][]string{"tag": {"common", []string{"one", "two", "東京"}[value%3], "common"}, "section": {[]string{"notes", "café"}[value%2]}, "empty": {}}
		}
		docs := make([]FilterDocument, 0, count)
		final := make(map[uint32]FilterDocument, count)
		for i := range count {
			doc := FilterDocument{ID: base + uint32(i)*257, Filters: makeFilters(byte(i) + data[1])}
			docs = append(docs, doc)
			final[doc.ID] = doc
		}
		before, err := BuildFilters(ctx, "en", docs)
		if err != nil {
			t.Fatal(err)
		}
		byID := make(map[uint32]FilterChange)
		for i, value := range data[2:] {
			doc := docs[(i+int(value))%len(docs)]
			change := FilterChange{ID: doc.ID, Before: doc.Filters}
			if value%3 != 0 {
				change.After = makeFilters(value)
				final[doc.ID] = FilterDocument{ID: doc.ID, Filters: change.After}
			} else {
				delete(final, doc.ID)
			}
			byID[doc.ID] = change
		}
		values := makeFilters(data[1])
		byID[math.MaxUint32] = FilterChange{ID: math.MaxUint32, After: values}
		final[math.MaxUint32] = FilterDocument{ID: math.MaxUint32, Filters: values}
		ids := make([]uint32, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		changes := make([]FilterChange, 0, len(ids))
		for _, id := range ids {
			changes = append(changes, byID[id])
		}
		finalDocs := make([]FilterDocument, 0, len(final))
		for _, doc := range final {
			finalDocs = append(finalDocs, doc)
		}
		snapshot, err := json.Marshal(changes)
		if err != nil {
			t.Fatal(err)
		}
		got, err := EditFilters(ctx, fetchObjects(before), "en", before.Root, changes)
		if err != nil {
			t.Fatal(err)
		}
		requireFiltersDelta(t, before, finalDocs, got)
		afterSnapshot, err := json.Marshal(changes)
		if err != nil || string(snapshot) != string(afterSnapshot) {
			t.Fatal("filter edit mutated caller maps or slices")
		}
		slices.Reverse(changes)
		got, err = EditFilters(ctx, fetchObjects(before), "en", before.Root, changes)
		if err != nil {
			t.Fatal(err)
		}
		requireFiltersDelta(t, before, finalDocs, got)
	})
}
