package build

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestInitialTermFieldSpoolConsumption(t *testing.T) {
	ctx := context.Background()
	spool, err := newFieldSpool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	fields := []index.FieldAnalysis{
		{Name: "body", Analysis: analysis.Analysis{WordCount: 1, Terms: []analysis.Term{{Key: "alpha", Surface: "alpha", Position: 0, Origin: "body", Kind: "word"}}}},
		{Name: "title", Analysis: analysis.Analysis{WordCount: 1, Terms: []analysis.Term{{Key: "beta", Surface: "beta", Position: 0, Origin: "body", Kind: "word"}}}},
	}
	if err := spool.append(ctx, "en", 0, fields); err != nil {
		t.Fatal(err)
	}
	if err := spool.discard("en", "body"); err == nil {
		t.Fatal("discarded an unsealed field stream")
	}
	if err := spool.seal(); err != nil {
		t.Fatal(err)
	}
	body := spool.paths[spoolKey("en", "body")]
	title := spool.paths[spoolKey("en", "title")]
	delta := &publicDelta{objects: map[format.Digest]tree.Object{}, released: map[format.Digest]format.Descriptor{}}
	if _, err := initialTerms(ctx, "en", "body", t.TempDir(), spool, delta); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(body); !os.IsNotExist(err) {
		t.Fatalf("consumed field scratch remains: %v", err)
	}
	if _, err := os.Lstat(title); err != nil {
		t.Fatalf("unconsumed field scratch missing: %v", err)
	}
	if _, err := initialTerms(ctx, "en", "title", t.TempDir(), spool, delta); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(title); !os.IsNotExist(err) {
		t.Fatalf("second field scratch remains: %v", err)
	}
}

func TestInitialTermFieldSpoolDiscardFailure(t *testing.T) {
	ctx := context.Background()
	spool, err := newFieldSpool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	fields := []index.FieldAnalysis{{Name: "body", Analysis: analysis.Analysis{WordCount: 1, Terms: []analysis.Term{{Key: "alpha", Surface: "alpha", Origin: "body", Kind: "word"}}}}}
	if err := spool.append(ctx, "en", 0, fields); err != nil {
		t.Fatal(err)
	}
	if err := spool.seal(); err != nil {
		t.Fatal(err)
	}
	path := spool.paths[spoolKey("en", "body")]
	removed := false
	var removeErr error
	ctx = index.ObservePostings(ctx, func(string, string, uint32) {
		if !removed {
			removed = true
			removeErr = os.Remove(path)
		}
	})
	delta := &publicDelta{objects: map[format.Digest]tree.Object{}, released: map[format.Digest]format.Descriptor{}}
	_, err = initialTerms(ctx, "en", "body", t.TempDir(), spool, delta)
	if removeErr != nil || !removed || err == nil {
		t.Fatalf("discard failure accepted: removed=%v remove=%v result=%v", removed, removeErr, err)
	}
}

func TestPrepareInitialExternalTerms(t *testing.T) {
	s := prepareStore(t)
	scratch := t.TempDir()
	options := prepareOptions()
	options.ScratchDir = scratch
	var docs []Document
	for i := 0; i < 250; i++ {
		doc := document(t, fmt.Sprintf("doc-%04d", i))
		if i%3 == 0 {
			doc.Extraction.Language = "pt"
		}
		docs = append(docs, doc)
	}
	changes := upserts(docs...)
	changes.Complete = true
	used := false
	ctx := index.ObservePostings(context.Background(), func(string, string, uint32) {
		if used {
			return
		}
		entries, err := os.ReadDir(scratch)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), "terms-sort-") {
				used = true
			}
		}
	})
	plan, err := Prepare(ctx, s, changes, options)
	if err != nil {
		t.Fatal(err)
	}
	if !used {
		t.Fatal("preparation did not use external term sorting")
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch retained entries: %v %v", entries, err)
	}
	requirePreparedRoots(t, s, plan, docs)
	assigned := make([]index.Document, 0, len(docs))
	for i, doc := range docs {
		assigned = append(assigned, index.Document{ID: uint32(i), URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
	}
	full, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: plan.Pointer.Lineage, Revision: 1, Metadata: options.Config.Metadata}, assigned)
	if err != nil {
		t.Fatal(err)
	}
	want := map[format.Digest]tree.Object{}
	for _, object := range full.Objects {
		want[object.Descriptor.Digest] = object
	}
	if len(plan.Public) != len(want) {
		t.Fatalf("public closure size %d, want %d", len(plan.Public), len(want))
	}
	for _, object := range plan.Public {
		other, ok := want[object.Descriptor.Digest]
		if !ok || object.Descriptor != other.Descriptor || !bytes.Equal(object.Stored, other.Stored) {
			t.Fatal("public object differs from complete generation")
		}
	}
	if plan.Counters.DocumentsAnalysed != uint64(len(docs)) {
		t.Fatal("unexpected analysis count", plan.Counters.DocumentsAnalysed)
	}
}

func TestPrepareInitialExternalTermsFailure(t *testing.T) {
	s := prepareStore(t)
	options := prepareOptions()
	options.ScratchDir = t.TempDir()
	doc := document(t, "a")
	prepareRequired(t, s, upserts(doc), options)
	before := fileSnapshot(t, s.Dir())
	doc.Title = "replacement"
	options.ScratchDir = filepath.Join(t.TempDir(), "missing")
	plan, err := Prepare(context.Background(), s, upserts(doc), options)
	if err == nil || plan != nil {
		t.Fatalf("invalid sorting scratch returned plan %v, error %v", plan != nil, err)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("failed sorting changed private files")
	}
	root, err := s.Root(context.Background())
	if err != nil || root != nil {
		t.Fatal("failed sorting changed published root", err)
	}
}
