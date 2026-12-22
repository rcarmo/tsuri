package build

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestPrepareSpooledInstallsDuringComposition(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	changes, docs := spooledFixture(t, 35)
	scratch := t.TempDir()
	spool, err := NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	for _, change := range changes.Changes {
		if err := spool.Append(ctx, change); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	installed := 0
	installedPaths := map[string]bool{}
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "out"), state.WithFaultHook(func(event state.Event) error {
		if event.Operation == "linked" && strings.HasPrefix(event.Path, "objects/") {
			installed++
			installedPaths[event.Path] = true
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	observed := false
	titleObserved := false
	ctx = index.ObservePostings(ctx, func(_ string, field string, _ uint32) {
		if !observed {
			observed = true
			if installed == 0 {
				t.Error("no fragments installed before field assembly")
			}
		}
		if field == "title" {
			titleObserved = true
		}
	})
	options := prepareOptions()
	options.ScratchDir = scratch
	plan, err := PrepareSpooled(ctx, store, spool, options)
	if err != nil || !observed || !titleObserved {
		t.Fatalf("initial composition: observed=%v titleObserved=%v error=%v", observed, titleObserved, err)
	}
	var publicFields int
	for _, object := range plan.Public {
		if object.Descriptor.Kind == format.KindFragment || object.Descriptor.Kind == format.KindTermLeaf || object.Descriptor.Kind == format.KindPostingChunk {
			if !installedPaths["objects/"+string(object.Descriptor.Digest)+".cbor.gz"] {
				t.Fatalf("object %s was not installed while composing", object.Descriptor.Digest)
			}
			publicFields++
		}
	}
	if publicFields <= len(docs) {
		t.Fatal("fixture did not emit field objects")
	}
	requirePreparedRoots(t, store, plan, docs)
}

func TestPrepareSpooledEarlyInstallFailureAndRetry(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"write", "cancel", "damage"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			changes, _ := spooledFixture(t, 35)
			scratch := t.TempDir()
			spool, err := NewChangeSpool(scratch, true)
			if err != nil {
				t.Fatal(err)
			}
			defer spool.Close()
			for _, change := range changes.Changes {
				if err := spool.Append(ctx, change); err != nil {
					t.Fatal(err)
				}
			}
			if err := spool.Seal(ctx); err != nil {
				t.Fatal(err)
			}
			base := t.TempDir()
			var enabled, triggered bool
			var installedPath string
			injected := errors.New("early object write failure")
			store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "out"), state.WithFaultHook(func(event state.Event) error {
				if enabled && event.Operation == "linked" && strings.HasPrefix(event.Path, "objects/") {
					if installedPath == "" {
						installedPath = filepath.Join(base, "state", event.Path)
					}
					if mode == "write" && !triggered {
						triggered = true
						return injected
					}
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			opts := prepareOptions()
			opts.ScratchDir = scratch
			previous, err := PrepareSpooled(ctx, store, spool, opts)
			if err != nil {
				t.Fatal(err)
			}
			before, err := state.EncodePointer(previous.Pointer)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "write" || mode == "damage" {
				for _, object := range previous.Public {
					if object.Descriptor.Kind == format.KindFragment {
						installedPath = filepath.Join(base, "state", "objects", string(object.Descriptor.Digest)+".cbor.gz")
						break
					}
				}
				if installedPath == "" || os.Remove(installedPath) != nil {
					t.Fatal("could not select an installed fragment")
				}
				installedPath = ""
			}
			enabled = true
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			var damageErr error
			ctx = index.ObservePostings(ctx, func(string, string, uint32) {
				if triggered {
					return
				}
				if mode == "cancel" {
					triggered = true
					cancel()
				} else if mode == "damage" && installedPath != "" {
					triggered = true
					damageErr = os.Remove(installedPath)
				}
			})
			plan, err := PrepareSpooled(ctx, store, spool, opts)
			enabled = false
			if damageErr != nil || !triggered || plan != nil || err == nil {
				t.Fatalf("early failure accepted: triggered=%v damage=%v plan=%v error=%v", triggered, damageErr, plan != nil, err)
			}
			if mode == "write" && !errors.Is(err, injected) || mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected %s error: %v", mode, err)
			}
			candidate, err := store.Candidate(context.Background())
			if err != nil || candidate == nil {
				t.Fatalf("candidate missing after failure: %v", err)
			}
			after, err := state.EncodePointer(candidate.Pointer)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("early failure changed candidate")
			}
			if _, err := PrepareSpooled(context.Background(), store, spool, opts); err != nil {
				t.Fatalf("retry after %s: %v", mode, err)
			}
		})
	}
}

func TestPrepareSpooledInitial(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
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
	if testing.Short() {
		t.Skip("full suite")
	}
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
