//go:build bdd

package bdd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/browsercore"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// TestMultiEngineSearch exercises the ordinary assets in installed engines.
func TestMultiEngineSearch(t *testing.T)      { multiEngineSearch(t, false) }
func TestMultiEngineFieldSearch(t *testing.T) { multiEngineSearch(t, true) }

func multiEngineSearch(t *testing.T, fields bool) {
	ctx := context.Background()
	sink := build.MemorySink{}
	var changes []build.Change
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
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: name, URL: "/" + name + ".html", Title: title, Extraction: ext}})
	}
	assets, err := client.Files()
	if err != nil {
		t.Fatal(err)
	}
	options := []build.Option{build.WithClient(assets)}
	if fields {
		options = append(options, build.WithSearchableFields(nil))
	}
	p, err := build.Prepare(ctx, state.New("multi-engine", state.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}), changes, sink, options...)
	if err != nil {
		t.Fatal(err)
	}
	sink["head.json"] = p.Head
	e, err := search.Open(ctx, &search.MapFetcher{Files: sink})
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
	var walk func(format.Descriptor)
	walk = func(d format.Descriptor) {
		r, err := format.DecodeRecord(d, sink[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		switch v := r.(type) {
		case *format.Directory:
			for _, en := range v.Entries {
				walk(en.Descriptor())
			}
		case *format.PostingsRoot:
			if v.Key == "heron" {
				var blocks func(format.Descriptor)
				blocks = func(d format.Descriptor) {
					r, err := format.DecodeRecord(d, sink[d.Path()])
					if err != nil {
						t.Fatal(err)
					}
					if dir, ok := r.(*format.Directory); ok {
						for _, en := range dir.Entries {
							blocks(en.Descriptor())
						}
					} else {
						fault = d.Path()
					}
				}
				blocks(v.Blocks.Descriptor())
			}
		}
	}
	root := e.Manifest().Languages[0].Postings
	if fields {
		root = e.Manifest().Languages[0].Fields[0].Postings
	}
	walk(root)
	if fault == "" {
		t.Fatal("no hot fault block")
	}
	prov, err := client.ReadProvenance()
	if err != nil {
		t.Fatal(err)
	}
	bundle := map[string]any{"files": sink, "expected": expected, "fault": fault, "build": prov.BuildID, "head": json.RawMessage(p.Head), "fields": fields}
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
