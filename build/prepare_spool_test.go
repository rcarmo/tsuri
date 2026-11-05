package build

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

func spooledFixture(t testing.TB, count int) (ChangeSet, []Document) {
	t.Helper()
	docs := make([]Document, 0, count)
	for i := 0; i < count; i++ {
		doc := document(t, fmt.Sprintf("spooled-%04d", i))
		extraction, err := analysis.ExtractText(strings.Repeat("alphabeta complex-word mañana 42 ", 40), "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		doc.Extraction = extraction
		docs = append(docs, doc)
	}
	changes := upserts(docs...)
	changes.Complete = true
	return changes, docs
}

func filepathWalkSpool(root string) error {
	found := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "fields-") {
			found = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("missing field spool")
	}
	return nil
}

func TestPrepareInitialSpooledFields(t *testing.T) {
	s := prepareStore(t)
	o := prepareOptions()
	o.ScratchDir = t.TempDir()
	changes, docs := spooledFixture(t, 30)
	observed := false
	ctx := index.ObservePostings(context.Background(), func(string, string, uint32) {
		if observed {
			return
		}
		err := filepathWalkSpool(o.ScratchDir)
		if err == nil {
			observed = true
		}
	})
	p, err := Prepare(ctx, s, changes, o)
	if err != nil {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("field analyses were not spooled to scratch")
	}
	if entries, err := os.ReadDir(o.ScratchDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch cleanup: %v %v", entries, err)
	}
	requirePreparedRoots(t, s, p, docs)
}

func TestPrepareInitialSpooledFieldsCancellation(t *testing.T) {
	s := prepareStore(t)
	o := prepareOptions()
	o.ScratchDir = t.TempDir()
	changes, _ := spooledFixture(t, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = index.ObservePostings(ctx, func(string, string, uint32) { cancel() })
	p, err := Prepare(ctx, s, changes, o)
	if p != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preparation returned %v, %v", p, err)
	}
	if entries, err := os.ReadDir(o.ScratchDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch cleanup: %v %v", entries, err)
	}
	root, err := s.Root(context.Background())
	if err != nil || root != nil {
		t.Fatal("cancelled preparation changed root", err)
	}
	candidate, err := s.Candidate(context.Background())
	if err != nil || candidate != nil {
		t.Fatal("cancelled preparation created candidate", err)
	}
}
