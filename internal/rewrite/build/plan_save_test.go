package build

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func TestSavedPlanSaveAndConsume(t *testing.T) {
	ctx := context.Background()
	store, old := savedPlanFixture(t)
	oldBytes, err := SavePlan(ctx, store, old)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := store.ReadPlan(ctx)
	if err != nil || !bytes.Equal(raw, oldBytes) {
		t.Fatalf("saved handoff: %v", err)
	}
	if _, err := DecodePlan(ctx, store, raw); err != nil {
		t.Fatal(err)
	}
	next := prepareRequired(t, store, upserts(savedDocument(t, "a", "/a", "tern")), prepareOptions())
	newBytes, err := SavePlan(ctx, store, next)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(ctx, func(tx *state.Locked) error { return tx.RemovePlanIf(oldBytes) }); err != nil {
		t.Fatal(err)
	}
	raw, err = store.ReadPlan(ctx)
	if err != nil || !bytes.Equal(raw, newBytes) {
		t.Fatalf("old cleanup deleted newer handoff: %v", err)
	}
	before := fileSnapshot(t, store.Dir())
	if _, err := SavePlan(ctx, store, old); state.CodeOf(err) != state.CodeConflict {
		t.Fatalf("stale save: %v", err)
	}
	if !equalSnapshots(before, fileSnapshot(t, store.Dir())) {
		t.Fatal("stale save changed files")
	}
	if err := store.WithLock(ctx, func(tx *state.Locked) error { return tx.RemovePlanIf(newBytes) }); err != nil {
		t.Fatal(err)
	}
	if raw, err := store.ReadPlan(ctx); err != nil || raw != nil {
		t.Fatalf("matching handoff not consumed: %v", err)
	}
}

func TestSavedPlanSaveFaultBoundaries(t *testing.T) {
	for _, operation := range []string{"written", "file-synced", "renamed", "directory-synced"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			store, old := savedPlanFixture(t)
			oldBytes, err := SavePlan(ctx, store, old)
			if err != nil {
				t.Fatal(err)
			}
			next := prepareRequired(t, store, upserts(savedDocument(t, "a", "/a", "tern")), prepareOptions())
			expected := encodeRequired(t, next)
			injected := errors.New("handoff boundary")
			hit := false
			faulty, err := state.Open(store.Dir(), store.OutputDir(), state.WithFaultHook(func(event state.Event) error {
				if event.Path == "plan.json" && event.Operation == operation {
					hit = true
					return injected
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := SavePlan(ctx, faulty, next); !errors.Is(err, injected) || !hit {
				t.Fatalf("fault not exercised: %v", err)
			}
			actual, err := store.ReadPlan(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if operation == "written" || operation == "file-synced" {
				if !bytes.Equal(actual, oldBytes) {
					t.Fatal("pre-rename failure replaced handoff")
				}
			} else if !bytes.Equal(actual, expected) {
				t.Fatal("post-rename handoff not complete")
			}
			files, err := os.ReadDir(store.Dir())
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				if len(file.Name()) >= 7 && file.Name()[:7] == ".tsuri-" {
					t.Fatal("temporary handoff leaked")
				}
			}
			if _, err := SavePlan(ctx, store, next); err != nil {
				t.Fatal(err)
			}
			if _, err := DecodePlan(ctx, store, expected); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSavedPlanFileCapabilityAndCancellation(t *testing.T) {
	ctx := context.Background()
	store, plan := savedPlanFixture(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(store.Dir(), "plan.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadPlan(ctx); state.CodeOf(err) != state.CodeCorruptState {
		t.Fatalf("followed handoff symlink: %v", err)
	}
	if _, err := SavePlan(ctx, store, plan); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "preserve" {
		t.Fatalf("wrote outside store: %v", err)
	}
	var expired *state.Locked
	if err := store.WithLock(ctx, func(tx *state.Locked) error { expired = tx; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := expired.WritePlan([]byte("invalid")); state.CodeOf(err) != state.CodeInvalidPlan {
		t.Fatalf("expired lock wrote handoff: %v", err)
	}
	before := fileSnapshot(t, store.Dir())
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := SavePlan(cancelled, store, plan); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled save: %v", err)
	}
	if !equalSnapshots(before, fileSnapshot(t, store.Dir())) {
		t.Fatal("cancelled save changed files")
	}
}
