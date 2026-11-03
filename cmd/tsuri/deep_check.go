package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func deepAudit(ctx context.Context, store *state.Store, site, records string) (err error) {
	parent, err := store.Root(ctx)
	if err != nil {
		return err
	}
	if parent == nil {
		return fail("inconsistent", "deep check needs a published private snapshot")
	}
	defer func() {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return
		}
		current, e := store.Root(ctx)
		if e != nil {
			err = e
		} else if current == nil || current.Digest != parent.Digest {
			err = fail("conflict", "private snapshot changed during deep check")
		}
	}()
	fetcher := fileFetcher(store.OutputDir())
	headBytes, err := fetcher.Fetch(ctx, "head.json", format.MaxHeadSize)
	if err != nil {
		return err
	}
	head, err := format.DecodeHead(headBytes)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(headBytes)
	if head.Manifest.Digest != parent.Pointer.Manifest.Digest || format.Digest(fmt.Sprintf("%x", sum)) != parent.Pointer.HeadTag {
		return fail("conflict", "public head differs from the private snapshot")
	}
	manifestBytes, err := store.Fetch(ctx, parent.Pointer.Manifest)
	if err != nil {
		return err
	}
	record, err := format.DecodeRecord(manifestBytes, parent.Pointer.Manifest, format.Context{})
	if err != nil {
		return err
	}
	manifest := record.(*format.Manifest)
	var changes []build.Change
	if site != "" {
		changes, _, err = scanSite(site)
	} else {
		changes, err = readRecords(records)
	}
	if err != nil {
		return err
	}
	normalised, err := build.Normalise(build.ChangeSet{Changes: changes, Complete: true})
	if err != nil {
		return err
	}
	keys := map[string]uint32{}
	collection := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	if err := tree.Walk(ctx, store.Fetch, collection, parent.Pointer.Keys.Native(), nil, func(item tree.Item) (bool, error) {
		value, err := collection.Value(item)
		if err != nil {
			return false, err
		}
		row := value.(format.KeyRow)
		keys[row.SourceKey] = row.DocID
		return true, nil
	}); err != nil {
		return err
	}
	if len(keys) != len(normalised.Changes) {
		return fail("inconsistent", "deep input is not the complete live source set")
	}
	documents := make([]index.Document, 0, len(keys))
	for _, change := range normalised.Changes {
		if change.Upsert == nil {
			return fail(codeInvalidRecords, "deep input cannot remove a live source")
		}
		document := change.Upsert
		id, exists := keys[document.SourceKey]
		if !exists {
			return fail("inconsistent", "deep input source is not live: %s", document.SourceKey)
		}
		documents = append(documents, index.Document{ID: id, URL: document.URL, Title: document.Title, Extraction: document.Extraction})
	}
	rebuilt, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: parent.Pointer.Lineage, Revision: parent.Pointer.Revision, Metadata: parent.Pointer.Config.Metadata, Assets: manifest.Assets}, documents)
	if err != nil {
		return err
	}
	if rebuilt.ManifestObject.Descriptor != parent.Pointer.Manifest || !bytes.Equal(rebuilt.ManifestObject.Stored, manifestBytes) {
		return fail("inconsistent", "deep rebuild differs from published roots or manifest")
	}
	assets := make([]index.AssetFile, 0, len(manifest.Assets))
	for _, asset := range manifest.Assets {
		data, err := fetcher.Fetch(ctx, asset.Path, int64(asset.Size))
		if err != nil {
			return err
		}
		assets = append(assets, index.AssetFile{Path: asset.Path, Bytes: data})
	}
	output, err := index.NewOutput(ctx, rebuilt, head.Client, assets)
	if err != nil {
		return err
	}
	scratch, err := newCLIScratch(store.Dir(), store.OutputDir(), site)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()
	if err := output.Write(ctx, scratch); err != nil {
		return err
	}
	if _, err := search.Verify(ctx, fileFetcher(scratch)); err != nil {
		return err
	}
	currentHead, err := fetcher.Fetch(ctx, "head.json", format.MaxHeadSize)
	if err != nil {
		return err
	}
	if !bytes.Equal(currentHead, headBytes) {
		return fail("conflict", "public head changed during deep check")
	}
	return nil
}
