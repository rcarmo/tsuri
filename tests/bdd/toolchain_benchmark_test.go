//go:build bdd

package bdd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/client"
	clientformat "gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/refcorpus"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

// TestWASMToolchainFixture only generates a diagnostic fixture when explicitly
// requested. It does not change the agreed corpus, runtime or release budgets.
func TestWASMToolchainFixture(t *testing.T) {
	path := os.Getenv("TSURI_TOOLCHAIN_FIXTURE")
	if path == "" {
		t.Skip("diagnostic toolchain fixture not requested")
	}
	root := os.Getenv("TSURI_TOOLCHAIN_BUILD")
	if root == "" {
		t.Fatal("TSURI_TOOLCHAIN_BUILD is required")
	}
	ctx := context.Background()
	profile := refcorpus.R65k()
	profile.Pages = 1000
	generator, err := refcorpus.New(profile)
	if err != nil {
		t.Fatal(err)
	}
	documents := make([]index.Document, profile.Pages)
	for i := range documents {
		page, err := generator.Page(i, refcorpus.Rev{})
		if err != nil {
			t.Fatal(err)
		}
		extraction, err := analysis.ExtractHTML(page.Key, []byte(page.HTML))
		if err != nil {
			t.Fatal(err)
		}
		documents[i] = index.Document{ID: uint32(i), URL: page.URL, Extraction: extraction}
	}
	fixture, err := buildBrowserGeneration(ctx, "toolchain-diagnostic", []string{"description"}, documents)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := search.Open(ctx, multiEngineFiles(fixture.Files))
	if err != nil {
		t.Fatal(err)
	}
	queries := []map[string]any{}
	cases := []struct {
		name, text, profile string
		filters             []search.Filter
	}{
		{"common-en", "the", "en", nil}, {"common-pt", "de", "pt", nil},
		{"conjunction", "the a", "en", nil}, {"prefix", "a*", "en", nil},
		{"phrase", `"the a"`, "en", nil}, {"filter-only", "", "en", []search.Filter{{Field: "section", Any: []string{"notes"}}}},
		{"filtered-sort", "the", "en", []search.Filter{{Field: "section", Any: []string{"notes"}}}},
	}
	for _, q := range cases {
		request := search.Request{Text: q.text, Profile: q.profile, Filters: q.filters, Page: &search.Page{Limit: 10}}
		opts := map[string]any{"profile": q.profile, "page": map[string]int{"limit": 10}}
		if len(q.filters) > 0 {
			opts["filters"] = []map[string]any{{"field": "section", "any": []string{"notes"}}}
		}
		if q.name == "filtered-sort" {
			request.Sort = &search.Sort{Field: "date", Descending: true}
			opts["sort"] = map[string]any{"field": "date", "descending": true}
		}
		response, err := engine.Query(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		rows := []map[string]any{}
		for _, row := range response.Results {
			resolved, _, err := engine.Data(ctx, row.Reference())
			if err != nil {
				t.Fatal(err)
			}
			rows = append(rows, map[string]any{"id": row.DocID, "score": row.Score, "url": resolved.URL})
		}
		queries = append(queries, map[string]any{"name": q.name, "text": q.text, "options": opts, "total": response.Total, "rows": rows})
	}
	assets, err := client.Files()
	if err != nil {
		t.Fatal(err)
	}
	variants := []map[string]any{}
	for _, name := range []string{"go-diag", "tinygo-o2-diag", "tinygo-oz-diag", "tinygo-o2-opt-diag"} {
		files := map[string][]byte{}
		for _, a := range assets {
			files[a.Name] = a.Data
		}
		wasm, err := os.ReadFile(filepath.Join(root, name+".wasm"))
		if err != nil {
			t.Fatal(err)
		}
		files["core.wasm"] = wasm
		siblings := map[string]client.Asset{}
		for _, n := range []string{"core.wasm", "worker.js", "wasm_exec.js"} {
			siblings[n] = client.AssetOf(files[n])
		}
		files["tsuri.js"], err = client.AssembleEntry(siblings)
		if err != nil {
			t.Fatal(err)
		}
		digests := map[string]string{}
		for n, b := range files {
			digests[n] = client.AssetOf(b).Digest
		}
		id := clientformat.ClientBuildID(digests)
		refs := []format.Asset{}
		for _, n := range clientformat.ClientNames {
			p := "client/" + id + "/" + n
			fixture.Files[p] = files[n]
			a := client.AssetOf(files[n])
			refs = append(refs, format.Asset{Path: p, Digest: format.Digest(a.Digest), Size: uint32(a.Size)})
		}
		manifest := fixture.Generation.Manifest
		manifest.Assets = refs
		stored, d, err := format.Encode(manifest)
		if err != nil {
			t.Fatal(err)
		}
		fixture.Files[d.Path()] = stored
		entry := "client/" + id + "/tsuri.js"
		a := client.AssetOf(files["tsuri.js"])
		head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}, Client: &format.FileRef{Path: entry, Digest: format.Digest(a.Digest), Size: uint32(a.Size)}})
		if err != nil {
			t.Fatal(err)
		}
		variants = append(variants, map[string]any{"name": name, "head": json.RawMessage(head), "wasm_bytes": len(wasm), "wasm_sha256": client.AssetOf(wasm).Digest})
	}
	digest, err := refcorpus.Digest(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"diagnostic_only": true, "profile": profile, "corpus_digest": digest, "files": fixture.Files, "queries": queries, "variants": variants}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d documents, %d stored files, %d-byte fixture at %s", len(documents), len(fixture.Files), len(raw), path)
}
