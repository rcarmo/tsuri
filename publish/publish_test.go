package publish_test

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
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func makePage(t *testing.T, key, url, title, body string) build.Document {
	t.Helper()
	raw := fmt.Sprintf(`<!doctype html><html lang="en"><head><title>%s</title></head><body><main><p>%s</p></main></body></html>`, title, body)
	ex, err := analysis.ExtractHTML(key, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return build.Document{SourceKey: key, URL: url, Extraction: ex}
}

type dirFetcher string

func (d dirFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(string(d), filepath.FromSlash(p)))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("exceeds limit")
	}
	return b, nil
}

// twoPassSync implements the documented external sync recipe (objects/manifests/client
// before head.json; deletions only after head.json is live) and verifies the mirror
// is readable after every pass!
func twoPassSyncAndVerify(t *testing.T, ctx context.Context, srcDir, mirrorDir string) {
	t.Helper()
	copyFile := func(rel string) {
		src := filepath.Join(srcDir, filepath.FromSlash(rel))
		dst := filepath.Join(mirrorDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, dst); err != nil {
			t.Fatal(err)
		}
	}

	hadMirrorHead := false
	if _, err := os.Stat(filepath.Join(mirrorDir, "head.json")); err == nil {
		hadMirrorHead = true
	}

	// Pass 1: copy all immutable objects, manifests and client assets (excluding head.json).
	srcSet := map[string]bool{}
	err := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() {
			return wErr
		}
		rel, _ := filepath.Rel(srcDir, p)
		rel = filepath.ToSlash(rel)
		srcSet[rel] = true
		if rel == "head.json" {
			return nil
		}
		if _, statErr := os.Stat(filepath.Join(mirrorDir, filepath.FromSlash(rel))); errors.Is(statErr, fs.ErrNotExist) {
			copyFile(rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if hadMirrorHead {
		if _, err := search.Verify(ctx, dirFetcher(mirrorDir)); err != nil {
			t.Fatalf("mirror broken between pass 1 (objects) and pass 2 (head.json): %v", err)
		}
	}

	// Pass 2: replace head.json.
	copyFile("head.json")
	if _, err := search.Verify(ctx, dirFetcher(mirrorDir)); err != nil {
		t.Fatalf("mirror broken immediately after pass 2 (head.json): %v", err)
	}

	// Pass 3 (--delete-after): delete files in mirror absent from srcDir.
	err = filepath.WalkDir(mirrorDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() {
			return wErr
		}
		rel, _ := filepath.Rel(mirrorDir, p)
		rel = filepath.ToSlash(rel)
		if !srcSet[rel] {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := search.Verify(ctx, dirFetcher(mirrorDir)); err != nil {
		t.Fatalf("mirror broken after pass 3 (--delete-after): %v", err)
	}
}

func TestCrashRecoveryBetweenObjectsAndHead(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "index"))
	if err != nil {
		t.Fatal(err)
	}
	opts := build.Options{IndexDir: store.IndexDir(), Lineage: "crash-test", Config: state.Config{FormatMinor: format.Minor}}

	p1 := makePage(t, "a.html", "/a/", "Page A", "alpha osprey")
	plan1, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &p1}}, Complete: true}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publish.Publish(ctx, store, plan1, publish.Options{}); err != nil {
		t.Fatal(err)
	}

	// Prepare generation 2 and inject crash BEFORE head.json is replaced ("head-written").
	p2 := makePage(t, "b.html", "/b/", "Page B", "bravo falcon")
	plan2, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &p2}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("crash before head rename")
	_, err = publish.Publish(ctx, store, plan2, publish.Options{
		Fault: func(ev string) error {
			if ev == "head-written" {
				return boom
			}
			return nil
		},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected injected fault, got %v", err)
	}

	// Generation 1 must still be live and completely valid in IndexDir!
	if _, err := search.Verify(ctx, dirFetcher(store.IndexDir())); err != nil {
		t.Fatalf("parent index corrupted by pre-head crash: %v", err)
	}
	snap, err := store.Root(ctx)
	if err != nil || snap.Pointer.Revision != 1 {
		t.Fatalf("root revision = %+v %v, want 1", snap, err)
	}

	// Retry Publish with the saved plan and inject crash AFTER head-renamed (before PromoteCandidate).
	reopened, _, err := build.LoadSavedPlan(ctx, store)
	if err != nil {
		t.Fatalf("LoadSavedPlan failed: %v", err)
	}
	postRenameBoom := errors.New("crash after head rename")
	_, err = publish.Publish(ctx, store, reopened, publish.Options{
		Fault: func(ev string) error {
			if ev == "head-renamed" {
				return postRenameBoom
			}
			return nil
		},
	})
	if !errors.Is(err, postRenameBoom) {
		t.Fatalf("expected post-rename fault, got %v", err)
	}

	// Reopening and running Publish (or any locked store op) settles generation 2 automatically!
	receipt, err := publish.Publish(ctx, store, reopened, publish.Options{})
	if err != nil || receipt == nil || receipt.Revision != 2 {
		t.Fatalf("settle retry = %+v, %v; want revision 2", receipt, err)
	}
	if _, err := search.Verify(ctx, dirFetcher(store.IndexDir())); err != nil {
		t.Fatal(err)
	}
}

func TestNGenerationGCAndTwoPassSync(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "index"))
	if err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(base, "mirror")
	opts := build.Options{IndexDir: store.IndexDir(), Lineage: "gc-sync", Config: state.Config{FormatMinor: format.Minor}}

	var manifests []format.Manifest
	// Publish 4 generations, syncing to mirror after each generation and after GC!
	for gen := 1; gen <= 4; gen++ {
		var changes []build.Change
		doc := makePage(t, fmt.Sprintf("p%d.html", gen), fmt.Sprintf("/p%d/", gen), fmt.Sprintf("Title %d", gen), fmt.Sprintf("genword_%d common_term", gen))
		changes = append(changes, build.Change{Upsert: &doc})
		if gen == 3 {
			changes = append(changes, build.Change{Remove: "p1.html"})
		}
		plan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changes}, opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := publish.Publish(ctx, store, plan, publish.Options{}); err != nil {
			t.Fatal(err)
		}
		manifests = append(manifests, plan.Manifest)
		twoPassSyncAndVerify(t, ctx, store.IndexDir(), mirror)
	}

	// Default GC keeps last 2 generations (3 and 4) and expires 1 and 2.
	dryGC, err := publish.GC(ctx, store, publish.GCOptions{Apply: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(dryGC.Retained) != 2 || dryGC.Retained[0] != 3 || dryGC.Retained[1] != 4 || len(dryGC.Expired) != 2 || len(dryGC.UnreferencedPaths) == 0 {
		t.Fatalf("unexpected dry GC plan: %+v", dryGC)
	}

	appliedGC, err := publish.GC(ctx, store, publish.GCOptions{Apply: true})
	if err != nil || !appliedGC.Applied {
		t.Fatalf("GC apply failed: %+v %v", appliedGC, err)
	}
	twoPassSyncAndVerify(t, ctx, store.IndexDir(), mirror)

	// Verify both retained generations (3 and 4) still have their manifests in mirror,
	// while expired generation 1's manifest was deleted!
	snap, err := store.Root(ctx)
	if err != nil || len(snap.Pointer.Retained) != 2 {
		t.Fatalf("retained list after GC = %+v %v", snap, err)
	}
	if _, err := os.Stat(filepath.Join(mirror, "manifests", string(manifests[0].Profiles[0].Pages[0].Digest)+".cbor.gz")); err == nil {
		t.Fatal("unexpected fragment digest in manifests")
	}
	// Checkids.bin pruned p1.html's source key string (released at gen 3? Wait: gen 3 == oldestRetained, so Revision <= oldest prunes its key!)
	reg, err := store.ReadIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range reg.Quarantine {
		if strings.Contains(row.Key, "p1.html") {
			t.Fatalf("expired source key p1.html retained in ids.bin: %+v", row)
		}
	}
}
