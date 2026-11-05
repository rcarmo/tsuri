package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func TestLayoutSpooledInitial(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron marsh"), "b.html": layoutHTML("Gull", "gull shore")})
	layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site, "--complete")
	store, err := state.Open(private, out)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := store.ReadPlan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	plan, err := build.DecodePlan(context.Background(), store, raw)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Spooled() {
		t.Fatal("CLI did not prepare a spooled plan")
	}
	if err := plan.Close(); err != nil {
		t.Fatal(err)
	}
	layoutSuccess(t, "publish", "--state", private, "--out", out)
	engine, err := search.Open(context.Background(), layoutTestFetcher(out))
	if err != nil {
		t.Fatal(err)
	}
	hits, err := engine.Search(context.Background(), "heron", "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("published search: %v %v", hits, err)
	}
}

func TestLayoutSpooledInitialFailures(t *testing.T) {
	t.Run("partial scan retains staged plan", func(t *testing.T) {
		site, private, out := layoutDirs(t)
		writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
		layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site, "--complete")
		before := layoutInventory(t, private)
		if err := os.Symlink("a.html", filepath.Join(site, "z.html")); err != nil {
			t.Fatal(err)
		}
		var result bytes.Buffer
		if err := dispatch(context.Background(), []string{"prepare", "--state", private, "--out", out, "--site", site, "--complete"}, &result); err == nil {
			t.Fatal("accepted unsafe scan")
		}
		if !reflect.DeepEqual(before, layoutInventory(t, private)) || len(layoutInventory(t, out)) != 0 {
			t.Fatal("failed scan changed state")
		}
	})
	t.Run("initial dry run", func(t *testing.T) {
		site, private, out := layoutDirs(t)
		writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
		result := layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete", "--dry-run")
		if result["dry_run"] != true || len(layoutInventory(t, private)) != 0 || len(layoutInventory(t, out)) != 0 {
			t.Fatal("dry run changed state", result)
		}
	})
}
