package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func allGenerationObjects(t testing.TB, fetch tree.Fetch, p state.Pointer) map[format.Digest]format.Descriptor {
	t.Helper()
	ctx := context.Background()
	public, e := collectPublic(ctx, fetch, []format.Descriptor{p.Manifest}, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	out := map[format.Digest]format.Descriptor{}
	for _, o := range public {
		out[o.Descriptor.Digest] = o.Descriptor
	}
	var visit func(format.Descriptor)
	visit = func(d format.Descriptor) {
		if old, ok := out[d.Digest]; ok {
			if old != d {
				t.Fatal("closure descriptor conflict")
			}
			return
		}
		out[d.Digest] = d
		raw, e := fetch(ctx, d)
		if e != nil {
			t.Fatal(e)
		}
		r, e := format.DecodeRecord(raw, d, format.Context{Private: true})
		if e != nil {
			t.Fatal(e)
		}
		if n, ok := r.(*format.Node); ok {
			for _, entry := range n.Entries {
				visit(entry.Child)
			}
		}
	}
	for _, root := range []state.Root{p.Docs, p.Keys, p.URLs, p.Intervals} {
		for _, entry := range root.Entries {
			visit(entry.Child)
		}
	}
	return out
}
func requireExactPlanDelta(t testing.TB, p *Plan) {
	t.Helper()
	old := map[format.Digest]format.Descriptor{}
	if p.Parent != nil {
		old = allGenerationObjects(t, p.Reader(), p.Parent.Pointer)
	}
	next := allGenerationObjects(t, p.Reader(), p.Pointer)
	actualAdd := map[format.Digest]bool{}
	actualRemove := map[format.Digest]bool{}
	for _, objects := range [][]tree.Object{p.Public, p.Private} {
		for _, o := range objects {
			d := o.Descriptor
			if _, exists := old[d.Digest]; exists {
				t.Fatal("already reachable object was emitted", d.Kind)
			}
			if next[d.Digest] != d || actualAdd[d.Digest] {
				t.Fatal("unreachable or duplicate added object")
			}
			actualAdd[d.Digest] = true
		}
	}
	for _, d := range p.Released {
		if old[d.Digest] != d || actualRemove[d.Digest] {
			t.Fatal("unknown or duplicate release")
		}
		if _, live := next[d.Digest]; live {
			t.Fatal("still-reachable object was released")
		}
		actualRemove[d.Digest] = true
	}
	for digest := range next {
		if _, same := old[digest]; !same && !actualAdd[digest] {
			t.Fatal("new closure object missing")
		}
	}
	for digest := range old {
		if _, same := next[digest]; !same && !actualRemove[digest] {
			t.Fatal("old closure object was not released")
		}
	}
}
func TestPrepareEmptyRemovalAndRestoration(t *testing.T) {
	s := prepareStore(t)
	o := prepareOptions()
	empty := prepareRequired(t, s, ChangeSet{}, o)
	requirePreparedRoots(t, s, empty, nil)
	requireExactPlanDelta(t, empty)
	commitPrepared(t, s, empty)
	a, b := document(t, "a"), document(t, "b")
	p := prepareRequired(t, s, upserts(a, b), o)
	commitPrepared(t, s, p)
	c := document(t, "c")
	changes := upserts(c)
	changes.Changes = append(changes.Changes, Change{Remove: "a"})
	p = prepareRequired(t, s, changes, o)
	if p.Pointer.IDs.Next != 3 || len(p.Pointer.IDs.Quarantine) != 1 || p.Pointer.IDs.Quarantine[0].ID != 0 {
		t.Fatal("retained ID was reused")
	}
	requireExactPlanDelta(t, p)
	commitPrepared(t, s, p)
	d := document(t, "d")
	p = prepareRequired(t, s, upserts(d, a), o)
	requirePreparedRoots(t, s, p, []Document{a, b, c, d})
	if p.Pointer.IDs.Next != 4 || len(p.Pointer.IDs.Quarantine) != 0 {
		t.Fatal("restoration was not reserved")
	}
	requireExactPlanDelta(t, p)
	commitPrepared(t, s, p)
	p = prepareRequired(t, s, ChangeSet{Complete: true}, o)
	requirePreparedRoots(t, s, p, nil)
	requireExactPlanDelta(t, p)
	if len(p.Pointer.IDs.Quarantine) != 4 {
		t.Fatal("remove all did not quarantine holders")
	}
}
func TestPrepareSharedLookupIntervals(t *testing.T) {
	s := prepareStore(t)
	o := prepareOptions()
	docs := []Document{}
	for i := 0; i < 500; i++ {
		key := fmt.Sprintf("/key/%04d/%s", i, strings.Repeat("k", 400))
		doc := document(t, key)
		doc.URL = key
		docs = append(docs, doc)
	}
	p := prepareRequired(t, s, upserts(docs...), o)
	a, _ := fingerprintEncoder.Marshal(p.Pointer.Keys)
	b, _ := fingerprintEncoder.Marshal(p.Pointer.URLs)
	if !bytes.Equal(a, b) || p.Pointer.Keys.Level < 2 {
		t.Fatal("fixture does not share nested lookup objects")
	}
	requireExactPlanDelta(t, p)
	commitPrepared(t, s, p)
	changed := docs[200]
	changed.URL = "/replacement"
	p = prepareRequired(t, s, upserts(changed), o)
	requireExactPlanDelta(t, p)
	commitPrepared(t, s, p)
	p = prepareRequired(t, s, upserts(docs[200]), o)
	requireExactPlanDelta(t, p)
	requirePreparedRoots(t, s, p, docs)
}
func TestPrepareConfigurationRebuild(t *testing.T) {
	s := prepareStore(t)
	a, b := document(t, "a"), document(t, "b")
	o := prepareOptions()
	p := prepareRequired(t, s, upserts(a, b), o)
	commitPrepared(t, s, p)
	before := fileSnapshot(t, s.Dir())
	o.Config.Metadata = []string{"a"}
	if _, e := Prepare(context.Background(), s, upserts(a, b), o); state.CodeOf(e) != state.CodeConfigChangeRequiresComplete {
		t.Fatal("incomplete configuration accepted", e)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("rejected configuration wrote files")
	}
	c := upserts(a, b)
	c.Complete = true
	p = prepareRequired(t, s, c, o)
	requirePreparedRoots(t, s, p, []Document{a, b})
	requireExactPlanDelta(t, p)
	if p.Counters.DocumentsAnalysed != 2 || p.Counters.ObjectsRead["fragment"] != 0 {
		t.Fatal("complete rebuild read old fragments or skipped analysis")
	}
}
func TestPrepareAssetLibraryInheritanceAndOutput(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	a := document(t, "a")
	o := prepareOptions()
	files := []index.AssetFile{{Path: "client/0123456789abcdef/tsuri.js", Bytes: []byte("export default 1;")}}
	o.Client = &ClientBundle{Files: files}
	p := prepareRequired(t, s, upserts(a), o)
	h, e := format.DecodeHead(p.Head)
	if e != nil || h.Client != nil {
		t.Fatal("asset-bearing library acquired an entry", e)
	}
	output, e := p.Output(ctx, files)
	if e != nil {
		t.Fatal(e)
	}
	if e = output.Write(ctx, s.OutputDir()); e != nil {
		t.Fatal(e)
	}
	head, e := os.ReadFile(filepath.Join(s.OutputDir(), "head.json"))
	if e != nil || !bytes.Equal(head, p.Head) {
		t.Fatal("local Output head differs", e)
	}
	commitPrepared(t, s, p)
	o.Client = nil
	a.Title = "changed"
	p = prepareRequired(t, s, upserts(a), o)
	h, e = format.DecodeHead(p.Head)
	if e != nil || h.Client != nil || len(p.Manifest.Assets) != 1 {
		t.Fatal("library declaration inheritance failed", e)
	}
	requireExactPlanDelta(t, p)
	commitPrepared(t, s, p)
	before := fileSnapshot(t, s.Dir())
	o.Client = &ClientBundle{Entry: files[0].Path, Files: []index.AssetFile{{Path: files[0].Path, Bytes: []byte("different")}}}
	if _, e = Prepare(ctx, s, ChangeSet{}, o); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal("mutable published asset path accepted", e)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("rejected asset replacement changed files")
	}
	o.Client = &ClientBundle{Entry: files[0].Path, Files: files}
	p = prepareRequired(t, s, ChangeSet{}, o)
	h, e = format.DecodeHead(p.Head)
	if e != nil || h.Client == nil {
		t.Fatal("explicit client entry missing", e)
	}
	if p.Counters.DocumentsAnalysed != 0 {
		t.Fatal("client-only change analysed documents")
	}
	if len(p.ClientFiles) != 0 {
		t.Fatal("unchanged declared client bytes were staged again")
	}
	requireExactPlanDelta(t, p)
	commitPrepared(t, s, p)
	o.Client = nil
	p = prepareRequired(t, s, upserts(a), o)
	if !p.Unchanged {
		t.Fatal("entry did not survive head reconstruction")
	}
}
func TestPrepareSafeJournalReplacement(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	o := prepareOptions()
	a, b := document(t, "a"), document(t, "b")
	p := prepareRequired(t, s, upserts(a, b), o)
	commitPrepared(t, s, p)
	changed := a
	changed.Title = "candidate"
	candidate := prepareRequired(t, s, upserts(changed), o)
	e := s.WithLock(ctx, func(tx *state.Locked) error {
		snapshot, e := tx.Candidate()
		if e != nil {
			return e
		}
		j, e := state.NewJournal(candidate.Parent, *snapshot, "fixture-parent")
		if e != nil {
			return e
		}
		return tx.WriteJournal(j)
	})
	if e != nil {
		t.Fatal(e)
	}
	before := fileSnapshot(t, s.Dir())
	bad := a
	bad.URL = b.URL
	if _, e = Prepare(ctx, s, upserts(bad), o); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal("bad replacement accepted", e)
	}
	p = prepareRequired(t, s, upserts(a), o)
	if !p.Unchanged || !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("no-op or malformed input abandoned candidate")
	}
	changed.Title = "replacement"
	p = prepareRequired(t, s, upserts(changed), o)
	j, e := s.Journal(ctx)
	if e != nil || j != nil {
		t.Fatal("safe replacement kept stale journal", e)
	}
	requireExactPlanDelta(t, p)
}
func TestPrepareRejectedOptionsAndDryPaths(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	o := prepareOptions()
	o.Client = &ClientBundle{Entry: "client/x/tsuri.js"}
	if _, e := Prepare(ctx, s, ChangeSet{}, o); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal(e)
	}
	if _, e := os.Stat(s.Dir()); !os.IsNotExist(e) {
		t.Fatal("malformed input created source")
	}
	o = prepareOptions()
	o.DryRun = true
	for _, path := range []string{"", s.Dir(), filepath.Join(s.Dir(), "scratch"), filepath.Dir(s.Dir()), s.OutputDir(), filepath.Join(s.OutputDir(), "scratch")} {
		o.ScratchDir = path
		if _, e := Prepare(ctx, s, ChangeSet{}, o); state.CodeOf(e) != state.CodeInvalidPlan {
			t.Fatal("overlapping scratch accepted", path, e)
		}
	}
	o.ScratchDir = filepath.Join(t.TempDir(), "scratch")
	p := prepareRequired(t, s, ChangeSet{}, o)
	if !p.DryRun {
		t.Fatal("not dry")
	}
	if _, e := os.Stat(s.Dir()); !os.IsNotExist(e) {
		t.Fatal("fresh dry run created source")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := Prepare(cancelled, s, ChangeSet{}, prepareOptions()); !errors.Is(e, context.Canceled) {
		t.Fatal("cancelled request accepted", e)
	}
}
func TestPrepareReturnedCandidateFaultRetry(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	armed := false
	sentinel := errors.New("candidate rename fault")
	s, e := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"), state.WithFaultHook(func(event state.Event) error {
		if armed && event.Operation == "renamed" && event.Path == "candidate.json" {
			armed = false
			return sentinel
		}
		return nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	parent, _ := s.Root(ctx)
	a.Title = "changed"
	armed = true
	if _, e = Prepare(ctx, s, upserts(a), prepareOptions()); !errors.Is(e, sentinel) {
		t.Fatal("fault not observed", e)
	}
	after, _ := s.Root(ctx)
	if parent.Digest != after.Digest {
		t.Fatal("failed Prepare changed root")
	}
	p = prepareRequired(t, s, upserts(a), prepareOptions())
	if p.Counters.BytesWritten != 0 || len(p.Counters.ObjectsWritten) != 0 {
		t.Fatal("retry rewrote installed bytes")
	}
	requireExactPlanDelta(t, p)
}
