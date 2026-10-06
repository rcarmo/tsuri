package publish

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
)

func statsDependencyPaths(t *testing.T, p *build.Plan, host *LocalHost) []string {
	t.Helper()
	var paths []string
	var walk func(format.Descriptor)
	walk = func(d format.Descriptor) {
		paths = append(paths, d.Path())
		b, err := os.ReadFile(filepath.Join(host.Dir, filepath.FromSlash(d.Path())))
		if err != nil {
			t.Fatal(err)
		}
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			t.Fatal(err)
		}
		if dir, ok := r.(*format.Directory); ok {
			for _, e := range dir.Entries {
				walk(e.Descriptor())
			}
		} else if _, ok := r.(*format.QueryStats); !ok {
			t.Fatalf("stats dependency %T", r)
		}
	}
	mBytes, err := os.ReadFile(filepath.Join(host.Dir, filepath.FromSlash(p.Manifest.Path)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := format.DecodeManifest(p.Manifest, mBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range m.Languages {
		if l.QueryStats == nil {
			t.Fatal("missing stats root")
		}
		walk(*l.QueryStats)
	}
	return paths
}

func hotDependencyPaths(t *testing.T, p *build.Plan, host *LocalHost) []string {
	t.Helper()
	var paths []string
	var walk func(format.Descriptor)
	walk = func(d format.Descriptor) {
		paths = append(paths, d.Path())
		stored, err := os.ReadFile(filepath.Join(host.Dir, filepath.FromSlash(d.Path())))
		if err != nil {
			t.Fatal(err)
		}
		r, err := format.DecodeRecord(d, stored)
		if err != nil {
			t.Fatal(err)
		}
		switch v := r.(type) {
		case *format.PostingsRoot:
			walk(v.Blocks.Descriptor())
		case *format.Directory:
			for _, child := range v.Entries {
				walk(child.Descriptor())
			}
		}
	}
	for _, profile := range p.Candidate.Postings {
		for _, e := range profile {
			if e.Kind == format.KindPostingsRoot {
				walk(e.Descriptor())
			}
		}
	}
	if len(paths) < 3 {
		t.Fatal("fixture has no complete hot closure")
	}
	return paths
}

// A-SC026-025: retained historical clients need every hot descendant.
func TestHotPublicationRetainedClosureAndGC(t *testing.T) {
	f := newGC(t)
	first, _ := f.publish(upsert(t, "a", "heron heron"), upsert(t, "b", "heron"), upsert(t, "c", "heron"))
	dependencies := hotDependencyPaths(t, first, f.host)
	statsDependencies := statsDependencyPaths(t, first, f.host)
	dependencies = append(dependencies, statsDependencies...)
	historical, err := search.OpenManifest(context.Background(), search.DirFetcher(f.host.Dir), first.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	second, _ := f.publish(upsert(t, "a", "tide"), build.Change{Remove: "b"})
	retained := f.opts(f.now.Add(2 * time.Hour))
	retained.Retain = []format.FileRef{first.Manifest}
	gc, err := PlanGC(f.store, retained)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range dependencies {
		if slices.Contains(gc.Delete, path) {
			t.Fatalf("retained hot dependency scheduled %s", path)
		}
	}
	results, err := historical.Search(context.Background(), "heron", "en")
	if err != nil || len(results) != 3 {
		t.Fatalf("historical hits=%d: %v", len(results), err)
	}
	for _, r := range results {
		if _, err := historical.Fragment(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	// Local disposable fixture only; never collect a real retained generation.
	gc, err = PlanGC(f.store, f.opts(f.now.Add(2*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	var expiredHot int
	for _, path := range dependencies {
		if _, live := second.Candidate.Inventory[path]; !live && slices.Contains(gc.Delete, path) {
			expiredHot++
		}
	}
	var expiredStats int
	for _, path := range statsDependencies {
		if _, live := second.Candidate.Inventory[path]; !live && slices.Contains(gc.Delete, path) {
			expiredStats++
		}
	}
	if expiredStats == 0 {
		t.Fatal("expired stats closure is not collectible")
	}
	if expiredHot == 0 {
		t.Fatal("old hot dependencies not eligible after expiry")
	}
	if err := CollectGarbage(context.Background(), f.store, f.host, gc); err != nil {
		t.Fatal(err)
	}
	paths, err := search.Verify(context.Background(), search.DirFetcher(f.host.Dir))
	if err != nil || len(paths) != len(second.Candidate.Inventory)+1 {
		t.Fatalf("current closure after GC paths%d: %v", len(paths), err)
	}
}
