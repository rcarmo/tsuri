package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestRecordGenerationRemoveLastDocument(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	extraction, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	options := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	first, err := PrepareRecordGeneration(ctx, store, parent, []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Extraction: extraction}}}, nil, options, "empty-corpus", nil)
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = store.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return first.Files[d.Path()], nil }
	empty, err := PrepareRecordGeneration(ctx, store, parent, []Change{{Remove: "a"}}, nil, options, "empty-corpus", source)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := store.Get(ctx, empty.Delta.Root(), "generation/current")
	if err != nil {
		t.Fatal(err)
	}
	var generation recordGenerationState
	if err = json.Unmarshal(b, &generation); err != nil {
		t.Fatal(err)
	}
	if len(generation.Manifest.Languages) != 0 {
		t.Fatalf("expected empty language registry, got %d", len(generation.Manifest.Languages))
	}
	if err = generation.Manifest.Validate(); err != nil {
		t.Fatalf("empty manifest invalid: %v", err)
	}
}

func TestRecordGenerationRejectsMigrationCases(t *testing.T) {
	for _, mode := range []string{"missing", "schema", "lineage"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			store := state.RecordStore{Dir: t.TempDir()}
			parent, err := store.Verify(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			extraction, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
			if err != nil {
				t.Fatal(err)
			}
			options := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
			first, err := PrepareRecordGeneration(ctx, store, parent, []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Extraction: extraction}}}, nil, options, "migration", nil)
			if err != nil {
				t.Fatal(err)
			}
			parent, _, err = store.CommitDelta(ctx, first.Delta)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "missing" {
				delta, _, e := store.PrepareDelta(ctx, parent, []state.RecordChange{{Key: "generation/current", Delete: true}})
				if e != nil {
					t.Fatal(e)
				}
				parent, _, err = store.CommitDelta(ctx, delta)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				b, _, e := store.Get(ctx, parent.Root(), "generation/current")
				if e != nil {
					t.Fatal(e)
				}
				var current recordGenerationState
				if e = json.Unmarshal(b, &current); e != nil {
					t.Fatal(e)
				}
				if mode == "lineage" {
					current.Manifest.Lineage = "changed"
				} else {
					current.Manifest.Schema = format.QueryManifestSchema
					for i := range current.Manifest.Languages {
						lang := &current.Manifest.Languages[i]
						var body *format.FieldRoot
						for j := range lang.Fields {
							if lang.Fields[j].Name == "body" {
								body = &lang.Fields[j]
							}
						}
						if body == nil {
							t.Fatal("body field missing")
						}
						lang.Postings = body.Postings
						stats := body.QueryStats
						lang.QueryStats = &stats
						lang.Fields = nil
					}
				}
				manifest, e := format.EncodeJSON(current.Manifest)
				if e != nil {
					t.Fatal(e)
				}
				sum := sha256.Sum256(manifest)
				digest := hex.EncodeToString(sum[:])
				oldHead, e := format.DecodeHead(current.Head)
				if e != nil {
					t.Fatal(e)
				}
				oldHead.Manifest = format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(manifest))}
				current.Head, e = format.EncodeJSON(oldHead)
				if e != nil {
					t.Fatal(e)
				}
				record, e := json.Marshal(current)
				if e != nil {
					t.Fatal(e)
				}
				delta, _, e := store.PrepareDelta(ctx, parent, []state.RecordChange{{Key: "generation/current", Value: record}})
				if e != nil {
					t.Fatal(e)
				}
				parent, _, err = store.CommitDelta(ctx, delta)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err = PrepareRecordGeneration(ctx, store, parent, nil, nil, options, "migration", nil); err == nil {
				t.Fatalf("%s change did not require migration", mode)
			}
		})
	}
}
