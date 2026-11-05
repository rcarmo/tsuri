package publish

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestNativeStatsCache(t *testing.T) {
	ctx := context.Background()
	collection := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 2}
	items := make([]tree.Item, 1200)
	for i := range items {
		item, err := collection.Item(format.StatRow{DocDelta: uint32(i * 2), Fields: []format.FieldWords{{Field: 0, Words: uint32(i + 10)}, {Field: 1, Words: 2}}})
		if err != nil {
			t.Fatal(err)
		}
		items[i] = item
	}
	built, err := tree.Build(ctx, collection, items)
	if err != nil {
		t.Fatal(err)
	}
	objects := make(map[format.Digest][]byte, len(built.Objects))
	for _, obj := range built.Objects {
		objects[obj.Descriptor.Digest] = obj.Stored
	}
	fetches := 0
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fetches++
		data, ok := objects[d.Digest]
		if !ok {
			return nil, fmt.Errorf("missing object")
		}
		return data, nil
	}
	profile := format.Profile{Name: "en", Fields: make([]format.Field, 2), Stats: built.Root}
	a := nativeAudit{fetch: fetch}
	for round := 0; round < 2; round++ {
		for i := range items {
			row, err := a.stats(ctx, profile, uint32(i*2))
			if err != nil || len(row.Fields) != 2 || row.Fields[0].Words != uint32(i+10) {
				t.Fatalf("row %d: %+v %v", i, row, err)
			}
			row.Fields[0].Words = 0
		}
	}
	if fetches > 200 {
		t.Fatalf("repeated lookups decoded too many chunks: %d", fetches)
	}
	if _, err := a.stats(ctx, profile, 1); err == nil {
		t.Fatal("accepted missing statistics")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.stats(cancelled, profile, 0); err == nil {
		t.Fatal("cache ignored cancellation")
	}
	other := profile
	other.Name = "pt"
	if _, err := a.stats(ctx, other, 0); err == nil {
		t.Fatal("cached rows crossed profile contexts")
	}
	wrong := profile
	wrong.Stats.Entries = append([]format.Entry(nil), profile.Stats.Entries...)
	wrong.Stats.Entries[0].Count++
	if _, err := a.stats(ctx, wrong, 0); err == nil {
		t.Fatal("cache ignored forged parent metadata")
	}
	if err := a.posting(ctx, profile, 0, format.Posting{DocDelta: 0, WordCount: 99}); err == nil || !strings.Contains(err.Error(), "posting length") {
		t.Fatalf("accepted forged posting: %v", err)
	}
}
