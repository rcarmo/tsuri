package build

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/index"
)

func TestPrepareSpooledInitial(t *testing.T) {
	ctx := context.Background()
	changes, docs := spooledFixture(t, 35)
	docs[4].Extraction.Language = "pt"
	changes = upserts(docs...)
	changes.Complete = true
	scratch := t.TempDir()
	spool, err := NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	for _, c := range changes.Changes {
		if err := spool.Append(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	opts := prepareOptions()
	opts.ScratchDir = scratch
	want := prepareRequired(t, prepareStore(t), changes, opts)
	s := prepareStore(t)
	got, err := PrepareSpooled(ctx, s, spool, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Pointer, want.Pointer) || !bytes.Equal(got.Head, want.Head) || !reflect.DeepEqual(got.Public, want.Public) || !reflect.DeepEqual(got.Private, want.Private) || !reflect.DeepEqual(got.Released, want.Released) || !reflect.DeepEqual(got.Counters, want.Counters) {
		t.Fatal("spooled preparation differs from ordinary preparation")
	}
	requirePreparedRoots(t, s, got, docs)
	if _, err := EncodePlan(got); err == nil {
		t.Fatal("spool plan encoded without durable handoff")
	}
	if _, err := got.Reader()(ctx, got.ManifestObject.Descriptor); err != nil {
		t.Fatal(err)
	}
	dryOpts := opts
	dryOpts.DryRun = true
	dryOpts.ScratchDir = t.TempDir()
	dryStore := prepareStore(t)
	dry, err := PrepareSpooled(ctx, dryStore, spool, dryOpts)
	if err != nil || !dry.DryRun || !reflect.DeepEqual(dry.Pointer, got.Pointer) {
		t.Fatalf("dry plan differs: %v", err)
	}
	if _, err := EncodePlan(dry); err == nil {
		t.Fatal("encoded dry spooled plan")
	}
	if root, err := dryStore.Root(ctx); err != nil || root != nil {
		t.Fatalf("dry source root changed: %v %v", root, err)
	}
}

func TestPrepareSpooledFailure(t *testing.T) {
	ctx := context.Background()
	changes, _ := spooledFixture(t, 4)
	scratch := t.TempDir()
	spool, err := NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	for _, c := range changes.Changes {
		if err := spool.Append(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	opts := prepareOptions()
	opts.ScratchDir = scratch
	s := prepareStore(t)
	prior := prepareRequired(t, s, changes, opts)
	before := fileSnapshot(t, s.Dir())
	cancelled, cancel := context.WithCancel(ctx)
	cancelled = index.ObservePostings(cancelled, func(string, string, uint32) { cancel() })
	if p, err := PrepareSpooled(cancelled, s, spool, opts); p != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v %v", p, err)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("cancelled preparation changed candidate")
	}
	commitPrepared(t, s, prior)
	before = fileSnapshot(t, s.Dir())
	if p, err := PrepareSpooled(ctx, s, spool, opts); p != nil || err == nil {
		t.Fatalf("accepted published parent: %v %v", p, err)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("published parent rejection changed store")
	}
}
