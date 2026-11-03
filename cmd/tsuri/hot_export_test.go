package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// A-SC026-025: export includes every sparse statistics and posting dependency.
func TestHotFullExportClosure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	source, destination := filepath.Join(root, "source"), filepath.Join(root, "export")
	var extractions []analysis.Extraction
	for _, body := range []string{"heron heron", "heron", "heron"} {
		extraction, err := analysis.ExtractHTML("fixture", []byte(layoutHTML("", body)))
		if err != nil {
			t.Fatal(err)
		}
		extractions = append(extractions, extraction)
	}
	var documents []index.Document
	for i := range 5000 {
		documents = append(documents, index.Document{ID: 1 + uint32(i*8), URL: fmt.Sprintf("/%d", i), Extraction: extractions[i%len(extractions)]})
	}
	generation, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "export-hot", Revision: 1}, documents)
	if err != nil {
		t.Fatal(err)
	}
	objects := map[format.Digest]tree.Object{}
	postings := 0
	for _, object := range generation.Objects {
		objects[object.Descriptor.Digest] = object
		if object.Descriptor.Kind == format.KindPostingChunk {
			postings++
		}
	}
	var statsPaths []string
	leaves := 0
	var walkStats func(format.Descriptor)
	walkStats = func(descriptor format.Descriptor) {
		statsPaths = append(statsPaths, descriptor.Path())
		object, ok := objects[descriptor.Digest]
		if !ok {
			t.Fatal("missing statistics dependency")
		}
		record, err := format.DecodeRecord(object.Stored, descriptor, format.Context{})
		if err != nil {
			t.Fatal(err)
		}
		switch value := record.(type) {
		case *format.Node:
			for _, entry := range value.Entries {
				walkStats(entry.Child)
			}
		case *format.StatsLeaf:
			leaves++
		default:
			t.Fatalf("unexpected statistics record: %T", record)
		}
	}
	for _, profile := range generation.Manifest.Profiles {
		for _, entry := range profile.Stats.Entries {
			walkStats(entry.Child)
		}
	}
	if leaves < 2 || postings < 2 {
		t.Fatalf("fixture needs actual chunked routes: stats=%d postings=%d", leaves, postings)
	}
	output, err := index.NewOutput(ctx, generation, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := output.Write(ctx, source); err != nil {
		t.Fatal(err)
	}
	layoutSuccess(t, "export", "--out", source, "--dest", destination)
	before, err := search.Verify(ctx, fileFetcher(source))
	if err != nil {
		t.Fatal(err)
	}
	after, err := search.Verify(ctx, fileFetcher(destination))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) || len(after) != len(generation.Objects)+1 {
		t.Fatalf("export closure source%d destination%d", len(before), len(after))
	}
	for _, path := range statsPaths {
		if !slices.Contains(after, path) {
			t.Fatalf("export omitted statistics dependency: %s", path)
		}
	}
	for _, path := range before {
		a, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(destination, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(a, b) {
			t.Fatalf("export changed bytes: %s", path)
		}
	}
	engine, err := search.Open(ctx, fileFetcher(destination))
	if err != nil {
		t.Fatal(err)
	}
	response, err := engine.Query(ctx, search.Request{Text: "heron", Profile: "en", Page: &search.Page{Limit: 1000}})
	if err != nil || response.Total != 5000 || len(response.Results) != 1000 {
		t.Fatalf("exported chunked query: total%d page%d %v", response.Total, len(response.Results), err)
	}
}
