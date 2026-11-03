package build

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

// Model replacement between the public API's snapshot binding and its first
// immutable read. Each snapshot is genuine; replacement takes precedence over
// a concurrent missing-input failure, regardless of its independent cause.
func TestSavedPlanStaleReadFailure(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"parent", "candidate"} {
		t.Run(name, func(t *testing.T) {
			s, p := savedPlanFixture(t)
			var wire savedPlan
			if err := json.Unmarshal(encodeRequired(t, p), &wire); err != nil {
				t.Fatal(err)
			}
			pointer, err := state.DecodePointer(wire.Pointer, false)
			if err != nil {
				t.Fatal(err)
			}
			parent, err := s.Root(ctx)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := s.Candidate(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if name == "parent" {
				commitPrepared(t, s, p)
			} else {
				prepareRequired(t, s, upserts(savedDocument(t, "a", "/a", "tern")), prepareOptions())
			}
			path := filepath.Join(s.Dir(), "objects", string(p.ManifestObject.Descriptor.Digest)+".cbor.gz")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			before := fileSnapshot(t, s.Dir())
			if _, err := readSavedPlan(ctx, s, wire, pointer, parent, candidate); state.CodeOf(err) != state.CodeConflict {
				t.Fatalf("stale read should conflict, got %v", err)
			}
			if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
				t.Fatal("failed read changed private files")
			}
		})
	}
}
