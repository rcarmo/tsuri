package publish

import (
	"context"
	"fmt"
	"os"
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
