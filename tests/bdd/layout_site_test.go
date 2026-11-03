//go:build bdd

package bdd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"gitea.local/rcarmo/tsuri/client"
	clientformat "gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
)

type browserGeneration struct {
	Generation index.GenerationResult
	Files      map[string][]byte
	Head       []byte
	BuildID    string
}

func buildBrowserGeneration(ctx context.Context, lineage string, metadata []string, documents []index.Document) (browserGeneration, error) {
	var out browserGeneration
	assets, err := client.Files()
	if err != nil {
		return out, err
	}
	provenance, err := client.ReadProvenance()
	if err != nil {
		return out, err
	}
	// Diagnostic-only toolchain override. Reassemble and rehash every sibling;
	// the experiment still passes the normal asset admission checks.
	if experiment := os.Getenv("TSURI_EXPERIMENT_WASM"); experiment != "" {
		data, err := os.ReadFile(experiment)
		if err != nil {
			return out, err
		}
		siblings := map[string]client.Asset{}
		for i := range assets {
			if assets[i].Name == "core.wasm" {
				assets[i].Data = data
			}
			if assets[i].Name != "tsuri.js" {
				siblings[assets[i].Name] = client.AssetOf(assets[i].Data)
			}
		}
		entry, err := client.AssembleEntry(siblings)
		if err != nil {
			return out, err
		}
		digests := map[string]string{}
		for i := range assets {
			if assets[i].Name == "tsuri.js" {
				assets[i].Data = entry
			}
			provenance.Assets[assets[i].Name] = client.AssetOf(assets[i].Data)
			digests[assets[i].Name] = provenance.Assets[assets[i].Name].Digest
		}
		provenance.BuildID = clientformat.ClientBuildID(digests)
	}
	out.BuildID = provenance.BuildID
	out.Files = map[string][]byte{}
	refs := []format.Asset{}
	for _, asset := range assets {
		path := "client/" + out.BuildID + "/" + asset.Name
		out.Files[path] = asset.Data
		refs = append(refs, format.Asset{Path: path, Digest: format.Digest(provenance.Assets[asset.Name].Digest), Size: uint32(len(asset.Data))})
	}
	out.Generation, err = index.BuildGeneration(ctx, index.GenerationOptions{Lineage: lineage, Revision: 1, Metadata: metadata, Assets: refs}, documents)
	if err != nil {
		return out, err
	}
	for _, object := range out.Generation.Objects {
		out.Files[object.Descriptor.Path()] = object.Stored
	}
	manifest := out.Generation.ManifestObject.Descriptor
	entry := "client/" + out.BuildID + "/tsuri.js"
	out.Head, err = format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: manifest.Path(), Digest: manifest.Digest, Size: manifest.StoredSize}, Client: &format.FileRef{Path: entry, Digest: format.Digest(provenance.Assets["tsuri.js"].Digest), Size: uint32(len(out.Files[entry]))}})
	if err != nil {
		return out, err
	}
	out.Files["head.json"] = out.Head
	return out, nil
}

// generationLeaves decodes directory nodes and lends each leaf to the visitor.
func generationLeaves(fixture browserGeneration, root format.Root, visit func(format.Descriptor, any) error) error {
	var walk func(format.Root) error
	walk = func(root format.Root) error {
		for _, entry := range root.Entries {
			record, err := format.DecodeRecord(fixture.Files[entry.Child.Path()], entry.Child, format.Context{})
			if err != nil {
				return err
			}
			if root.Level == 1 {
				if err := visit(entry.Child, record); err != nil {
					return err
				}
			} else {
				node, ok := record.(*format.Node)
				if !ok {
					return fmt.Errorf("directory decoded as %T", record)
				}
				if err := walk(format.Root(*node)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(root)
}

func serveBrowserGeneration(fixture browserGeneration, middleware func(http.Handler) http.Handler) *clientSite {
	site := &clientSite{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == harnessPath {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(harness())
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		body, ok := fixture.Files[path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		// Every response stays observable; verified-object reuse belongs to Go.
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case strings.HasSuffix(path, ".js"):
			w.Header().Set("Content-Type", "text/javascript")
		case strings.HasSuffix(path, ".wasm"):
			w.Header().Set("Content-Type", "application/wasm")
		case path == "head.json":
			w.Header().Set("Content-Type", "application/json")
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		_, _ = w.Write(body)
	})
	var served http.Handler = handler
	if middleware != nil {
		served = middleware(served)
	}
	site.srv = httptest.NewServer(site.log.wrap(served))
	return site
}
