package publish

import (
	"context"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

func TestSpooledPlanRejectedBeforeHost(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "out"))
	if err != nil {
		t.Fatal(err)
	}
	spool, err := build.NewChangeSpool(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	extraction, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	doc := build.Document{SourceKey: "a", URL: "/a", Title: "A", Extraction: extraction}
	if err := spool.Append(ctx, build.Change{Upsert: &doc}); err != nil {
		t.Fatal(err)
	}
	if err := spool.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	plan, err := build.PrepareSpooled(ctx, store, spool, build.Options{Lineage: "spooled"})
	if err != nil {
		t.Fatal(err)
	}
	before := objectFiles(t, store)
	if err := CheckPlan(ctx, store, plan); err == nil {
		t.Fatal("accepted unverified spool plan")
	}
	if !sameJSON(before, objectFiles(t, store)) {
		t.Fatal("rejection changed store")
	}
}
