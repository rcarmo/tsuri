package main

import (
	"context"
	"gitea.local/rcarmo/tsuri/search"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordUpdateCLI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	private := filepath.Join(dir, "private")
	public := filepath.Join(dir, "public")
	if err := os.MkdirAll(site, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "a.html"), []byte("<html lang=en><title>Heron</title><body>fishing</body></html>"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--state", private, "--out", public, "--site", site}
	if _, err := runRecordUpdate(ctx, args); err != nil {
		t.Fatal(err)
	}
	engine, err := search.Open(ctx, search.DirFetcher(public))
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Search(ctx, "heron", "en")
	if err != nil || len(r) != 1 {
		t.Fatalf("title %d %v", len(r), err)
	}
	if _, err = runRecordUpdate(ctx, args); err != nil {
		t.Fatal(err)
	}
}
