package main

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestRecordSearchCLIFields(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join(root, "site")
	private := filepath.Join(root, "private")
	public := filepath.Join(root, "public")
	if err := os.Mkdir(site, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "a.html"), []byte(`<html lang="en"><head><title>Heron</title><meta data-tsuri-meta="description:marsh lagoon"></head><body>river fishing</body></html>`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var out bytes.Buffer
	if _, err := runRecordUpdate(ctx, []string{"--state", private, "--out", public, "--site", site, "--metadata", "description"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct{ text, field string }{{"heron", "title"}, {"lagoon", "meta:description"}, {"fishing", "body"}} {
		out.Reset()
		if err := runSearch(ctx, []string{"--out", public, q.text}, &out); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Results []struct {
				Positions  []uint32       `json:"positions"`
				Highlights []search.Range `json:"highlights"`
				Fields     []struct {
					Name       string         `json:"name"`
					Excerpt    string         `json:"excerpt"`
					Highlights []search.Range `json:"highlights"`
				} `json:"fields"`
			} `json:"results"`
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Results) != 1 {
			t.Fatalf("%s %s", q.text, out.String())
		}
		hit := result.Results[0]
		if len(hit.Fields) != 1 || hit.Fields[0].Name != q.field || hit.Fields[0].Excerpt == "" || len(hit.Fields[0].Highlights) == 0 {
			t.Fatalf("missing field display: %s", out.String())
		}
		if q.field != "body" && (len(hit.Positions) != 0 || len(hit.Highlights) != 0) {
			t.Fatal("invented body positions")
		}
	}
}

func TestRecordUpdateDispatch(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join(root, "site")
	if err := os.Mkdir(site, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "a.html"), []byte(`<html lang="en"><body>heron</body></html>`), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := dispatch(context.Background(), []string{"record-update", "--state", filepath.Join(root, "state"), "--out", filepath.Join(root, "public"), "--site", site}, &out); err != nil {
		t.Fatal(err)
	}
}
