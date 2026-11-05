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
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/browsercore"
	"gitea.local/rcarmo/tsuri/search"
)

// TestMultiEngineSearch exercises the ordinary assets in installed engines.
func TestMultiEngineSearch(t *testing.T)      { multiEngineSearch(t, false) }
func TestMultiEngineFieldSearch(t *testing.T) { multiEngineSearch(t, true) }

func multiEngineSearch(t *testing.T, fields bool) {
	ctx := context.Background()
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
	fixture, err := buildBrowserGeneration(ctx, "multi-engine", nil, documents)
	if err != nil {
		t.Fatal(err)
	}
	generation, sink, head := fixture.Generation, fixture.Files, fixture.Head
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
		if generation.Manifest.Profiles[0].Terms.Level != 1 {
			t.Fatal("multi-engine fixture requires a leaf term root")
		}
		for _, entry := range generation.Manifest.Profiles[0].Terms.Entries {
			key := format.TermKey("heron", "body")
			if format.Compare(entry.Low, key) <= 0 && format.Compare(entry.High, key) >= 0 {
				fault = entry.Child.Path()
			}
		}
	}
	if fault == "" {
		t.Fatal("no body term fault leaf")
	}
	bundle := map[string]any{"files": sink, "expected": expected, "fault": fault, "build": fixture.BuildID, "head": json.RawMessage(head), "fields": fields}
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

// TestMultiEngineReviewed compares ordinary WASM output with handwritten vectors.
func TestMultiEngineReviewed(t *testing.T) {
	files := map[string][]byte{}
	var sessions []map[string]any
	add := func(kind string, fixture browserGeneration, values map[string]any) {
		for path, bytes := range fixture.Files {
			files[path] = bytes
		}
		values["kind"], values["head"] = kind, json.RawMessage(fixture.Head)
		sessions = append(sessions, values)
	}
	for _, profile := range []string{"unknown", "en", "pt"} {
		world := &parityWorld{root: filepath.Join("..", "..")}
		if err := world.corpus(profile); err != nil {
			t.Fatal(err)
		}
		world.site.close()
		fixture, err := buildBrowserGeneration(context.Background(), "reviewed-"+profile, nil, []index.Document{{ID: 0, URL: "/" + profile, Extraction: world.extraction}})
		if err != nil {
			t.Fatal(err)
		}
		add("analysis", fixture, map[string]any{"extraction": world.extraction, "expected": world.vector.Analysis, "queries": world.vector.Queries, "profile": world.vector.Language})
	}
	world := &highlightWorld{root: filepath.Join("..", "..")}
	if err := world.fixture(); err != nil {
		t.Fatal(err)
	}
	if err := world.reviewed(); err != nil {
		t.Fatal(err)
	}
	fixture, err := buildBrowserGeneration(context.Background(), "reviewed-highlight", nil, []index.Document{world.document})
	if err != nil {
		t.Fatal(err)
	}
	add("highlight", fixture, map[string]any{"expected": world.expected})
	bundle := map[string]any{"files": files, "reviewed": sessions, "build": fixture.BuildID}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "reviewed.json")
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
