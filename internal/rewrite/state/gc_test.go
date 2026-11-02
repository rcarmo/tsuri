package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

func TestGCIntentScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "gc-intent", Options: &godog.Options{Format: "progress", Paths: []string{"specs/gc.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		done := false
		sc.Step(`^a private store with a GC intent$`, func() error { done = false; return nil })
		sc.Step(`^the collector has not completed its deletions$`, func() error { done = t.Run("active", TestGCIntentBlocksUntilCompleted); return nil })
		sc.Step(`^the target pointer rename loses its durability response$`, func() error { done = t.Run("settle", TestGCCompletionSettlesTargetRename); return nil })
		sc.Step(`^assertion A-SC010-G00[12] (?:.*)$`, func() error {
			if !done {
				return errors.New("GC intent assertion failed")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("GC intent scenarios failed")
	}
}
func TestGCIntentBlocksUntilCompleted(t *testing.T) {
	s := freshStore(t)
	p := pointerFixture(t, 1)
	intent := GCIntent{Schema: GCSchema, Plan: hashText("plan"), Phase: "active"}
	if err := s.WithLock(ctx, func(tx *Locked) error { return tx.BeginGC(intent) }); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GC(ctx)
	if err != nil || stored == nil || *stored != intent {
		t.Fatal("intent not persisted", stored, err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.CheckReady() }); CodeOf(err) != CodeBlocked {
		t.Fatal("active GC not blocked", err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.WriteCandidate(p) }); CodeOf(err) != CodeBlocked {
		t.Fatal("GC allowed candidate replacement", err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.FinishGC(nil) }); err != nil {
		t.Fatal(err)
	}
	stored, err = s.GC(ctx)
	if err != nil || stored.Phase != "complete" {
		t.Fatal(stored, err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.CheckReady() }); err != nil {
		t.Fatal("completed GC blocked", err)
	}
}
func TestGCIntentSourceAndTargetBindings(t *testing.T) {
	s := freshStore(t)
	commitFixture(t, s, pointerFixture(t, 1))
	root, err := s.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	intent := GCIntent{Schema: GCSchema, Plan: hashText("plan"), Source: root.Digest, Target: root.Digest, Phase: "active"}
	bad := intent
	bad.Source = hashText("wrong")
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.BeginGC(bad) }); CodeOf(err) != CodeConflict {
		t.Fatal("bad source accepted", err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.BeginGC(intent) }); err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.FinishGC(&root.Pointer) }); err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.FinishGC(&root.Pointer) }); err != nil {
		t.Fatal("completion retry", err)
	}
}
func TestGCPrivateInventoryAndDeletion(t *testing.T) {
	s := freshStore(t)
	manifest := format.Manifest{Lineage: "orphan", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking}
	raw, d, err := format.Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.PutObject(raw, d) }); err != nil {
		t.Fatal(err)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0] != d.Digest {
		t.Fatal("inventory", inventory, err)
	}
	unrelated := filepath.Join(s.Dir(), "objects", "keep.txt")
	if err = os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.DeleteObject(d.Digest) }); CodeOf(err) != CodeBlocked {
		t.Fatal("unbound private delete", err)
	}
	intent := GCIntent{Schema: GCSchema, Plan: hashText("orphan-plan"), Phase: "active"}
	if err = s.WithLock(ctx, func(tx *Locked) error {
		if e := tx.BeginGC(intent); e != nil {
			return e
		}
		if e := tx.DeleteObject(d.Digest); e != nil {
			return e
		}
		if e := tx.DeleteObject(d.Digest); e != nil {
			return e
		}
		return tx.FinishGC(nil)
	}); err != nil {
		t.Fatal(err)
	}
	inventory, err = s.Inventory(ctx)
	if err != nil || len(inventory) != 0 {
		t.Fatal(inventory, err)
	}
	if _, err = os.Stat(unrelated); err != nil {
		t.Fatal("unrelated file removed", err)
	}
	if err = os.Symlink(unrelated, filepath.Join(s.Dir(), "objects", string(d.Digest)+".cbor.gz")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Inventory(ctx); CodeOf(err) != CodeCorruptState {
		t.Fatal("nonregular canonical entry accepted", err)
	}
}
func TestGCCompletionSettlesTargetRename(t *testing.T) {
	injected := errors.New("GC durability fault")
	armed := false
	fired := false
	s := freshStore(t, WithFaultHook(func(event Event) error {
		if armed && !fired && event.Operation == "renamed" && event.Path == "root.json" {
			fired = true
			return injected
		}
		return nil
	}))
	commitFixture(t, s, pointerFixture(t, 1))
	commitFixture(t, s, pointerFixture(t, 2))
	root, err := s.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target := root.Pointer
	target.Retained = append([]Generation{}, target.Retained[1:]...)
	bytes, err := EncodePointer(target)
	if err != nil {
		t.Fatal(err)
	}
	intent := GCIntent{Schema: GCSchema, Plan: hashText("collect"), Source: root.Digest, Target: sum(bytes), Phase: "active"}
	if err = s.WithLock(ctx, func(tx *Locked) error {
		if e := tx.BeginGC(intent); e != nil {
			return e
		}
		armed = true
		return tx.FinishGC(&target)
	}); !errors.Is(err, injected) {
		t.Fatal("fault not reached", err)
	}
	if err = s.WithLock(ctx, func(tx *Locked) error { return tx.CheckReady() }); err != nil {
		t.Fatal("target rename did not settle", err)
	}
	stored, err := s.GC(ctx)
	if err != nil || stored.Phase != "complete" {
		t.Fatal(stored, err)
	}
}
