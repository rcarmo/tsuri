# Embedding Tsuri in Go

Add the module (`CGO_ENABLED=0`; `client/dist` is committed in the tree so Go consumers never need TinyGo, Binaryen or Node):

```sh
go get github.com/rcarmo/tsuri@latest
```

## Indexing and atomic local publication

Use `state.Open`, `build.PrepareStream` (or `build.Prepare` for in-memory slices), `publish.Publish` and `publish.GC`:

```go
package main

import (
	"context"

	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/build"
	"github.com/rcarmo/tsuri/client"
	"github.com/rcarmo/tsuri/index"
	"github.com/rcarmo/tsuri/publish"
	"github.com/rcarmo/tsuri/state"
)

func updateIndex(ctx context.Context, stateDir, indexDir string, htmlPages map[string][]byte) error {
	store, err := state.Open(stateDir, indexDir)
	if err != nil {
		return err
	}

	// Optional: include the embedded browser client assets in indexDir/client/<build-id>/
	distFiles, err := client.Files()
	if err != nil {
		return err
	}
	bundle := &build.ClientBundle{Entry: "client/" + mustBuildID() + "/" + client.Entry}
	for _, f := range distFiles {
		bundle.Files = append(bundle.Files, index.AssetFile{
			Path:  "client/" + mustBuildID() + "/" + f.Name,
			Bytes: f.Data,
		})
	}

	var changes []build.Change
	for key, rawHTML := range htmlPages {
		ex, err := analysis.ExtractHTML(key, rawHTML)
		if err != nil {
			return err
		}
		doc := build.Document{SourceKey: key, URL: "/" + key, Extraction: ex}
		changes = append(changes, build.Change{Upsert: &doc})
	}

	plan, err := build.Prepare(ctx, store, build.ChangeSet{Complete: true, Changes: changes}, build.Options{
		IndexDir: indexDir,
		Config:   state.Config{Metadata: []string{"description", "summary"}},
		Client:   bundle,
	})
	if err != nil || plan.Unchanged {
		return err
	}
	if _, err := publish.Publish(ctx, store, plan, publish.Options{}); err != nil {
		return err
	}
	_, err = publish.GC(ctx, store, publish.GCOptions{KeepGenerations: 2, Apply: true})
	return err
}

func mustBuildID() string {
	p, _ := client.ReadProvenance()
	return p.BuildID
}
```

See [examples/embed/main.go](../examples/embed/main.go) for a complete runnable CLI consumer.

## Native Go querying (`search.Run` and `search.Engine`)

`search.Run` opens a generation, prefetches `Manifest` and requested `ProfileIndex` objects in parallel, and executes batched reads with bounded concurrency:

```go
resp, err := search.Run(ctx, search.NewDirFetcher(indexDir), search.Request{
	Text:     "perfor",
	Profiles: []string{"en", "de", "ja"},
	Prefix:   search.PrefixAuto,
	Facets:   true,
	Page:     &search.Page{Limit: 10},
})
```

For long-lived server processes, keep a `*search.Engine` open across queries (`search.OpenWith(ctx, fetcher, search.Options{CacheBytes: 32 << 20, SnapshotLifetime: 10 * time.Minute})`) so decoded `ProfileIndex`, `TermLeaf` and `Fragment` records stay warm in the bounded LRU cache and automatically refresh when `head.json` changes.

To inline the browser scripts into HTML templates from Go, call `client.Bootstrap()` and `client.UI()`.
