package tree

import (
	"context"
	"sync"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestSC071ConcurrentReadersAndEdits(t *testing.T) {
	c := keyCollection()
	items := keyItems(t, 1500)
	built, e := Build(testContext, c, items)
	if e != nil {
		t.Fatal(e)
	}
	source := objectSource(built.Objects)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			index := worker * 173
			row, e := c.Item(format.KeyRow{SourceKey: items[index].Key().Text, DocID: uint32(90000 + worker)})
			if e != nil {
				t.Error(e)
				return
			}
			for iteration := 0; iteration < 3; iteration++ {
				edited, e := Edit(testContext, source, c, built.Root, []Mutation{{Key: row.Key(), Item: &row}})
				if e != nil {
					t.Error(e)
					return
				}
				if e = Verify(testContext, unionSource(built.Objects, edited.Objects), c, edited.Root); e != nil {
					t.Error(e)
					return
				}
				got, found, e := Lookup(context.Background(), source, c, built.Root, items[index].Key())
				if e != nil || !found || string(got.CBOR()) != string(items[index].CBOR()) {
					t.Errorf("shared source changed: %v", e)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
}
