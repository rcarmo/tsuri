package publish

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func gcCommit(t *testing.T, s *state.Store, h Host, p *build.Plan, at time.Time) {
	t.Helper()
	o := protocolOptions(t, p)
	o.Now = func() time.Time { return at }
	r, e := Publish(context.Background(), s, h, p, o)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(context.Background(), func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		t.Fatal(e)
	}
}
func TestGCAssetExpiryAndPreparedJournal(t *testing.T) {
	ctx := context.Background()
	s, h, first, _, doc, opts := gcFixture(t)
	opts.Client = &build.ClientBundle{}
	third, e := build.Prepare(ctx, s, build.ChangeSet{}, opts)
	if e != nil {
		t.Fatal(e)
	}
	gcCommit(t, s, h, third, time.Date(2026, 11, 2, 19, 0, 0, 0, time.UTC))
	// The prepared candidate and its journal remain protected, but the journal
	// must be invalidated before the collected parent pointer is replaced.
	opts.Client = nil
	doc.Title = "next prepared"
	candidate, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	head, e := h.Head(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *state.Locked) error {
		root, e := tx.Root()
		if e != nil {
			return e
		}
		next, e := tx.Candidate()
		if e != nil {
			return e
		}
		j, e := state.NewJournal(root, *next, head.ETag)
		if e != nil {
			return e
		}
		j.Phase = state.PhaseObjectsVerified
		return tx.WriteJournal(j)
	}); e != nil {
		t.Fatal(e)
	}
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	asset := first.ClientFiles[0].Path
	if !slices.Contains(p.HostPaths, asset) {
		t.Fatal("expired client asset is not eligible", p.HostPaths)
	}
	if e = CollectGarbage(ctx, s, h, p); e != nil {
		t.Fatal(e)
	}
	phase(t, s, "")
	if _, e = h.Read(ctx, asset, 100); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("expired asset not deleted", e)
	}
	stored, e := s.Candidate(ctx)
	if e != nil || stored == nil || stored.Pointer.Manifest != candidate.Pointer.Manifest {
		t.Fatal("candidate protection lost", e)
	}
	beforeHead, _ := h.Head(ctx)
	if _, e = Publish(ctx, s, h, candidate, protocolOptions(t, candidate)); e == nil {
		t.Fatal("stale parent plan published after GC")
	}
	afterHead, _ := h.Head(ctx)
	if beforeHead.ETag != afterHead.ETag {
		t.Fatal("stale plan changed head")
	}
}
func TestGCQuarantineLedgerAndReintroducedDigest(t *testing.T) {
	ctx := context.Background()
	s, h, first, _, doc, opts := gcFixture(t)
	doc.Title = "Title"
	restored, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	gcCommit(t, s, h, restored, time.Date(2026, 11, 2, 19, 0, 0, 0, time.UTC))
	original := gcPublicClosure(t, s, first.Pointer.Manifest)
	reused := gcPublicClosure(t, s, restored.Pointer.Manifest)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	shared := 0
	for digest, d := range original {
		if _, ok := reused[digest]; ok {
			shared++
			if slices.Contains(p.HostPaths, d.Path()) {
				t.Fatal("reintroduced digest deleted", digest)
			}
		}
	}
	if shared == 0 {
		t.Fatal("no reused object fixture")
	}
	if e = CollectGarbage(ctx, s, h, p); e != nil {
		t.Fatal(e)
	}
	// Remove the live holder, expire its retained generation, and reuse its ID.
	removed, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Remove: doc.SourceKey}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	gcCommit(t, s, h, removed, time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC))
	options := gcOptions()
	options.Now = options.Now.Add(2 * time.Hour)
	p, e = PlanGC(ctx, s, options)
	if e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, s, h, p); e != nil {
		t.Fatal(e)
	}
	root, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if len(root.Pointer.IDs.Quarantine) != 1 || root.Pointer.IDs.Next != 1 {
		t.Fatal("GC deleted the issued-ID ledger")
	}
	doc.SourceKey = "new holder"
	doc.URL = "/new"
	next, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	if next.Pointer.IDs.Next != 1 || len(next.Pointer.IDs.Quarantine) != 0 {
		t.Fatal("GC did not free the eligible ID", next.Pointer.IDs)
	}
}
func TestGCOrphanOnlyAndAbsentStore(t *testing.T) {
	ctx := context.Background()
	s, _, _, _ := preparedEnvelope(t)
	// An abandoned candidate's objects become unreferenced after Discard.
	if e := s.WithLock(ctx, func(tx *state.Locked) error { return tx.Discard() }); e != nil {
		t.Fatal(e)
	}
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil || p.Pointer != "" || len(p.PrivatePaths) == 0 {
		t.Fatal(p, e)
	}
	if e = CollectGarbage(ctx, s, h, p); e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, s, h, p); e != nil {
		t.Fatal(e)
	}
	root, e := s.Root(ctx)
	if e != nil || root != nil {
		t.Fatal("orphan-only GC created root", e)
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 0 {
		t.Fatal(inventory, e)
	}
	base := t.TempDir()
	absent, e := state.Open(base+"/private", base+"/public")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = PlanGC(ctx, absent, gcOptions()); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(absent.Dir()); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("planning created absent store", e)
	}
}
