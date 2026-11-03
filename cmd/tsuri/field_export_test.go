package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func TestFieldFullExportClosure(t *testing.T) {
	ctx := context.Background()
	extraction, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	generation, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "field-export", Revision: 1, Metadata: []string{"description"}}, []index.Document{{ID: 1, URL: "/a", Title: "heron title", Extraction: extraction}})
	if err != nil {
		t.Fatal(err)
	}
	source, destination := filepath.Join(t.TempDir(), "source"), filepath.Join(t.TempDir(), "export")
	output, err := index.NewOutput(ctx, generation, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := output.Write(ctx, source); err != nil {
		t.Fatal(err)
	}
	layoutSuccess(t, "export", "--out", source, "--dest", destination)
	original, err := search.Verify(ctx, fileFetcher(source))
	if err != nil {
		t.Fatal(err)
	}
	copied, err := search.Verify(ctx, fileFetcher(destination))
	if err != nil || !reflect.DeepEqual(original, copied) || len(copied) != len(generation.Objects)+1 {
		t.Fatalf("A-SC029-038 field export closure: %d %v", len(copied), err)
	}
	for _, path := range copied {
		a, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(destination, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("field export differs: %s", path)
		}
	}
	engine, err := search.Open(ctx, fileFetcher(destination))
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`"heron title"`, "marsh", "body"} {
		hits, err := engine.Search(ctx, query, "en")
		if err != nil || len(hits) != 1 {
			t.Fatalf("exported field query %q: %v %v", query, hits, err)
		}
		if _, _, err := engine.Data(ctx, hits[0].Reference()); err != nil {
			t.Fatal(err)
		}
	}
}
