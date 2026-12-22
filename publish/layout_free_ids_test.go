package publish

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// TestSC075FreeIDAllocationWithoutScan measures document-tree fetches during
// actual allocation after publication, removal and expiry of the old reader.
func TestSC075FreeIDAllocationWithoutScan(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	base := t.TempDir()
	s, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	text, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	const count = 4096
	docs := make([]build.Document, count)
	changes := make([]build.Change, count)
	padding := strings.Repeat("x", 700)
	for i := range docs {
		docs[i] = build.Document{SourceKey: fmt.Sprintf("key-%05d-%s", i, padding), URL: fmt.Sprintf("/doc-%05d", i), Title: "Title", Extraction: text}
		changes[i] = build.Change{Upsert: &docs[i]}
	}
	opts := build.Options{Lineage: "sc075-free-ids"}
	first, err := build.Prepare(ctx, s, build.ChangeSet{Changes: changes}, opts)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	nativeCommit(t, s, first, h, at)
	removed := build.ChangeSet{Changes: []build.Change{{Remove: docs[7].SourceKey}, {Remove: docs[3007].SourceKey}}}
	second, err := build.Prepare(ctx, s, removed, opts)
	if err != nil {
		t.Fatal(err)
	}
	nativeCommit(t, s, second, h, at.Add(time.Minute))
	gc, err := PlanGC(ctx, s, GCOptions{Now: at.Add(3 * time.Hour), Retention: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if len(gc.Expired) != 1 || gc.Expired[0] != 1 || len(gc.Retained) != 1 || gc.Retained[0] != 2 {
		t.Fatalf("unexpected retention: expired=%v retained=%v", gc.Expired, gc.Retained)
	}
	if err = CollectGarbage(ctx, s, h, gc); err != nil {
		t.Fatal(err)
	}
	parent, err := s.Root(ctx)
	if err != nil || parent == nil {
		t.Fatal("parent missing", err)
	}
	if len(parent.Pointer.IDs.Quarantine) != 2 || parent.Pointer.IDs.Quarantine[0].ID != 7 || parent.Pointer.IDs.Quarantine[1].ID != 3007 {
		t.Fatalf("unexpected free ledger: %+v", parent.Pointer.IDs)
	}

	// Measure a complete physical traversal independently, to ensure the
	// fixture contains enough leaves to distinguish routing from a scan.
	leaves, rows := 0, 0
	observed := tree.Observe(ctx, tree.Observer{Read: func(role format.Role, d format.Descriptor) {
		if role == format.RoleDocs && d.Kind == format.KindDocLeaf {
			leaves++
		}
	}})
	collection := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	if err = tree.Walk(observed, s.Fetch, collection, parent.Pointer.Docs.Native(), nil, func(tree.Item) (bool, error) { rows++; return true, nil }); err != nil {
		t.Fatal(err)
	}
	if rows != count-2 || leaves < 32 {
		t.Fatalf("insufficient document fixture: rows=%d leaves=%d", rows, leaves)
	}

	a := build.Document{SourceKey: "a-new", URL: "/a-new", Title: "A", Extraction: text}
	z := build.Document{SourceKey: "z-new", URL: "/z-new", Title: "Z", Extraction: text}
	candidate, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &z}, {Upsert: &a}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Counters.DocumentsRead != 0 || candidate.Counters.DocumentsAnalysed != 2 || candidate.Counters.ObjectsRead["fragment"] != 0 {
		t.Fatalf("unexpected holder or fragment work: %+v", candidate.Counters)
	}
	reads := candidate.Counters.ObjectsRead["docs"]
	if reads == 0 || reads*4 >= uint64(leaves) {
		t.Fatalf("allocation document-tree reads %d are not bounded below full traversal %d leaves", reads, leaves)
	}
	for _, pair := range []struct {
		id  uint32
		key string
	}{{7, "a-new"}, {3007, "z-new"}} {
		item, found, e := tree.Lookup(ctx, candidate.Reader(), collection, candidate.Pointer.Docs.Native(), format.IDKey(pair.id))
		if e != nil || !found {
			t.Fatalf("missing assigned ID %d: %v", pair.id, e)
		}
		v, e := collection.Value(item)
		if e != nil || v.(format.DocRecord).SourceKey != pair.key {
			t.Fatalf("wrong holder for ID %d: %v", pair.id, e)
		}
	}
	if candidate.Pointer.IDs.Next != uint64(count) || len(candidate.Pointer.IDs.Quarantine) != 0 {
		t.Fatalf("free IDs not consumed: %+v", candidate.Pointer.IDs)
	}
	t.Logf("free-ID allocation: %d unchanged holders, %d document-tree reads versus %d complete traversal leaves; IDs 7 and 3007", rows, reads, leaves)
}
