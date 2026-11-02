package build

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func TestPrepareMaximumRevisionNoop(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	parent, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	m := p.Manifest
	m.Revision = math.MaxUint64
	raw, d, e := format.Encode(m)
	if e != nil {
		t.Fatal(e)
	}
	head, e := headBytes(d, nil)
	if e != nil {
		t.Fatal(e)
	}
	pointer := parent.Pointer
	pointer.Revision = math.MaxUint64
	pointer.Manifest = d
	pointer.HeadTag = hashBytes(head)
	pointer.Retained[0].Revision = math.MaxUint64
	pointer.Retained[0].Manifest = d
	// Rebuild the fixture ledger for exactly this published generation.
	membership := allGenerationObjects(t, s.Fetch, parent.Pointer)
	delete(membership, parent.Pointer.Manifest.Digest)
	membership[d.Digest] = d
	ic := privateCollection(format.RoleIntervals)
	items := []tree.Item{}
	for _, descriptor := range membership {
		if descriptor.Kind == format.KindIntervalLeaf {
			continue
		}
		if descriptor.Kind == format.KindNode {
			b, e := s.Fetch(ctx, descriptor)
			if e != nil {
				t.Fatal(e)
			}
			r, e := format.DecodeRecord(b, descriptor, format.Context{Private: true})
			if e != nil {
				t.Fatal(e)
			}
			if r.(*format.Node).Role == format.RoleIntervals {
				continue
			}
		}
		item, e := ic.Item(format.IntervalRow{Digest: descriptor.Digest, Intervals: []format.Interval{{Added: math.MaxUint64}}})
		if e != nil {
			t.Fatal(e)
		}
		items = append(items, item)
	}
	sortItems(items)
	ledger, e := tree.Build(ctx, ic, items)
	if e != nil {
		t.Fatal(e)
	}
	pointer.Intervals = state.Root(ledger.Root)
	e = s.WithLock(ctx, func(tx *state.Locked) error {
		if e := tx.PutObject(raw, d); e != nil {
			return e
		}
		for _, o := range ledger.Objects {
			if e := tx.PutObject(o.Stored, o.Descriptor); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	encoded, e := state.EncodePointer(pointer)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.Dir(), "root.json"), encoded, 0600); e != nil {
		t.Fatal(e)
	}
	before := fileSnapshot(t, s.Dir())
	p = prepareRequired(t, s, upserts(a), prepareOptions())
	if !p.Unchanged || !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("exhausted no-op changed state")
	}
	a.Title = "different"
	if _, e = Prepare(ctx, s, upserts(a), prepareOptions()); state.CodeOf(e) != state.CodeRevisionExhausted {
		t.Fatal("effective change did not exhaust", e)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("exhausted change wrote data")
	}
}
func TestPrepareBlockedJournalAndCorruptHead(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	a.Title = "candidate"
	p = prepareRequired(t, s, upserts(a), prepareOptions())
	e := s.WithLock(ctx, func(tx *state.Locked) error {
		candidate, e := tx.Candidate()
		if e != nil {
			return e
		}
		j, e := state.NewJournal(p.Parent, *candidate, "fixture-parent")
		if e != nil {
			return e
		}
		j.Phase = state.PhaseSwapPending
		return tx.WriteJournal(j)
	})
	if e != nil {
		t.Fatal(e)
	}
	before := fileSnapshot(t, s.Dir())
	if _, e = Prepare(ctx, s, upserts(a), prepareOptions()); state.CodeOf(e) != state.CodeBlocked {
		t.Fatal("pending switch accepted", e)
	}
	o := prepareOptions()
	o.DryRun = true
	o.ScratchDir = filepath.Join(t.TempDir(), "scratch")
	if _, e = Prepare(ctx, s, upserts(a), o); state.CodeOf(e) != state.CodeBlocked {
		t.Fatal("dry run settled pending switch", e)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("blocked prepare changed files")
	}
	// A separate source has no journal to obscure the corrupt-head diagnosis.
	s = prepareStore(t)
	p = prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	parent, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	parent.Pointer.HeadTag = format.Digest(strings.Repeat("f", 64))
	encoded, e := state.EncodePointer(parent.Pointer)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.Dir(), "root.json"), encoded, 0600); e != nil {
		t.Fatal(e)
	}
	before = fileSnapshot(t, s.Dir())
	if _, e = Prepare(ctx, s, upserts(a), prepareOptions()); state.CodeOf(e) != state.CodeCorruptState {
		t.Fatal("corrupt parent head accepted", e)
	}
	if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
		t.Fatal("corrupt parent changed files")
	}
}
func TestPrepareDryRunReadOnlyHooksAndSymlinks(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	spy, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(state.Event) error { return errors.New("source mutation attempted") }))
	if e != nil {
		t.Fatal(e)
	}
	o := prepareOptions()
	o.DryRun = true
	o.ScratchDir = filepath.Join(t.TempDir(), "scratch")
	a.Title = "dry"
	p = prepareRequired(t, spy, upserts(a), o)
	requireExactPlanDelta(t, p)
	alias := filepath.Join(t.TempDir(), "alias")
	if e = os.Symlink(s.Dir(), alias); e != nil {
		t.Fatal(e)
	}
	o.ScratchDir = filepath.Join(alias, "scratch")
	if _, e = Prepare(ctx, spy, upserts(a), o); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal("symlink overlap accepted", e)
	}
	parent, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	changed := parent.Pointer
	changed.HeadTag = format.Digest(strings.Repeat("e", 64))
	encoded, e := state.EncodePointer(changed)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.Dir(), "root.json"), encoded, 0600); e != nil {
		t.Fatal(e)
	}
	if e = sameSource(ctx, s, parent); state.CodeOf(e) != state.CodeConflict {
		t.Fatal("stale read-only source snapshot accepted", e)
	}
}
func sortItems(items []tree.Item) {
	slices.SortFunc(items, func(a, b tree.Item) int { return format.Compare(a.Key(), b.Key()) })
}

func TestPrepareMalformedIdentitiesDoNotCreateSource(t *testing.T) {
	for _, kind := range []string{"source", "url", "removal"} {
		t.Run(kind, func(t *testing.T) {
			s := prepareStore(t)
			doc := document(t, "a")
			c := upserts(doc)
			switch kind {
			case "source":
				c.Changes[0].Upsert.SourceKey = "a\x00"
			case "url":
				c.Changes[0].Upsert.URL = "/a\x00"
			case "removal":
				c = ChangeSet{Changes: []Change{{Remove: "a\x00"}}}
			}
			if _, e := Prepare(context.Background(), s, c, prepareOptions()); state.CodeOf(e) != state.CodeInvalidPlan {
				t.Fatal("malformed identity accepted", e)
			}
			if _, e := os.Stat(s.Dir()); !os.IsNotExist(e) {
				t.Fatal("malformed identity created source")
			}
		})
	}
}

func TestPrepareReturnedFaultMatrix(t *testing.T) {
	ctx := context.Background()
	events := 0
	run := func(t *testing.T, failAt int) {
		t.Helper()
		base := t.TempDir()
		armed := false
		calls := 0
		sentinel := errors.New("Prepare durable boundary")
		s, e := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"), state.WithFaultHook(func(state.Event) error {
			if armed {
				calls++
				if calls == failAt {
					return sentinel
				}
			}
			return nil
		}))
		if e != nil {
			t.Fatal(e)
		}
		a := document(t, "a")
		p := prepareRequired(t, s, upserts(a), prepareOptions())
		commitPrepared(t, s, p)
		parent, e := s.Root(ctx)
		if e != nil {
			t.Fatal(e)
		}
		a.Title = "changed"
		armed = true
		p, e = Prepare(ctx, s, upserts(a), prepareOptions())
		armed = false
		if failAt == 0 {
			if e != nil {
				t.Fatal(e)
			}
			events = calls
			return
		}
		if !errors.Is(e, sentinel) {
			t.Fatalf("fault %d/%d not returned: %v", failAt, calls, e)
		}
		root, e := s.Root(ctx)
		if e != nil || root.Digest != parent.Digest {
			t.Fatal("failed preparation changed published pointer", e)
		}
		p = prepareRequired(t, s, upserts(a), prepareOptions())
		requirePreparedRoots(t, s, p, []Document{a})
		requireExactPlanDelta(t, p)
	}
	run(t, 0)
	if events == 0 {
		t.Fatal("no durable events observed")
	}
	for i := 1; i <= events; i++ {
		t.Run(fmt.Sprintf("boundary-%03d", i), func(t *testing.T) { run(t, i) })
	}
	t.Logf("returned errors verified at %d Prepare durability boundaries", events)
}

func TestPrepareDryStaleSnapshotReadFailure(t *testing.T) {
	ctx := context.Background()
	s := prepareStore(t)
	a := document(t, "a")
	p := prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	old, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	a.Title = "next"
	p = prepareRequired(t, s, upserts(a), prepareOptions())
	commitPrepared(t, s, p)
	now, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	now.Pointer.Retained = now.Pointer.Retained[len(now.Pointer.Retained)-1:]
	encoded, e := state.EncodePointer(now.Pointer)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.Dir(), "root.json"), encoded, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(s.Dir(), "objects", string(old.Pointer.Manifest.Digest)+".cbor.gz")); e != nil {
		t.Fatal(e)
	}
	o := prepareOptions()
	o.DryRun = true
	if _, e = readOnlyPlan(ctx, s, old, upserts(a), o); state.CodeOf(e) != state.CodeConflict {
		t.Fatal("concurrent pointer change diagnosed as source corruption", e)
	}
}
