package publish

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestRecordPrivateContainment(t *testing.T) {
	for _, operation := range []string{"publish", "recover"} {
		for _, location := range []string{"equal", "nested", "symlink"} {
			t.Run(operation+"/"+location, func(t *testing.T) {
				ctx := context.Background()
				base := t.TempDir()
				public := filepath.Join(base, "public")
				if err := os.MkdirAll(public, 0700); err != nil {
					t.Fatal(err)
				}
				private := public
				if location != "equal" {
					private = filepath.Join(public, "private")
				}
				if location == "symlink" {
					if err := os.MkdirAll(private, 0700); err != nil {
						t.Fatal(err)
					}
					alias := filepath.Join(base, "alias")
					if err := os.Symlink(private, alias); err != nil {
						t.Fatal(err)
					}
					private = alias
				}
				store := state.RecordStore{Dir: private}
				host := &LocalHost{Dir: public}
				var err error
				if operation == "publish" {
					parent, e := store.Verify(ctx, "")
					if e != nil {
						t.Fatal(e)
					}
					extraction, e := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
					if e != nil {
						t.Fatal(e)
					}
					plan, e := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: extraction}}}, nil, index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}, "containment", nil)
					if e != nil {
						t.Fatal(e)
					}
					_, err = PublishRecords(ctx, store, plan, host)
				} else {
					_, err = RecoverRecords(ctx, store, host)
				}
				if CodeOf(err) != CodeInvalidPlan {
					t.Fatalf("private containment: %s admitted %s store or returned wrong error: %v", operation, location, err)
				}
				if _, err := os.Stat(filepath.Join(public, "head.json")); !os.IsNotExist(err) {
					t.Fatalf("containment rejection changed public head: %v", err)
				}
				if _, err := os.Stat(recordJournalPath(store)); !os.IsNotExist(err) {
					t.Fatalf("containment rejection created journal: %v", err)
				}
			})
		}
	}
}

func TestLocalHostSymlinkContainment(t *testing.T) {
	for _, operation := range []string{"get", "put", "swap", "delete"} {
		t.Run(operation, func(t *testing.T) {
			base := t.TempDir()
			public := filepath.Join(base, "public")
			outside := filepath.Join(base, "outside")
			for _, dir := range []string{public, outside} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			sentinel := []byte("outside sentinel")
			if err := os.WriteFile(filepath.Join(outside, "data"), sentinel, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(public, "objects")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "data"), filepath.Join(public, "head.json")); err != nil {
				t.Fatal(err)
			}
			h := &LocalHost{Dir: public}
			ctx := context.Background()
			var err error
			switch operation {
			case "get":
				_, err = h.Get(ctx, "objects/data", 1024)
			case "put":
				err = h.Put(ctx, "objects/data", []byte("replacement"), "", "")
			case "swap":
				err = h.SwapHead(ctx, Tag(sentinel), []byte("replacement"))
			case "delete":
				err = h.Delete(ctx, "objects/data")
			}
			if err == nil {
				t.Errorf("%s followed an escaping symlink", operation)
			}
			got, e := os.ReadFile(filepath.Join(outside, "data"))
			if e != nil || string(got) != string(sentinel) {
				t.Fatalf("%s changed outside bytes: %q %v", operation, got, e)
			}
		})
	}
}

func TestLocalHostContainedSymlink(t *testing.T) {
	base := t.TempDir()
	public := filepath.Join(base, "public")
	if err := os.MkdirAll(filepath.Join(public, "retained"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("retained", filepath.Join(public, "objects")); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(public, alias); err != nil {
		t.Fatal(err)
	}
	h := &LocalHost{Dir: alias}
	ctx := context.Background()
	if err := h.Put(ctx, "objects/data", []byte("inside"), "", ""); err != nil {
		t.Fatal(err)
	}
	b, err := h.Get(ctx, "objects/data", 1024)
	if err != nil || string(b) != "inside" {
		t.Fatalf("contained symlink: %q %v", b, err)
	}
}
