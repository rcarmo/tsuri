package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// A-SC026-025: an unchanged v2 batch migrates once; the next batch is a no-op.
func TestColumnStateNoopHotMigration(t *testing.T) {
	sink := MemorySink{}
	changes := []Change{upsert(t, "a", "en", []string{"heron", "heron"}), upsert(t, "b", "en", []string{"heron"})}
	p, err := Prepare(context.Background(), state.New("migration", state.Options{LeafBytes: 1, DocsPerLeaf: 2, Fanout: 2}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	legacy := p.Candidate.Clone()
	// Handbuild the former ordinary single-key representation from the same
	// reviewed occurrences; do not alter source identities or candidate docs.
	var analysed []index.Analysed
	for id, d := range legacy.Docs {
		analysed = append(analysed, index.Analysed{ID: id, Analysis: d.Analysis})
	}
	terms, err := index.Postings(analysed)
	if err != nil {
		t.Fatal(err)
	}
	stored, leaf, err := format.Encode(&format.PostingsLeaf{Analyser: legacy.Analyser, Profile: "en", Terms: terms})
	if err != nil {
		t.Fatal(err)
	}
	legacy.Postings["en"] = map[string]format.DirEntry{"": entry(terms[0].Key, terms[0].Key, leaf)}
	// Derive a complete v2 inventory in private scratch, removing all v3 closure.
	legacy.Options.PostingsLayout = ""
	legacy.QueryStats = nil
	prep := validationPreparer(legacy)
	v := Validation{}
	v.QueryValues, v.FragmentRefs, v.SortValues, err = checkColumns(prep, legacy)
	if err != nil {
		t.Fatal(err)
	}
	v.Documents, v.Postings, v.Filters, err = checkRoots(prep, legacy)
	if err != nil {
		t.Fatal(err)
	}
	prep.encoded[leaf.Path()] = stored
	legacy.Inventory = map[string]uint32{}
	for path, data := range prep.encoded {
		legacy.Inventory[path] = uint32(len(data))
	}
	for _, d := range legacy.Docs {
		legacy.Inventory[d.Fragment.Path()] = d.Fragment.StoredSize
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	m.Schema = format.ColumnManifestSchema
	m.Languages[0].QueryStats = nil
	m.Languages[0].Postings = v.Postings["en"]
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	bytes, err := format.EncodeJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bytes)
	digest := hex.EncodeToString(sum[:])
	legacy.Manifest = format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(bytes))}
	legacy.Inventory[legacy.Manifest.Path] = legacy.Manifest.Size
	legacy.Head, err = format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: legacy.Manifest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckWithColumns(legacy); err != nil {
		t.Fatal("valid former columns", err)
	}
	before := legacy.Clone()
	migrated, err := Prepare(context.Background(), legacy, nil, MemorySink{})
	if err != nil || migrated.Unchanged {
		t.Fatalf("migration no-op skipped: %v", err)
	}
	if !reflect.DeepEqual(before, legacy) || migrated.Candidate.Postings["en"][""].Kind != format.KindPostingsRoot {
		t.Fatal("migration ownership/hot selection")
	}
	noop, err := Prepare(context.Background(), migrated.Candidate, nil, MemorySink{})
	if err != nil || !noop.Unchanged {
		t.Fatalf("second migration: %v", err)
	}
}
