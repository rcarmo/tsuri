package build

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func prepareStore(t testing.TB) *state.Store {
	t.Helper()
	base := t.TempDir()
	s, e := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func prepareOptions() Options {
	return Options{Config: state.Config{Metadata: []string{"a", "z"}}, Lineage: "prepare"}
}
func upserts(docs ...Document) ChangeSet {
	c := ChangeSet{}
	for i := range docs {
		doc := docs[i]
		c.Changes = append(c.Changes, Change{Upsert: &doc})
	}
	return c
}
func prepareRequired(t testing.TB, s *state.Store, c ChangeSet, o Options) *Plan {
	t.Helper()
	p, e := Prepare(context.Background(), s, c, o)
	if e != nil || p == nil {
		t.Fatalf("prepare candidate: %v", e)
	}
	return p
}

// Fixture promotion uses the durable M3 receipt contract, not a public host.
func commitPrepared(t testing.TB, s *state.Store, p *Plan) {
	t.Helper()
	e := s.WithLock(context.Background(), func(tx *state.Locked) error {
		candidate, e := tx.Candidate()
		if e != nil {
			return e
		}
		if candidate == nil {
			return invalid("fixture candidate missing")
		}
		etag := ""
		if p.Parent != nil {
			etag = "fixture-parent"
		}
		j, e := state.NewJournal(p.Parent, *candidate, etag)
		if e != nil {
			return e
		}
		j.Phase = state.PhaseVisible
		if e = tx.WriteJournal(j); e != nil {
			return e
		}
		r := state.Receipt{Lineage: j.Lineage, Revision: j.Revision, ParentManifest: j.ParentManifest, Manifest: j.Manifest.Digest, HeadTag: j.HeadTag, Verified: true, VerifiedAt: fmt.Sprintf("2026-11-02T10:%02d:00Z", j.Revision)}
		if e = tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	})
	if e != nil {
		t.Fatal(e)
	}
}
func fileSnapshot(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		out[path] = fmt.Sprintf("%s/%d/%v", b, info.ModTime().UnixNano(), info.Mode())
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func equalSnapshots(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
func requirePreparedRoots(t testing.TB, s *state.Store, p *Plan, docs []Document) {
	t.Helper()
	ctx := context.Background()
	kc := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	dc := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	assigned := []index.Document{}
	private := []tree.Item{}
	keys, urls := []tree.Item{}, []tree.Item{}
	for _, doc := range docs {
		item, ok, e := tree.Lookup(ctx, s.Fetch, kc, p.Pointer.Keys.Native(), format.TextKey(doc.SourceKey))
		if e != nil || !ok {
			t.Fatal("missing source holder", doc.SourceKey, e)
		}
		v, e := kc.Value(item)
		if e != nil {
			t.Fatal(e)
		}
		id := v.(format.KeyRow).DocID
		assigned = append(assigned, index.Document{ID: id, URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
		keys = append(keys, item)
		u, e := kc.Item(format.KeyRow{SourceKey: doc.URL, DocID: id})
		if e != nil {
			t.Fatal(e)
		}
		urls = append(urls, u)
	}
	g, e := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: p.Pointer.Lineage, Revision: p.Pointer.Revision, Metadata: p.Pointer.Config.Metadata, Assets: p.Manifest.Assets}, assigned)
	if e != nil {
		t.Fatal(e)
	}
	if g.ManifestObject.Descriptor != p.ManifestObject.Descriptor || !bytes.Equal(g.ManifestObject.Stored, p.ManifestObject.Stored) {
		t.Fatal("candidate differs from complete generation")
	}
	byID := map[uint32]Document{}
	for i, a := range assigned {
		byID[a.ID] = docs[i]
	}
	for _, c := range g.Contributions {
		doc := byID[c.DocID]
		fp, e := Fingerprint(p.Pointer.Config, doc)
		if e != nil {
			t.Fatal(e)
		}
		row := format.DocRecord{DocID: c.DocID, SourceKey: doc.SourceKey, Fingerprint: fp, Profile: analysis.ProfileFor(doc.Extraction.Language).Name, URL: doc.URL, FieldKeys: c.FieldKeys, Filters: c.Filters, Sorts: c.Sorts, Fragment: c.Fragment}
		item, e := dc.Item(row)
		if e != nil {
			t.Fatal(e)
		}
		private = append(private, item)
	}
	for _, pair := range []struct {
		c     tree.Collection
		items []tree.Item
		root  format.Root
	}{{dc, private, p.Pointer.Docs.Native()}, {kc, keys, p.Pointer.Keys.Native()}, {kc, urls, p.Pointer.URLs.Native()}} {
		slices.SortFunc(pair.items, func(a, b tree.Item) int { return format.Compare(a.Key(), b.Key()) })
		built, e := tree.Build(ctx, pair.c, pair.items)
		if e != nil {
			t.Fatal(e)
		}
		a, _ := fingerprintEncoder.Marshal(built.Root)
		b, _ := fingerprintEncoder.Marshal(pair.root)
		if !bytes.Equal(a, b) {
			t.Fatal("private root differs from full build", pair.c.Role)
		}
	}
	if e = p.Pointer.Validate(false); e != nil {
		t.Fatal(e)
	}
}

func TestPrepareInitialStoredCandidate(t *testing.T) {
	s := prepareStore(t)
	a, b := document(t, "a"), document(t, "b")
	c := upserts(b, a)
	c.Complete = true
	p := prepareRequired(t, s, c, prepareOptions())
	if p.Unchanged || p.Parent != nil || p.Pointer.Revision != 1 || p.Counters.DocumentsAnalysed != 2 || p.Counters.BytesWritten == 0 {
		t.Fatal("incorrect initial plan")
	}
	requirePreparedRoots(t, s, p, []Document{a, b})
	root, e := s.Root(context.Background())
	if e != nil || root != nil {
		t.Fatal("Prepare changed published root", e)
	}
	candidate, e := s.Candidate(context.Background())
	if e != nil || candidate == nil || candidate.Pointer.HeadTag != p.Pointer.HeadTag {
		t.Fatal("candidate was not stored", e)
	}
	j, e := s.Journal(context.Background())
	if e != nil || j != nil {
		t.Fatal("Prepare created a publication journal", e)
	}
}
func TestPrepareNoopLeavesFilesUnchanged(t *testing.T) {
	s := prepareStore(t)
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	before := fileSnapshot(t, s.Dir())
	p = prepareRequired(t, s, upserts(a), prepareOptions())
	if !p.Unchanged || p.Counters.DocumentsAnalysed != 0 || p.Counters.BytesWritten != 0 || len(p.Public) != 0 || len(p.Private) != 0 {
		t.Fatal("equal fingerprint did work")
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("no-op changed private files")
	}
}
func TestPrepareSwapsCompleteAndEquivalentRoots(t *testing.T) {
	s := prepareStore(t)
	a, b, c := document(t, "a"), document(t, "b"), document(t, "c")
	p := prepareRequired(t, s, upserts(a, b, c), prepareOptions())
	commitPrepared(t, s, p)
	a.URL, b.URL = b.URL, a.URL
	changes := upserts(a, b)
	changes.Complete = true
	before, _ := s.Root(context.Background())
	p = prepareRequired(t, s, changes, prepareOptions())
	requirePreparedRoots(t, s, p, []Document{a, b})
	after, _ := s.Root(context.Background())
	if before.Digest != after.Digest {
		t.Fatal("Prepare changed root")
	}
	if len(p.Pointer.IDs.Quarantine) != 1 || p.Pointer.IDs.Quarantine[0].Key != "c" {
		t.Fatal("complete omission was not quarantined")
	}
}
func TestPrepareDryRunSourceUnchanged(t *testing.T) {
	s := prepareStore(t)
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	before := fileSnapshot(t, s.Dir())
	a.Title = "changed"
	o := prepareOptions()
	o.DryRun = true
	o.ScratchDir = filepath.Join(t.TempDir(), "scratch")
	p = prepareRequired(t, s, upserts(a), o)
	if !p.DryRun || p.Unchanged || p.Counters.DocumentsAnalysed != 1 {
		t.Fatal("incorrect scratch plan")
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("dry run mutated source")
	}
	scratch, e := state.Open(o.ScratchDir, s.OutputDir())
	if e != nil {
		t.Fatal(e)
	}
	candidate, e := scratch.Candidate(context.Background())
	if e != nil || candidate == nil {
		t.Fatal("missing scratch candidate", e)
	}
}
