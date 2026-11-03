//go:build bdd

package bdd

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/internal/browsercore"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

// TestMultiEngineSearch exercises the ordinary assets in installed engines.
func TestMultiEngineSearch(t *testing.T)      { multiEngineSearch(t, false) }
func TestMultiEngineFieldSearch(t *testing.T) { multiEngineSearch(t, true) }

func multiEngineSearch(t *testing.T, fields bool) {
	ctx := context.Background()
	sink := map[string][]byte{}
	var documents []index.Document
	for i, body := range []string{"heron heron marsh", "heron water", "heron river", "heron", "heron meadow", "other egret"} {
		name := string(rune('a' + i))
		ext, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body data-tsuri-filter="tag:marsh" data-tsuri-sort="rank:`+name+`"><p>`+body+`</p></body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		title := name
		if fields && i == 4 {
			ext, err = analysis.ExtractHTML(name, []byte(`<html lang="en"><body data-tsuri-filter="tag:marsh" data-tsuri-sort="rank:`+name+`">body only</body></html>`))
			if err != nil {
				t.Fatal(err)
			}
			title = "heron <tag>"
		}
		documents = append(documents, index.Document{ID: uint32(i), URL: "/" + name + ".html", Title: title, Extraction: ext})
	}
	assets, err := client.Files()
	if err != nil {
		t.Fatal(err)
	}
	prov, err := client.ReadProvenance()
	if err != nil {
		t.Fatal(err)
	}
	assetRefs := []format.Asset{}
	for _, asset := range assets {
		path := "client/" + prov.BuildID + "/" + asset.Name
		sink[path] = asset.Data
		info := prov.Assets[asset.Name]
		assetRefs = append(assetRefs, format.Asset{Path: path, Digest: format.Digest(info.Digest), Size: uint32(len(asset.Data))})
	}
	generation, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "multi-engine", Revision: 1, Assets: assetRefs}, documents)
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range generation.Objects {
		sink[object.Descriptor.Path()] = object.Stored
	}
	manifest := generation.ManifestObject
	sink[manifest.Descriptor.Path()] = manifest.Stored
	entryPath := "client/" + prov.BuildID + "/tsuri.js"
	head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: manifest.Descriptor.Path(), Digest: manifest.Descriptor.Digest, Size: manifest.Descriptor.StoredSize}, Client: &format.FileRef{Path: entryPath, Digest: format.Digest(prov.Assets["tsuri.js"].Digest), Size: uint32(len(sink[entryPath]))}})
	if err != nil {
		t.Fatal(err)
	}
	sink["head.json"] = head
	e, err := search.Open(ctx, multiEngineFiles(sink))
	if err != nil {
		t.Fatal(err)
	}
	type expectedHit struct {
		ID    uint32  `json:"id"`
		Score float64 `json:"score"`
		Data  any     `json:"data"`
	}
	expected := map[string][]expectedHit{}
	for _, q := range []string{"heron", "hero*", `"heron heron"`} {
		rs, err := e.Search(ctx, q, "en")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			resolved, f, err := e.Data(ctx, r.Reference())
			if err != nil {
				t.Fatal(err)
			}
			// Body/excerpt vectors are checked separately by SC004; use public URL/title here.
			data, err := browsercore.Data(resolved, f)
			if err != nil {
				t.Fatal(err)
			}
			expected[q] = append(expected[q], expectedHit{r.DocID, r.Score, data})
		}
	}
	var fault string
	// The six-document fixture has a leaf root. Fault the body term route;
	// chunked posting closure has its own larger browser acceptance fixture.
	for _, field := range generation.Manifest.Profiles[0].Fields {
		if field.Name != "body" {
			continue
		}
		if field.Terms.Level != 1 {
			t.Fatal("multi-engine fixture requires a leaf term root")
		}
		for _, entry := range field.Terms.Entries {
			key := format.TextKey("heron")
			if format.Compare(entry.Low, key) <= 0 && format.Compare(entry.High, key) >= 0 {
				fault = entry.Child.Path()
			}
		}
	}
	if fault == "" {
		t.Fatal("no body term fault leaf")
	}
	bundle := map[string]any{"files": sink, "expected": expected, "fault": fault, "build": prov.BuildID, "head": json.RawMessage(head), "fields": fields}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fixture.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bun", "../../tools/browser-search-check.ts", path)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}

type multiEngineFiles map[string][]byte

func (f multiEngineFiles) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, ok := f[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("fixture fetch exceeds limit")
	}
	return append([]byte(nil), b...), nil
}
