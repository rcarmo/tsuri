package main

import (
	"bytes"
	"context"
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"path/filepath"
	"testing"
)

func TestExportLargeClient(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := state.DirStore{Dir: filepath.Join(dir, "private")}
	host := &publish.LocalHost{Dir: filepath.Join(dir, "public")}
	extraction, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	assets := []format.ClientFile{}
	for _, name := range format.ClientNames {
		data := []byte("asset")
		if name == "core.wasm" {
			data = bytes.Repeat([]byte{1}, format.MaxStoredSize+1)
		}
		assets = append(assets, format.ClientFile{Name: name, Data: data})
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(ctx, state.New("audit", build.Defaults(state.Options{})), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: extraction}}}, sink, build.WithClient(assets))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := publish.Publish(ctx, store, host, p, sink, publish.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Verify(ctx, search.DirFetcher(host.Dir)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	dest := filepath.Join(dir, "export")
	if err := runExport(ctx, []string{"--out", host.Dir, "--dest", dest}, &out); err != nil {
		t.Fatalf("valid large client could not export: %v", err)
	}
	if _, err := search.Verify(ctx, search.DirFetcher(dest)); err != nil {
		t.Fatalf("exported client closure: %v", err)
	}
}
