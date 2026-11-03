package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func TestExportLargeClient(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	source, dest := filepath.Join(root, "public"), filepath.Join(root, "export")
	extraction, err := analysis.ExtractHTML("a", []byte(layoutHTML("Heron", "heron")))
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{1}, format.MaxStoredSize+1)
	sum := sha256.Sum256(data)
	asset := format.Asset{Path: "client/0123456789abcdef/core.wasm", Digest: format.Digest(fmt.Sprintf("%x", sum)), Size: uint32(len(data))}
	generation, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "audit", Revision: 1, Assets: []format.Asset{asset}}, []index.Document{{ID: 1, URL: "/a", Extraction: extraction}})
	if err != nil {
		t.Fatal(err)
	}
	output, err := index.NewOutput(ctx, generation, nil, []index.AssetFile{{Path: asset.Path, Bytes: data}})
	if err != nil {
		t.Fatal(err)
	}
	if err := output.Write(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Verify(ctx, fileFetcher(source)); err != nil {
		t.Fatal(err)
	}
	layoutSuccess(t, "export", "--out", source, "--dest", dest)
	if _, err := search.Verify(ctx, fileFetcher(dest)); err != nil {
		t.Fatalf("exported large-client closure: %v", err)
	}
}
