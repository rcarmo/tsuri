package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/index"
)

func TestInitialDocumentRecordPreparationFailure(t *testing.T) {
	ctx := context.Background()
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
