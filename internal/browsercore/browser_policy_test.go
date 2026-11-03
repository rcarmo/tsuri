package browsercore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/publish"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func TestBrowserSnapshotLifetimeAndGC(t *testing.T) {
	opt := BrowserOptions()
	if opt.SnapshotLifetime != 10*time.Minute {
		t.Fatalf("browser lifetime: %v, want 10m", opt.SnapshotLifetime)
	}
	// Both WASM entry points must use this policy, not native infinite defaults.
	for _, path := range []string{"../../client/core/main.go", "../../client/go-core/main.go"} {
		b, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(b), "browsercore.NewReactor(browsercore.BrowserOptions())") {
			t.Fatalf("%s does not select browser policy: %v", path, err)
		}
	}
	ctx := context.Background()
	root := t.TempDir()
	store, err := state.Open(filepath.Join(root, "private"), filepath.Join(root, "public"))
	if err != nil {
		t.Fatal(err)
	}
	host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var first *build.Plan
	publishText := func(text string) {
		t.Helper()
		ex, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>`+text+`</body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		p, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &build.Document{SourceKey: "a", URL: "/a", Extraction: ex}}}}, build.Options{Lineage: "browser-expiry"})
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := publish.Publish(ctx, store, host, p, publish.Options{Now: func() time.Time { return now }, Verify: publish.VerifyCandidate})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = p
		}
	}
	files := func() map[string][]byte {
		t.Helper()
		out := map[string][]byte{}
		if err := filepath.WalkDir(store.OutputDir(), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(store.OutputDir(), p)
			if err != nil {
				return err
			}
			out[filepath.ToSlash(rel)] = b
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	opt.Now = func() time.Time { return now }
	r := NewReactor(opt)
	run := func(kind uint32, args []string) ([]byte, []string) {
		t.Helper()
		op, status := reactorBegin(t, r, kind, args)
		if status != OK {
			t.Fatal(status)
		}
		return reactorDrive(t, r, op, files())
	}
	publishText("heron")
	run(Open, []string{})
	raw, _ := run(QueryKind, []string{"heron", `{"profile":"en"}`})
	var query QueryResponse
	if err := json.Unmarshal(raw, &query); err != nil || len(query.Results) != 1 {
		t.Fatalf("query: %s %v", raw, err)
	}
	ref, err := json.Marshal(query.Results[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	publishText("gull")
	// A live old tab can still resolve lazily before its snapshot expires.
	run(DataKind, []string{string(ref)})
	policy := publish.GCOptions{Now: now, Retention: 12 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: time.Minute}
	if _, err := publish.PlanGC(ctx, store, publish.GCOptions{Now: now, Retention: time.Minute, SnapshotLifetime: opt.SnapshotLifetime, CacheGrace: time.Second}); err == nil {
		t.Fatalf("understated browser lifetime accepted: %v", err)
	}
	early, err := publish.PlanGC(ctx, store, policy)
	if err != nil || len(early.HostPaths) != 0 {
		t.Fatalf("premature collection: %+v %v", early, err)
	}
	now = now.Add(13 * time.Minute)
	policy.Now = now
	gc, err := publish.PlanGC(ctx, store, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(gc.HostPaths) == 0 {
		t.Fatal("old closure did not expire")
	}
	if err := publish.CollectGarbage(ctx, store, host, gc); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.OutputDir(), first.Pointer.Manifest.Path())); !os.IsNotExist(err) {
		t.Fatalf("old manifest still present: %v", err)
	}
	// On expiry, querying refreshes before fetching any immutable object.
	raw, paths := run(QueryKind, []string{"heron", `{"profile":"en"}`})
	if err := json.Unmarshal(raw, &query); err != nil || query.Total != 0 || len(paths) == 0 || paths[0] != "head.json" {
		t.Fatalf("expired query: %s paths=%v err=%v", raw, paths, err)
	}
	op, status := reactorBegin(t, r, DataKind, []string{string(ref)})
	if status != OK {
		t.Fatal(status)
	}
	if status = r.Next(op); status != Error {
		t.Fatalf("old data reference was not rejected before lazy fetch: %d", status)
	}
	var failure reactorFailure
	if err := json.Unmarshal(reactorCopyOutput(t, r), &failure); err != nil || failure.Code != "inconsistent" {
		t.Fatalf("stale reference: %+v %v", failure, err)
	}
	r.Close(op)
}
