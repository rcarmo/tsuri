package search

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/index"
)

// twoGenerations returns files holding revision 1 (documents 1–4) and
// revision 2 (without document 1), with the head naming revision 1, and
// revision 2's head.
func twoGenerations(t *testing.T) (*MapFetcher, []byte) {
	t.Helper()
	docs := []index.Document{
		doc(t, 1, "/a", `<html lang="en"><body><p>Salmon swim upstream</p></body></html>`),
		doc(t, 2, "/b", `<html lang="en"><body><p>Salmon salmon river</p></body></html>`),
		doc(t, 3, "/c", `<html lang="en"><body><p>River boats</p></body></html>`),
	}
	files := map[string][]byte{}
	var heads [][]byte
	for rev, ds := range [][]index.Document{docs, docs[1:]} {
		out, err := index.Build(ds, index.Options{Lineage: "t", Revision: uint64(rev + 1), LeafBytes: 1, DocsPerLeaf: 2})
		if err != nil {
			t.Fatal(err)
		}
		for p, b := range out.Files {
			files[p] = b
		}
		heads = append(heads, out.Head)
	}
	files["head.json"] = heads[0]
	return &MapFetcher{Files: files}, heads[1]
}

func TestSnapshotExpiry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f, head2 := twoGenerations(t)
	e, err := OpenWith(ctx, f, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	gen1 := e.Manifest()
	old, err := e.Search(ctx, "upstream", "en")
	if err != nil || len(old) != 1 {
		t.Fatalf("generation 1: %v %v", old, err)
	}
	f.Files["head.json"] = head2

	// Before expiry the pinned generation is used without reading the head.
	now = now.Add(59 * time.Second)
	f.Requests = nil
	if rs, err := e.Search(ctx, "upstream", "en"); err != nil || len(rs) != 1 {
		t.Fatalf("before expiry: %v %v", rs, err)
	}
	if _, err := e.Fragment(ctx, old[0]); err != nil {
		t.Fatal(err)
	}
	if f.Fetched("head.json") != 0 {
		t.Fatalf("the head was read before expiry: %v", f.Requests)
	}

	// A failed head read leaves the engine expired; the request fails.
	now = now.Add(time.Second)
	saved := f.Files["head.json"]
	delete(f.Files, "head.json")
	if _, err := e.Search(ctx, "upstream", "en"); err == nil {
		t.Fatal("a missing head did not fail the expired request")
	}
	if e.Manifest() != gen1 {
		t.Fatal("a failed refresh replaced the generation")
	}
	f.Files["head.json"] = saved

	// After expiry the head and the new manifest come first.
	f.Requests = nil
	rs, err := e.Search(ctx, "upstream", "en")
	if err != nil || len(rs) != 0 {
		t.Fatalf("after expiry: %v %v", rs, err)
	}
	if len(f.Requests) < 2 || f.Requests[0] != "head.json" || f.Requests[1] != e.head.Manifest.Path {
		t.Fatalf("requests after expiry: %v", f.Requests)
	}
	if e.Manifest().Revision != 2 {
		t.Fatalf("pinned revision %d", e.Manifest().Revision)
	}
	f.Requests = nil
	_, err = e.Fragment(ctx, old[0])
	var se *Error
	if CodeOf(err) != CodeStaleResult || !errors.As(err, &se) || len(f.Requests) != 0 {
		t.Fatalf("stale fragment: %v, requests %v", err, f.Requests)
	}

	// An unchanged head after a further expiry keeps the cache and
	// manifest: only the head is read.
	now = now.Add(time.Minute)
	f.Requests = nil
	rs, err = e.Search(ctx, "river", "en")
	if err != nil || len(rs) != 2 {
		t.Fatalf("river: %v %v", rs, err)
	}
	if f.Fetched("head.json") != 1 || slices.Contains(f.Requests, e.head.Manifest.Path) {
		t.Fatalf("requests with an unchanged head: %v", f.Requests)
	}
	if _, err := e.Fragment(ctx, rs[0]); err != nil {
		t.Fatal(err)
	}
}

func TestNoLifetimeNeverRefreshes(t *testing.T) {
	ctx := context.Background()
	f, head2 := twoGenerations(t)
	e, err := OpenWith(ctx, f, Options{Now: func() time.Time { return time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	f.Files["head.json"] = head2
	f.Requests = nil
	rs, err := e.Search(ctx, "upstream", "en")
	if err != nil || len(rs) != 1 || f.Fetched("head.json") != 0 {
		t.Fatalf("results %v, err %v, requests %v", rs, err, f.Requests)
	}
}
