package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

type uncertainRecordHost struct {
	Host
	fail bool
}

func (h *uncertainRecordHost) SwapHead(ctx context.Context, tag string, b []byte) error {
	if err := h.Host.SwapHead(ctx, tag, b); err != nil {
		return err
	}
	if h.fail {
		return fmt.Errorf("lost acknowledgement")
	}
	return nil
}
func TestRecordPublicationCanRemoveLastDocument(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	host := &LocalHost{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	source := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return host.Get(ctx, d.Path(), int64(d.StoredSize))
	}
	options := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: up}}}, nil, options, "empty-publication", source)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishRecords(ctx, store, first, host)
	if err != nil {
		t.Fatal(err)
	}
	parent, err = store.Verify(ctx, receipt.Root)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Remove: "a"}}, nil, options, "empty-publication", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PublishRecords(ctx, store, empty, host); err != nil {
		t.Fatal(err)
	}
	engine, err := search.Open(ctx, Fetcher(host))
	if err != nil {
		t.Fatal(err)
	}
	results, err := engine.Search(ctx, "heron", "en")
	if err != nil || len(results) != 0 {
		t.Fatalf("empty corpus search returned %d results: %v", len(results), err)
	}
	if _, err = search.Verify(ctx, Fetcher(host)); err != nil {
		t.Fatalf("empty corpus verification: %v", err)
	}
}

func TestRecordGenerationPublication(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Dir: t.TempDir()}
	source := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return host.Get(ctx, d.Path(), int64(d.StoredSize))
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up := func(k, lang, text, tag, rank string) *build.Upsert {
		ex, e := analysis.ExtractHTML(k, []byte("<html lang="+lang+"><body>"+text+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		ex.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {tag}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: rank}}, Meta: map[string]string{"description": "marsh"}}
		return &build.Upsert{SourceKey: k, URL: "/" + k, Title: "Heron", Extraction: ex}
	}
	a := up("a", "en", "fishing river", "river", "2")
	b := up("b", "pt", "pesca lago", "lake", "1")
	plan, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: a}, {Upsert: b}}, []string{"description"}, opt, "record-publish", source)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishRecords(ctx, store, plan, host)
	if err != nil || !receipt.Verified {
		t.Fatalf("publish %+v %v", receipt, err)
	}
	engine, err := search.Open(ctx, Fetcher(host))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct{ text, profile string }{{"fishing", "en"}, {"pesca", "pt"}, {"marsh", "en"}, {"heron", "pt"}} {
		r, e := engine.Search(ctx, q.text, q.profile)
		if e != nil || len(r) != 1 {
			t.Fatalf("query %+v %d %v", q, len(r), e)
		}
	}
	parent, err = store.Verify(ctx, receipt.Root)
	if err != nil {
		t.Fatal(err)
	}
	no, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: a}}, []string{"description"}, opt, "record-publish", source)
	if err != nil || !no.Unchanged {
		t.Fatalf("noop %v", err)
	}
	before, tag, err := host.ReadHead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PublishRecords(ctx, store, no, host); err != nil {
		t.Fatal(err)
	}
	after, newTag, _ := host.ReadHead(ctx)
	if tag != newTag || string(before) != string(after) {
		t.Fatal("noop switched head")
	}
	edited := up("a", "en", "salmon marsh", "lake", "3")
	next, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: edited}}, []string{"description"}, opt, "record-publish", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PublishRecords(ctx, store, next, &uncertainRecordHost{Host: host, fail: true}); err == nil {
		t.Fatal("uncertain swap accepted")
	}
	if _, err = os.Stat(recordJournalPath(store)); err != nil {
		t.Fatal("journal missing")
	}
	if _, err = PublishRecords(ctx, store, next, host); err == nil {
		t.Fatal("unrecovered publication not blocked")
	}
	recovered, err := RecoverRecords(ctx, store, host)
	if err != nil || !recovered.Verified || recovered.Root != next.Delta.Root() {
		t.Fatalf("recovery %+v %v", recovered, err)
	}
	engine, err = search.Open(ctx, Fetcher(host))
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Search(ctx, "salmon", "en")
	if err != nil || len(r) != 1 {
		t.Fatalf("recovered query %v", err)
	}
	if _, err = search.Verify(ctx, Fetcher(host)); err != nil {
		t.Fatal(err)
	}
	// A stale parent cannot publish a second branch after recovery.
	if _, err = PublishRecords(ctx, store, next, host); err == nil {
		t.Fatal("stale private branch accepted")
	}
}

func TestRecordPublicationFailureBeforeHead(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Dir: t.TempDir()}
	source := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return host.Get(ctx, d.Path(), int64(d.StoredSize))
	}
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}}, nil, index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}, "failure", source)
	if err != nil {
		t.Fatal(err)
	}
	// Remove a required new object: verification must fail before a head write.
	for path := range plan.Files {
		if strings.HasPrefix(path, "objects/") {
			delete(plan.Files, path)
		}
	}
	if _, err = PublishRecords(ctx, store, plan, host); err == nil {
		t.Fatal("incomplete closure published")
	}
	head, _, err := host.ReadHead(ctx)
	if err != nil || head != nil {
		t.Fatal("head written before verification")
	}
	recovered, err := RecoverRecords(ctx, store, host)
	if err != nil || recovered.Verified {
		t.Fatalf("unpublished recovery %+v %v", recovered, err)
	}
	if root, err := store.Head(ctx); err != nil || root != "" {
		t.Fatal("private parent changed")
	}
}

func TestRecordPublicationPrivatePreflight(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Dir: t.TempDir()}
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}}, nil, index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}, "preflight", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A tampered caller parent must not become publicly visible before CommitDelta rejects it.
	forged := plan
	forged.ParentRoot = ""
	other, _, err := store.Apply(ctx, "", []state.RecordChange{{Key: "foreign", Value: []byte("v")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CompareAndSwap(ctx, "", other); err != nil {
		t.Fatal(err)
	}
	forged.ParentRoot = other
	if _, err = PublishRecords(ctx, store, forged, host); err == nil {
		t.Fatal("foreign delta parent accepted")
	}
	head, _, err := host.ReadHead(ctx)
	if err != nil || head != nil {
		t.Fatal("private preflight failed after public head changed")
	}
}

func TestRecordPublicationStaleNoop(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	host := &LocalHost{Dir: t.TempDir()}
	root, _, err := store.Apply(ctx, "", []state.RecordChange{{Key: "foreign", Value: []byte("v")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CompareAndSwap(ctx, "", root); err != nil {
		t.Fatal(err)
	}
	// Even if public bytes agree, private lineage may not be silently skipped.
	if _, err = PublishRecords(ctx, store, build.RecordGeneration{Unchanged: true, ParentRoot: "", Head: nil}, host); err == nil {
		t.Fatal("stale no-op accepted")
	}
}

// Registry deltas must reach the real published reader, not just private roots.
func TestRecordRegistryPublicationSequence(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	host := &LocalHost{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	source := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return host.Get(ctx, d.Path(), int64(d.StoredSize))
	}
	options := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up := func(key, lang, text, title string, sorted bool) *build.Upsert {
		ex, e := analysis.ExtractHTML(key, []byte("<html lang="+lang+"><body>"+text+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		if sorted {
			ex.Fields = &analysis.Fields{Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "1"}}}
		}
		return &build.Upsert{SourceKey: key, URL: "/" + key, Title: title, Extraction: ex}
	}
	apply := func(changes []build.Change) build.RecordGeneration {
		t.Helper()
		p, e := build.PrepareRecordGeneration(ctx, store, parent, changes, nil, options, "registry-sequence", source)
		if e != nil {
			t.Fatal(e)
		}
		receipt, e := PublishRecords(ctx, store, p, host)
		if e != nil {
			t.Fatal(e)
		}
		parent, e = store.Verify(ctx, receipt.Root)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = search.Verify(ctx, Fetcher(host)); e != nil {
			t.Fatal(e)
		}
		return p
	}
	query := func(text, profile string, want int) {
		t.Helper()
		engine, e := search.Open(ctx, Fetcher(host))
		if e != nil {
			t.Fatal(e)
		}
		rows, e := engine.Search(ctx, text, profile)
		if e != nil || len(rows) != want {
			t.Fatalf("%s/%s got %d want %d: %v", text, profile, len(rows), want, e)
		}
	}
	apply([]build.Change{{Upsert: up("a", "en", "river", "Heron", true)}, {Upsert: up("b", "pt", "pesca", "Lago", false)}})
	query("heron", "en", 1)
	query("pesca", "pt", 1)
	moved := up("a", "pt", "salmon", "", false)
	apply([]build.Change{{Upsert: moved}})
	query("salmon", "pt", 1)
	query("pesca", "pt", 1)
	query("heron", "pt", 0)
	head, tag, e := host.ReadHead(ctx)
	if e != nil {
		t.Fatal(e)
	}
	p := apply([]build.Change{{Upsert: moved}})
	if !p.Unchanged {
		t.Fatal("repeat changed generation")
	}
	after, nextTag, e := host.ReadHead(ctx)
	if e != nil || string(after) != string(head) || tag != nextTag {
		t.Fatal("noop changed public head")
	}
	apply([]build.Change{{Remove: "a"}})
	query("salmon", "pt", 0)
	query("pesca", "pt", 1)
}

func TestRecordPublicationRejectsForgedNoop(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	host := &LocalHost{Dir: t.TempDir()}
	// Matching absent heads alone are not a verified generation.
	if _, err := PublishRecords(ctx, s, build.RecordGeneration{Unchanged: true}, host); err == nil {
		t.Fatal("forged empty no-op certified")
	}
}

func TestRecordPublicationRejectsExtraneousWrite(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Dir: t.TempDir()}
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := build.PrepareRecordGeneration(ctx, s, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}}, nil, index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}, "audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	protected := filepath.Join(host.Dir, "index.html")
	if err = os.WriteFile(protected, []byte("site"), 0600); err != nil {
		t.Fatal(err)
	}
	p.Files["index.html"] = []byte("overwritten")
	if _, err = PublishRecords(ctx, s, p, host); err == nil {
		t.Fatal("arbitrary staging path accepted")
	}
	b, err := os.ReadFile(protected)
	if err != nil || string(b) != "site" {
		t.Fatal("public file overwritten before rejection")
	}
}

func TestRecordPublicationRejectsPersistedManifestDrift(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Dir: t.TempDir()}
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}}, nil, index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}, "audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := store.Get(ctx, p.Delta.Root(), "generation/current")
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Manifest format.Manifest
		Head     []byte
	}
	if err = json.Unmarshal(b, &persisted); err != nil {
		t.Fatal(err)
	}
	persisted.Manifest.Revision++
	b, err = json.Marshal(persisted)
	if err != nil {
		t.Fatal(err)
	}
	p.Delta, _, err = store.ExtendDelta(ctx, p.Delta, []state.RecordChange{{Key: "generation/current", Value: b}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PublishRecords(ctx, store, p, host); err == nil {
		t.Fatal("manifest drift accepted")
	}
	head, _, err := host.ReadHead(ctx)
	if err != nil || head != nil {
		t.Fatal("head changed despite drift")
	}
	// An uncertain handoff must not promote the same inconsistent candidate.
	if err = writeRecordJournal(store, recordJournal{Candidate: p.Delta.Root(), Head: p.Head, Manifest: p.Manifest}); err != nil {
		t.Fatal(err)
	}
	if err = host.SwapHead(ctx, "", p.Head); err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverRecords(ctx, store, host); err == nil {
		t.Fatal("inconsistent candidate recovered")
	}
	if root, err := store.Head(ctx); err != nil || root != "" {
		t.Fatal("private root promoted")
	}
	if _, err = os.Stat(recordJournalPath(store)); err != nil {
		t.Fatal("journal discarded")
	}
}

func TestRecordClientBundleUpdates(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Dir: t.TempDir()}
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>heron</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	source := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return host.Get(ctx, d.Path(), int64(d.StoredSize))
	}
	assets := []format.ClientFile{}
	for _, name := range format.ClientNames {
		assets = append(assets, format.ClientFile{Name: name, Data: []byte(name)})
	}
	p, err := build.PrepareRecordGeneration(ctx, store, parent, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}}, nil, opt, "client", source, build.WithClient(assets))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishRecords(ctx, store, p, host)
	if err != nil {
		t.Fatal(err)
	}
	parent, err = store.Verify(ctx, receipt.Root)
	if err != nil {
		t.Fatal(err)
	}
	no, err := build.PrepareRecordGeneration(ctx, store, parent, nil, nil, opt, "client", source)
	if err != nil || !no.Unchanged || string(no.Head) != string(p.Head) {
		t.Fatalf("bundle not retained: %v", err)
	}
	assets[0].Data = []byte("changed")
	next, err := build.PrepareRecordGeneration(ctx, store, parent, nil, nil, opt, "client", source, build.WithClient(assets))
	if err != nil || next.Unchanged || string(next.Head) == string(p.Head) {
		t.Fatalf("bundle update ignored: %v", err)
	}
	if _, err = PublishRecords(ctx, store, next, host); err != nil {
		t.Fatal(err)
	}
}
