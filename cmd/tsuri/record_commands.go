package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

// record-update is opt-in and intentionally separate from legacy state files.
func runRecordUpdate(ctx context.Context, args []string) (any, error) {
	fs := newFlags("record-update")
	stateDir := fs.fs.String("state", "", "private record store")
	out := fs.fs.String("out", "", "local public output")
	site := fs.fs.String("site", "", "site directory")
	records := fs.fs.String("records", "", "explicit records JSON")
	lineage := fs.fs.String("lineage", "tsuri-records", "lineage")
	metadata := fs.fs.String("metadata", "", "comma-separated searchable metadata")
	recoverOnly := fs.fs.Bool("recover", false, "reconcile interrupted publication")
	docs := fs.fs.Int("docs-per-leaf", 256, "fixed ID bucket size")
	leaf := fs.fs.Int("leaf-bytes", 128<<10, "posting leaf target")
	fan := fs.fs.Int("fanout", 16, "numeric directory fanout")
	if err := fs.fs.Parse(args); err != nil {
		return nil, err
	}
	if *stateDir == "" || *out == "" || *lineage == "" {
		return nil, fmt.Errorf("state, out and lineage are required")
	}
	if _, err := disjoint([2]string{"state", *stateDir}, [2]string{"out", *out}); err != nil {
		return nil, err
	}
	if *site != "" {
		if _, err := disjoint([2]string{"site", *site}, [2]string{"state", *stateDir}, [2]string{"out", *out}); err != nil {
			return nil, err
		}
	}
	store := state.RecordStore{Dir: *stateDir}
	host := &publish.LocalHost{Dir: *out}
	if *recoverOnly {
		return publish.RecoverRecords(ctx, store, host)
	}
	if (*site == "") == (*records == "") {
		return nil, fmt.Errorf("exactly one of site or records is required")
	}
	if _, err := os.Stat(filepath.Join(*stateDir, "record-publication.json")); err == nil {
		return nil, fmt.Errorf("blocked: run record-update --recover first")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	var changes []build.Change
	var err error
	if *records != "" {
		changes, err = readRecords(*records)
	} else {
		changes, _, err = scanSite(*site)
	}
	if err != nil {
		return nil, err
	}
	root, err := store.Head(ctx)
	if err != nil {
		return nil, err
	}
	parent, err := store.Verify(ctx, root)
	if err != nil {
		return nil, err
	}
	var names []string
	if *metadata != "" {
		names = strings.Split(*metadata, ",")
	}
	source := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return host.Get(ctx, d.Path(), int64(d.StoredSize))
	}
	assets, err := client.Files()
	if err != nil {
		return nil, err
	}
	plan, err := build.PrepareRecordGeneration(ctx, store, parent, changes, names, index.Options{LeafBytes: *leaf, DocsPerLeaf: *docs, Fanout: *fan}, *lineage, source, build.WithClient(assets))
	if err != nil {
		return nil, err
	}
	return publish.PublishRecords(ctx, store, plan, host)
}
