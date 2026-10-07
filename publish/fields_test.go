package publish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func fieldPlan(t *testing.T) (*build.Plan, build.MemorySink) {
	t.Helper()
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), state.New("fields", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, sink, build.WithSearchableFields([]string{"description"}))
	if err != nil {
		t.Fatal(err)
	}
	return p, sink
}

func TestFieldPublishVerifiedReader(t *testing.T) {
	p, sink := fieldPlan(t)
	dir := t.TempDir()
	store := state.DirStore{Dir: filepath.Join(dir, "state")}
	host := LocalHost{Dir: filepath.Join(dir, "out")}
	receipt, _, err := Publish(context.Background(), store, &host, p, sink, Options{})
	if err != nil || !receipt.Verified {
		t.Fatalf("A-SC029-018 field publication: %+v %v", receipt, err)
	}
	if err := store.Commit(receipt); err != nil {
		t.Fatal(err)
	}
	paths, err := search.Verify(context.Background(), search.DirFetcher(host.Dir))
	if err != nil || len(paths) != len(p.Candidate.Inventory)+1 {
		t.Fatalf("published closure: paths=%d err=%v", len(paths), err)
	}
	e, err := search.Open(context.Background(), search.DirFetcher(host.Dir))
	if err != nil {
		t.Fatal(err)
	}
	results, err := e.Search(context.Background(), `"heron title"`, "en")
	if err != nil || len(results) != 1 || results[0].Locations[0].Field != "title" {
		t.Fatalf("published title query: %+v %v", results, err)
	}
}

func TestFieldPublicationRollback(t *testing.T) {
	ctx := context.Background()
	p, sink := fieldPlan(t)
	store := state.DirStore{Dir: filepath.Join(t.TempDir(), "private")}
	host := &LocalHost{Dir: filepath.Join(t.TempDir(), "public")}
	receipt, _, err := Publish(ctx, store, host, p, sink, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(receipt); err != nil {
		t.Fatal(err)
	}
	next, err := build.Prepare(ctx, p.Candidate, []build.Change{upsert(t, "a", "tide")}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Publish(ctx, store, host, next, sink, Options{Smoke: func(context.Context, *search.Engine) error { return errors.New("injected smoke failure") }}); CodeOf(err) != CodeVerify {
		t.Fatalf("rollback fixture: %v", err)
	}
	if err := Rollback(ctx, store, host); err != nil {
		t.Fatal(err)
	}
	e, err := search.Open(ctx, search.DirFetcher(host.Dir))
	if err != nil {
		t.Fatal(err)
	}
	hits, err := e.Search(ctx, `"heron title"`, "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("A-SC029-039 rollback title: %+v %v", hits, err)
	}
	published, _, err := store.Published()
	if err != nil || published.Manifest != p.Manifest {
		t.Fatalf("rollback private state: %v", err)
	}
	if _, err := search.Verify(ctx, search.DirFetcher(host.Dir)); err != nil {
		t.Fatal(err)
	}
}

func TestFieldPlanPublicationClosure(t *testing.T) {
	p, sink := fieldPlan(t)
	if err := CheckPlan(p, sink, nil); err != nil {
		t.Fatalf("A-SC029-016 field plan: %v", err)
	}
	for _, mode := range []string{"root", "object", "inventory"} {
		t.Run(mode, func(t *testing.T) {
			p, sink := fieldPlan(t)
			switch mode {
			case "root":
				p.Candidate.FieldTrees.Roots["en"][0].TotalWords++
			case "object":
				for path := range p.Candidate.FieldTrees.Objects {
					delete(p.Candidate.FieldTrees.Objects, path)
					break
				}
			case "inventory":
				for path := range p.Candidate.FieldTrees.Objects {
					delete(p.Candidate.Inventory, path)
					break
				}
			}
			if err := CheckPlan(p, sink, nil); CodeOf(err) != CodeInvalidPlan {
				t.Fatalf("A-SC029-017 admitted %s: %v", mode, err)
			}
		})
	}
}

func TestFieldPublishVerificationFaultRecovery(t *testing.T) {
	p, sink := fieldPlan(t)
	store := state.DirStore{Dir: filepath.Join(t.TempDir(), "private")}
	host := &LocalHost{Dir: filepath.Join(t.TempDir(), "public")}
	var damaged string
	receipt, _, err := Publish(context.Background(), store, host, p, sink, Options{Smoke: func(ctx context.Context, e *search.Engine) error {
		damaged = e.Manifest().Languages[0].Fields[1].QueryStats.Path()
		if err := os.Remove(filepath.Join(host.Dir, filepath.FromSlash(damaged))); err != nil {
			return err
		}
		return errors.New("injected field verification fault")
	}})
	if CodeOf(err) != CodeVerify || receipt.Verified || damaged == "" {
		t.Fatalf("A-SC029-036 fault: %+v %v", receipt, err)
	}
	if _, _, err := Recover(context.Background(), store, host, Options{}); CodeOf(err) != CodeVerify {
		t.Fatalf("recovery admitted missing field: %v", err)
	}
	if err := os.WriteFile(filepath.Join(host.Dir, filepath.FromSlash(damaged)), sink[damaged], 0644); err != nil {
		t.Fatal(err)
	}
	receipt, _, err = Recover(context.Background(), store, host, Options{})
	if err != nil || !receipt.Verified {
		t.Fatalf("field recovery: %+v %v", receipt, err)
	}
	if err := store.Commit(receipt); err != nil {
		t.Fatal(err)
	}
}

func TestFieldPublicationRetainedClosureAndGC(t *testing.T) {
	ctx := context.Background()
	p, sink := fieldPlan(t)
	store := state.DirStore{Dir: filepath.Join(t.TempDir(), "private")}
	host := &LocalHost{Dir: filepath.Join(t.TempDir(), "public")}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	receipt, _, err := Publish(ctx, store, host, p, sink, Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(receipt); err != nil {
		t.Fatal(err)
	}
	historical, err := search.OpenManifest(ctx, search.DirFetcher(host.Dir), p.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	next, err := build.Prepare(ctx, p.Candidate, []build.Change{upsert(t, "a", "tide")}, sink)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	receipt, _, err = Publish(ctx, store, host, next, sink, Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(receipt); err != nil {
		t.Fatal(err)
	}
	opts := GCOptions{Now: now.Add(2 * time.Hour), Retention: time.Hour, SnapshotLifetime: 10 * time.Minute, CacheGrace: 5 * time.Minute, Retain: []format.FileRef{p.Manifest}}
	gc, err := PlanGC(store, opts)
	if err != nil {
		t.Fatal(err)
	}
	for path := range p.Candidate.FieldTrees.Objects {
		if slices.Contains(gc.Delete, path) {
			t.Fatalf("A-SC029-037 retained field deletion %s", path)
		}
	}
	hits, err := historical.Search(ctx, `"heron title"`, "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("historical title: %+v %v", hits, err)
	}
	if _, _, err := historical.Data(ctx, hits[0].Reference()); err != nil {
		t.Fatal(err)
	}
	opts.Retain = nil
	gc, err = PlanGC(store, opts)
	if err != nil {
		t.Fatal(err)
	}
	expired := 0
	for path := range p.Candidate.FieldTrees.Objects {
		if _, live := next.Candidate.Inventory[path]; !live && slices.Contains(gc.Delete, path) {
			expired++
		}
	}
	if expired == 0 {
		t.Fatal("no expired field closure eligible")
	}
	if err := CollectGarbage(ctx, store, host, gc); err != nil {
		t.Fatal(err)
	}
	paths, err := search.Verify(ctx, search.DirFetcher(host.Dir))
	if err != nil || len(paths) != len(next.Candidate.Inventory)+1 {
		t.Fatalf("current field closure after GC: %d %v", len(paths), err)
	}
}
