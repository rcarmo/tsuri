package publish

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

func spooledPlanFixture(t *testing.T) (*state.Store, *build.Plan, *build.ChangeSpool, string) {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "out"))
	if err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	spool, err := build.NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = spool.Close() })
	for _, key := range []string{"a", "b"} {
		extraction, err := analysis.ExtractText("alpha beta "+key, "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		doc := build.Document{SourceKey: key, URL: "/" + key, Title: key, Extraction: extraction}
		if err := spool.Append(ctx, build.Change{Upsert: &doc}); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	plan, err := build.PrepareSpooled(ctx, store, spool, build.Options{Lineage: "spooled"})
	if err != nil {
		t.Fatal(err)
	}
	return store, plan, spool, scratch
}

func TestSpooledPlanHandoff(t *testing.T) {
	ctx := context.Background()
	store, original, spool, _ := spooledPlanFixture(t)
	raw, err := build.SavePlan(ctx, store, original)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(store.Dir(), store.OutputDir())
	if err != nil {
		t.Fatal(err)
	}
	stored, err := reopened.ReadPlan(ctx)
	if err != nil || !bytes.Equal(stored, raw) {
		t.Fatalf("saved handoff: %v", err)
	}
	plan, err := build.DecodePlan(ctx, reopened, stored)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if !plan.Spooled() || !reflect.DeepEqual(plan.Pointer, original.Pointer) {
		t.Fatal("reopened plan differs")
	}
	reencoded, err := build.EncodePlan(plan)
	if err != nil || !bytes.Equal(raw, reencoded) {
		t.Fatalf("handoff roundtrip: %v", err)
	}
	if err := CheckPlan(ctx, reopened, plan); err != nil {
		t.Fatal(err)
	}
	host := &protocolHost{Host: openHost(t, reopened.OutputDir(), LocalHostOptions{})}
	receipt, err := Publish(ctx, reopened, host, plan, Options{Verify: VerifyCandidate})
	if err != nil || receipt == nil || !receipt.Verified {
		t.Fatalf("reopened publication: %v %v", receipt, err)
	}
}

func TestSpooledPlanVerification(t *testing.T) {
	ctx := context.Background()
	t.Run("verify and publish", func(t *testing.T) {
		store, plan, _, _ := spooledPlanFixture(t)
		before := objectFiles(t, store)
		if err := CheckPlan(ctx, store, plan); err != nil {
			t.Fatal(err)
		}
		if !sameJSON(before, objectFiles(t, store)) {
			t.Fatal("verification changed store")
		}
		host := &protocolHost{Host: openHost(t, store.OutputDir(), LocalHostOptions{})}
		receipt, err := Publish(ctx, store, host, plan, Options{Verify: VerifyCandidate})
		if err != nil || receipt == nil || !receipt.Verified {
			t.Fatalf("publish: %v %v", receipt, err)
		}
	})
	t.Run("forged candidate", func(t *testing.T) {
		store, plan, _, _ := spooledPlanFixture(t)
		plan.Changes.Changes[0].Upsert.URL = "/forged"
		host := &protocolHost{Host: openHost(t, store.OutputDir(), LocalHostOptions{})}
		if receipt, err := Publish(ctx, store, host, plan, Options{Verify: VerifyCandidate}); err == nil || receipt != nil {
			t.Fatal("accepted forged plan")
		}
		if len(host.events) != 0 {
			t.Fatal("host operation before rejection", host.events)
		}
	})
	t.Run("omitted input", func(t *testing.T) {
		store, plan, _, _ := spooledPlanFixture(t)
		plan.Changes.Changes = plan.Changes.Changes[:1]
		if err := CheckPlan(ctx, store, plan); err == nil {
			t.Fatal("accepted omitted input")
		}
	})
	t.Run("scratch corruption", func(t *testing.T) {
		store, plan, _, scratch := spooledPlanFixture(t)
		entries, err := os.ReadDir(scratch)
		if err != nil || len(entries) != 1 {
			t.Fatalf("scratch entries: %v %v", entries, err)
		}
		if err := os.Truncate(filepath.Join(scratch, entries[0].Name(), "changes"), 0); err != nil {
			t.Fatal(err)
		}
		host := &protocolHost{Host: openHost(t, store.OutputDir(), LocalHostOptions{})}
		if receipt, err := Publish(ctx, store, host, plan, Options{Verify: VerifyCandidate}); err == nil || receipt != nil {
			t.Fatal("accepted corrupt input")
		}
		if len(host.events) != 0 {
			t.Fatal("host operation before rejection", host.events)
		}
	})
	t.Run("closed spool", func(t *testing.T) {
		store, plan, spool, _ := spooledPlanFixture(t)
		if err := spool.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckPlan(ctx, store, plan); err == nil {
			t.Fatal("accepted closed spool")
		}
	})
}
