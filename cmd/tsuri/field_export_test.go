package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func TestFieldFullExportClosure(t *testing.T) {
	ctx := context.Background()
	extraction, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(ctx, state.New("field-export", state.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: extraction}}}, sink, build.WithSearchableFields([]string{"description"}))
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	destination := filepath.Join(t.TempDir(), "export")
	sink["head.json"] = p.Head
	for path, data := range sink {
		filename := filepath.Join(source, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	cli(t, "export", "--out", source, "--dest", destination)
	original, err := search.Verify(ctx, search.DirFetcher(source))
	if err != nil {
		t.Fatal(err)
	}
	copied, err := search.Verify(ctx, search.DirFetcher(destination))
	if err != nil || !reflect.DeepEqual(original, copied) || len(copied) != len(p.Candidate.Inventory)+1 {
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
			t.Fatalf("field export differs %s", path)
		}
	}
	e, err := search.Open(ctx, search.DirFetcher(destination))
	if err != nil {
		t.Fatal(err)
	}
	hits, err := e.Search(ctx, `"heron title"`, "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("exported title query: %+v %v", hits, err)
	}
	if _, _, err := e.Data(ctx, hits[0].Reference()); err != nil {
		t.Fatal(err)
	}
}
