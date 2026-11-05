package build

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

func documentSpoolFixture(t *testing.T, n int) ([]format.DocRecord, []tree.Item) {
	t.Helper()
	c := privateCollection(format.RoleDocs)
	rows := make([]format.DocRecord, 0, n)
	items := make([]tree.Item, 0, n)
	for i := 0; i < n; i++ {
		a, err := analysis.ExtractText(fmt.Sprintf("document %d alpha beta", i), "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		doc := index.Document{ID: uint32(i), URL: fmt.Sprintf("/%d", i), Title: "title", Extraction: a}
		result, err := index.AnalyseDocument(context.Background(), "en", nil, doc)
		if err != nil {
			t.Fatal(err)
		}
		row := format.DocRecord{DocID: uint32(i), SourceKey: fmt.Sprintf("k-%06d", i), Fingerprint: result.Fragment.Descriptor.Digest, Profile: "en", URL: doc.URL, FieldKeys: result.Contribution.FieldKeys, Filters: result.Contribution.Filters, Sorts: result.Contribution.Sorts, Fragment: result.Fragment.Descriptor}
		item, err := c.Item(row)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
		items = append(items, item)
	}
	return rows, items
}

func TestInitialDocumentRecordSpool(t *testing.T) {
	ctx := context.Background()
	rows, items := documentSpoolFixture(t, 600)
	c := privateCollection(format.RoleDocs)
	want, err := tree.Build(ctx, c, items)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	spool, err := newDocumentRecordSpool(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if err := spool.append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.seal(); err != nil {
		t.Fatal(err)
	}
	next, closeSource, err := spool.source(ctx)
	if err != nil {
		t.Fatal(err)
	}
	objects := map[format.Digest]tree.Object{}
	got, err := tree.BuildStream(ctx, c, next, func(o tree.Object) error {
		objects[o.Descriptor.Digest] = o
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := closeSource(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want.Root) || len(objects) != len(want.Objects) {
		t.Fatal("streamed document tree differs from full build")
	}
	for _, o := range want.Objects {
		actual, ok := objects[o.Descriptor.Digest]
		if !ok || actual.Descriptor != o.Descriptor || !bytes.Equal(actual.Stored, o.Stored) {
			t.Fatal("streamed document object differs")
		}
	}
	if err := spool.close(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("scratch not removed: %v %v", entries, err)
	}
}

func TestInitialDocumentRecordSpoolFailures(t *testing.T) {
	ctx := context.Background()
	rows, _ := documentSpoolFixture(t, 3)
	t.Run("cancel", func(t *testing.T) {
		spool, err := newDocumentRecordSpool(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer spool.close()
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := spool.append(cancelled, rows[0]); !errors.Is(err, context.Canceled) {
			t.Fatalf("append cancellation: %v", err)
		}
	})
	t.Run("duplicate-and-order", func(t *testing.T) {
		for _, second := range []format.DocRecord{rows[1], rows[0]} {
			spool, err := newDocumentRecordSpool(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := spool.append(ctx, rows[1]); err != nil {
				t.Fatal(err)
			}
			if err := spool.append(ctx, second); err == nil {
				t.Fatal("accepted unordered ID")
			}
			if err := spool.close(); err != nil {
				t.Fatal(err)
			}
		}
	})
	t.Run("corrupt", func(t *testing.T) {
		spool, err := newDocumentRecordSpool(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer spool.close()
		for _, row := range rows {
			if err := spool.append(ctx, row); err != nil {
				t.Fatal(err)
			}
		}
		if err := spool.seal(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(spool.path, []byte("not a record stream"), 0600); err != nil {
			t.Fatal(err)
		}
		next, closeSource, err := spool.source(ctx)
		if err == nil {
			_, err = tree.BuildStream(ctx, privateCollection(format.RoleDocs), next, func(tree.Object) error { return nil })
			if closeErr := closeSource(); closeErr != nil {
				t.Fatal(closeErr)
			}
		}
		if err == nil {
			t.Fatal("accepted corrupt scratch")
		}
	})
	t.Run("same-size-tamper", func(t *testing.T) {
		spool, err := newDocumentRecordSpool(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer spool.close()
		if err := spool.append(ctx, rows[0]); err != nil {
			t.Fatal(err)
		}
		if err := spool.seal(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(spool.path)
		if err != nil {
			t.Fatal(err)
		}
		oldKey := []byte(rows[0].SourceKey)
		if !bytes.Contains(data, oldKey) {
			t.Fatal("source key not found in encoded row")
		}
		newKey := append([]byte(nil), oldKey...)
		newKey[len(newKey)-1] = '9'
		data = bytes.Replace(data, oldKey, newKey, 1)
		if err := os.WriteFile(spool.path, data, 0600); err != nil {
			t.Fatal(err)
		}
		next, closeSource, err := spool.source(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tree.BuildStream(ctx, privateCollection(format.RoleDocs), next, func(tree.Object) error { return nil })
		if closeErr := closeSource(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err == nil {
			t.Fatal("accepted canonical same-size scratch tampering")
		}
	})
	t.Run("oversized-frame", func(t *testing.T) {
		spool, err := newDocumentRecordSpool(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer spool.close()
		if err := spool.append(ctx, rows[0]); err != nil {
			t.Fatal(err)
		}
		if err := spool.seal(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(spool.path)
		if err != nil {
			t.Fatal(err)
		}
		binary.BigEndian.PutUint32(data[:4], ^uint32(0))
		if err := os.WriteFile(spool.path, data, 0600); err != nil {
			t.Fatal(err)
		}
		next, closeSource, err := spool.source(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tree.BuildStream(ctx, privateCollection(format.RoleDocs), next, func(tree.Object) error { return nil })
		if closeErr := closeSource(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err == nil {
			t.Fatal("accepted oversized scratch row")
		}
	})
	t.Run("preparation", func(t *testing.T) {
		changes, docs := spooledFixture(t, 35)
		changes.Complete = true
		root := t.TempDir()
		spool, err := NewChangeSpool(root, true)
		if err != nil {
			t.Fatal(err)
		}
		defer spool.Close()
		for _, change := range changes.Changes {
			if err := spool.Append(ctx, change); err != nil {
				t.Fatal(err)
			}
		}
		if err := spool.Seal(ctx); err != nil {
			t.Fatal(err)
		}
		opts := prepareOptions()
		opts.ScratchDir = root
		store := prepareStore(t)
		var sawRecord bool
		observed := index.ObservePostings(ctx, func(string, string, uint32) {
			_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "records-") {
					sawRecord = true
				}
				return err
			})
		})
		plan, err := PrepareSpooled(observed, store, spool, opts)
		if err != nil {
			t.Fatal(err)
		}
		if !sawRecord {
			t.Fatal("preparation did not use the document record spool")
		}
		requirePreparedRoots(t, store, plan, docs)
		before := fileSnapshot(t, store.Dir())
		removed := false
		broken := index.ObservePostings(ctx, func(string, string, uint32) {
			if removed {
				return
			}
			_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "records-") {
					if os.Remove(path) == nil {
						removed = true
					}
				}
				return err
			})
		})
		if _, err := PrepareSpooled(broken, store, spool, opts); err == nil || !removed {
			t.Fatalf("missing scratch record stream accepted: removed=%v error=%v", removed, err)
		}
		if !equalSnapshots(before, fileSnapshot(t, store.Dir())) {
			t.Fatal("scratch failure changed stored candidate")
		}
	})
}
