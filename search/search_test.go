package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

func doc(t *testing.T, id uint32, url, html string) index.Document {
	t.Helper()
	e, err := analysis.ExtractHTML(url, []byte(html))
	if err != nil {
		t.Fatal(err)
	}
	return index.Document{ID: id, URL: url, Extraction: e}
}

func TestBuildAndSearch(t *testing.T) {
	docs := []index.Document{
		doc(t, 1, "/a", `<html lang="en"><body><p>Salmon swim upstream</p></body></html>`),
		doc(t, 2, "/b", `<html lang="en"><body><p>Salmon salmon river</p></body></html>`),
		doc(t, 3, "/c", `<html lang="en"><body><p>River boats</p></body></html>`),
	}
	out, err := index.Build(docs, index.Options{Lineage: "test", Revision: 1, LeafBytes: 40})
	if err != nil {
		t.Fatal(err)
	}
	f := &MapFetcher{Files: out.Files}
	f.Files["head.json"] = out.Head
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.Search(context.Background(), "salmon", "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].URL != "/b" || res[1].URL != "/a" {
		t.Fatalf("results %+v", res)
	}
	fr, err := e.Fragment(context.Background(), res[0])
	if err != nil || fr.Text != "Salmon salmon river" {
		t.Fatalf("fragment %+v %v", fr, err)
	}
	if paths, err := Verify(context.Background(), f); err != nil || len(paths) != len(f.Files) {
		t.Fatalf("verify %d paths of %d: %v", len(paths), len(f.Files), err)
	}
}
