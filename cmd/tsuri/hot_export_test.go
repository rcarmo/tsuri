package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
)

// A-SC026-025: export must carry the complete wrapper tree to an empty target.
func TestHotFullExportClosure(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source"), filepath.Join(dir, "export")
	var docs []index.Document
	for i, body := range []string{"heron heron", "heron", "heron"} {
		e, err := analysis.ExtractHTML("fixture", []byte(`<html lang="en"><body><p>`+body+`</p></body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, index.Document{ID: uint32(i * 8), URL: []string{"/a", "/b", "/c"}[i], Extraction: e})
	}
	generation, err := index.Build(docs, index.Options{Lineage: "export-hot", Revision: 1, LeafBytes: 1, DocsPerLeaf: 4, Fanout: 2})
	if err != nil {
		t.Fatal(err)
	}
	var statsPaths []string
	var walkStats func(format.Descriptor)
	walkStats = func(d format.Descriptor) {
		statsPaths = append(statsPaths, d.Path())
		r, err := format.DecodeRecord(d, generation.Files[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		if dir, ok := r.(*format.Directory); ok {
			for _, e := range dir.Entries {
				walkStats(e.Descriptor())
			}
		} else if _, ok := r.(*format.QueryStats); !ok {
			t.Fatalf("stats tree has %T", r)
		}
	}
	for _, l := range generation.Manifest.Languages {
		if l.QueryStats == nil {
			t.Fatal("missing stats root")
		}
		walkStats(*l.QueryStats)
	}
	if len(statsPaths) < 4 {
		t.Fatal("fixture has no sparse multi-leaf stats tree")
	}
	if err := generation.Write(source); err != nil {
		t.Fatal(err)
	}
	cli(t, "export", "--out", source, "--dest", destination)
	before, err := search.Verify(context.Background(), search.DirFetcher(source))
	if err != nil {
		t.Fatal(err)
	}
	after, err := search.Verify(context.Background(), search.DirFetcher(destination))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) || len(after) != len(generation.Files)+1 {
		t.Fatalf("export closure source%d destination%d", len(before), len(after))
	}
	for _, path := range statsPaths {
		if !slices.Contains(after, path) {
			t.Fatalf("export omitted stats dependency %s", path)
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
			t.Fatalf("export changed bytes%s", path)
		}
	}
}
