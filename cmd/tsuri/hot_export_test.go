package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/tree"
)

// A-SC026-025: export includes every sparse statistics and posting dependency.
func TestHotFullExportClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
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
	var profilePaths []string
	for _, pref := range generation.Manifest.Profiles {
		profilePaths = append(profilePaths, pref.Index.Path())
		pi := generation.ProfileIndexes[pref.Name]
		for _, entry := range pi.Terms.Entries {
			profilePaths = append(profilePaths, entry.Child.Path())
		}
	}
	if postings < 1 || len(profilePaths) < 2 {
		t.Fatalf("fixture needs chunked postings and profile routes: routes=%d postings=%d", len(profilePaths), postings)
	}
	output, err := index.NewOutput(ctx, generation, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := output.Write(ctx, source); err != nil {
		t.Fatal(err)
	}
	layoutSuccess(t, "export", "--index-dir", source, "--dest", destination)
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
	for _, path := range profilePaths {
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
