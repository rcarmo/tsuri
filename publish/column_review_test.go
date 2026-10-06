package publish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestReviewV1TermlessMigration(t *testing.T) {
	ctx := context.Background()
	data, err := os.ReadFile("../testdata/fixtures/legacy-v1/bundle.json")
	if err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		Files map[string]struct {
			SHA256 string `json:"sha256"`
			Base64 []byte `json:"base64"`
		}
	}
	if err = json.Unmarshal(data, &bundle); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for path, f := range bundle.Files {
		sum := sha256.Sum256(f.Base64)
		if hex.EncodeToString(sum[:]) != f.SHA256 {
			t.Fatal("fixture digest", path)
		}
		files[path] = f.Base64
	}
	b := files["state.gz"]
	st, err := state.Unmarshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := search.Verify(ctx, &search.MapFetcher{Files: files}); err != nil {
		t.Fatal("retained v1 reader", err)
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(ctx, st, nil, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckPlan(p, sink, st.Inventory); err != nil {
		t.Fatalf("migration of valid v1 generation must publish: %v", err)
	}
	manifest, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil || manifest.Schema != format.QueryManifestSchema || p.Candidate.Options.PostingsLayout != state.HotPostingsLayout {
		t.Fatalf("no-op old-state migration did not declare current layout: %v", err)
	}
	noop, err := build.Prepare(ctx, p.Candidate, nil, build.MemorySink{})
	if err != nil || !noop.Unchanged || noop.Candidate != nil {
		t.Fatalf("second migrated no-op changed generation: %v", err)
	}
}
func TestReviewReusedColumnClosureGC(t *testing.T) {
	f := newGC(t)
	var changes []build.Change
	for i := 0; i < 12; i++ {
		changes = append(changes, upsert(t, fmt.Sprintf("p%02d", i), "heron"))
	}
	p1, _ := f.publish(changes...)
	f.now = f.now.Add(time.Minute)
	c := upsert(t, "p00", "heron")
	c.Upsert.Title = "different title"
	p2, sink := f.prepare(c)
	m, err := format.DecodeManifest(p2.Manifest, sink[p2.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	root := *m.Languages[0].QueryValues
	parentBytes, err := os.ReadFile(filepath.Join(f.host.Dir, root.Path()))
	if err != nil {
		t.Fatal(err)
	}
	r, err := format.DecodeRecord(root, parentBytes)
	if err != nil {
		t.Fatal(err)
	}
	child := r.(*format.Directory).Entries[0].Descriptor()
	if child.Kind != format.KindDirectory {
		t.Fatal("need nested tree")
	}
	missing := child.Path()
	if !slices.Contains(p2.Reused, missing) {
		t.Fatal("not reused")
	}
	delete(p2.Candidate.Inventory, missing)
	p2.Reused = slices.DeleteFunc(p2.Reused, func(p string) bool { return p == missing })
	p2.Obsolete = append(p2.Obsolete, missing)
	if err := CheckPlan(p2, sink, p1.Candidate.Inventory); err != nil {
		t.Log("correctly rejected incomplete closure", err)
		return
	}
	t.Fatalf("CheckPlan accepted an incomplete reused column closure: %s", missing)
}
