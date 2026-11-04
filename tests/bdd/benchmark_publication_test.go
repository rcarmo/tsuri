//go:build bdd

package bdd

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/web"
)

func TestBenchmarkCanonicalPublication(t *testing.T) {
	// Deliberately small content-addressed asset bytes: native fixture publication,
	// with no claim that these placeholder files execute a browser runtime.
	files := []client.File{{Name: "tsuri.js", Data: []byte("entry")}, {Name: "worker.js", Data: []byte("worker")}, {Name: "core.wasm", Data: []byte("wasm")}, {Name: "wasm_exec.js", Data: []byte("shim")}}
	change, _, err := htmlChange("a", "/a", []byte(`<html lang="en"><body data-tsuri-meta="description:lagoon crane">heron marsh</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	change.Upsert.Title = "heron title"
	ctx := context.Background()
	for _, mode := range []string{"benchmark", "metadata", "diagnostic"} {
		t.Run(mode, func(t *testing.T) {
			var site *clientSite
			var err error
			if mode == "diagnostic" {
				site, err = publishDiagnosticSite(t.TempDir(), []build.Change{change}, files)
			} else {
				opts := build.Options{}
				if mode == "metadata" {
					opts.Config = state.Config{Metadata: []string{"description"}}
				}
				site, err = publishClientSiteFiles(t.TempDir(), "bench-test", opts, []build.Change{change}, files, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer site.close()
			root, err := site.store.Root(ctx)
			if err != nil || root == nil {
				t.Fatalf("missing committed pointer: %v", err)
			}
			headBytes, err := os.ReadFile(filepath.Join(site.out, "head.json"))
			if err != nil {
				t.Fatal(err)
			}
			head, err := format.DecodeHead(headBytes)
			if err != nil {
				t.Fatal(err)
			}
			if head.Manifest.Digest != root.Pointer.Manifest.Digest || head.Manifest.Size != root.Pointer.Manifest.StoredSize || head.Manifest.Path != root.Pointer.Manifest.Path() {
				t.Fatal("served head differs from committed private manifest")
			}
			if pending, err := site.store.Candidate(ctx); err != nil || pending != nil {
				t.Fatalf("candidate was not settled: %v", err)
			}
			response, err := http.Get(site.srv.URL + "/head.json")
			if err != nil {
				t.Fatal(err)
			}
			served, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil || !bytes.Equal(served, headBytes) {
				t.Fatal("server differs from installed head")
			}
			engine, err := search.Open(ctx, &web.Fetcher{Base: site.srv.URL + "/"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := engine.Query(ctx, search.Request{Text: "heron", Profile: "en"})
			if err != nil || result.Total != 1 {
				t.Fatalf("canonical query%+v %v", result, err)
			}
			if mode == "metadata" {
				result, err = engine.Query(ctx, search.Request{Text: "lagoon", Profile: "en"})
				if err != nil || result.Total != 1 {
					t.Fatalf("selected metadata not searchable: %+v %v", result, err)
				}
				if !reflect.DeepEqual(root.Pointer.Config.Metadata, []string{"description"}) {
					t.Fatal("selection missing from committed pointer")
				}
			}
		})
	}
}
