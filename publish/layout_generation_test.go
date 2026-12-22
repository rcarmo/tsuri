package publish

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// TestSC070FullGenerationTransitions audits each incremental candidate and its
// independently assembled full generation, using the same fixed IDs.
func TestSC070FullGenerationTransitions(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	host := openHost(t, store.OutputDir(), LocalHostOptions{})
	opts := build.Options{Lineage: "layout-generation"}
	const count = 16
	docs := make([]build.Document, count)
	live := make([]bool, count)
	changes := make([]build.Change, count)
	for i := range docs {
		text, err := analysis.ExtractText(fmt.Sprintf("heron bird number %d", i), "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		docs[i] = build.Document{SourceKey: fmt.Sprintf("key-%03d", i), URL: fmt.Sprintf("/doc-%03d", i), Title: fmt.Sprintf("Title %d", i), Extraction: text}
		live[i] = true
		changes[i] = build.Change{Upsert: &docs[i]}
	}
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	rng := rand.New(rand.NewPCG(70, 71))
	removals, upserts := 0, 0
	for generation := 0; generation <= 12; generation++ {
		if generation > 0 {
			i := rng.IntN(count)
			if generation%3 == 0 && live[i] {
				live[i] = false
				removals++
				changes = []build.Change{{Remove: docs[i].SourceKey}}
			} else {
				upserts++
				text, err := analysis.ExtractText(fmt.Sprintf("heron updated generation %d document %d", generation, i), "en", 24)
				if err != nil {
					t.Fatal(err)
				}
				docs[i].Extraction = text
				live[i] = true
				changes = []build.Change{{Upsert: &docs[i]}}
			}
		}
		plan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changes}, opts)
		if err != nil || plan.Unchanged {
			t.Fatalf("generation %d prepare: unchanged=%v err=%v", generation, plan != nil && plan.Unchanged, err)
		}
		assigned := make([]index.Document, 0, count)
		for i, doc := range docs {
			if live[i] {
				assigned = append(assigned, index.Document{ID: uint32(i), URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
			}
		}
		full, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: plan.Pointer.Lineage, Revision: plan.Pointer.Revision, Assets: plan.Manifest.Assets}, assigned)
		if err != nil {
			t.Fatal(generation, err)
		}
		if full.ManifestObject.Descriptor != plan.ManifestObject.Descriptor || !bytes.Equal(full.ManifestObject.Stored, plan.ManifestObject.Stored) {
			t.Fatalf("generation %d incremental/full manifest differs", generation)
		}
		for _, object := range full.Objects {
			got, err := plan.Reader()(ctx, object.Descriptor)
			if err != nil || !bytes.Equal(got, object.Stored) {
				t.Fatalf("generation %d incremental/full object %s: %v", generation, object.Descriptor.Path(), err)
			}
		}
		incremental, err := plan.Output(ctx, nil)
		if err != nil {
			t.Fatal(generation, err)
		}
		rebuild, err := index.NewOutput(ctx, full, nil, nil)
		if err != nil {
			t.Fatal(generation, err)
		}
		incPath := filepath.Join(base, fmt.Sprintf("incremental-%02d", generation))
		fullPath := filepath.Join(base, fmt.Sprintf("full-%02d", generation))
		if err := incremental.Write(ctx, incPath); err != nil {
			t.Fatal(generation, err)
		}
		if err := rebuild.Write(ctx, fullPath); err != nil {
			t.Fatal(generation, err)
		}
		verify := func(dir string) []string {
			paths, err := search.Verify(ctx, nativeFetcher(func(_ context.Context, path string, limit int64) ([]byte, error) {
				raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
				if int64(len(raw)) > limit {
					return nil, fmt.Errorf("oversized response")
				}
				return raw, err
			}))
			if err != nil {
				t.Fatalf("generation %d verify %s: %v", generation, dir, err)
			}
			return paths
		}
		incPaths, fullPaths := verify(incPath), verify(fullPath)
		if !slices.Equal(incPaths, fullPaths) {
			t.Fatalf("generation %d verified closure differs", generation)
		}
		for _, path := range incPaths {
			incBytes, incErr := os.ReadFile(filepath.Join(incPath, filepath.FromSlash(path)))
			fullBytes, fullErr := os.ReadFile(filepath.Join(fullPath, filepath.FromSlash(path)))
			if incErr != nil || fullErr != nil || !bytes.Equal(incBytes, fullBytes) {
				t.Fatalf("generation %d verified bytes differ at %s: %v / %v", generation, path, incErr, fullErr)
			}
		}
		nativeCommit(t, store, plan, host, now)
		now = now.Add(time.Minute)
	}
	if removals == 0 || upserts == 0 {
		t.Fatalf("missing transition type: %d removals, %d upserts", removals, upserts)
	}
}
