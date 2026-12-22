package publish

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

type gcHost struct {
	Host
	deleter     Deleter
	count, fail int
	after       bool
	onDelete    func(string)
}

func (h *gcHost) Delete(ctx context.Context, name string) error {
	if h.onDelete != nil {
		h.onDelete(name)
	}
	h.count++
	if h.count == h.fail && !h.after {
		return protocolFault
	}
	if e := h.deleter.Delete(ctx, name); e != nil {
		return e
	}
	if h.count == h.fail {
		return protocolFault
	}
	return nil
}
func TestGCDurableFailureMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, h, _, _, _, _ := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	events := []state.Event{}
	tracked, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error { events = append(events, event); return nil }))
	if e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, tracked, h, p); e != nil {
		t.Fatal(e)
	}
	if len(events) < 25 {
		t.Fatal("too few durability boundaries", len(events))
	}
	for n, event := range events {
		t.Run(fmt.Sprintf("%03d-%s-%s", n, event.Operation, event.Path), func(t *testing.T) {
			s, h, _, second, _, _ := gcFixture(t)
			p, e := PlanGC(ctx, s, gcOptions())
			if e != nil {
				t.Fatal(e)
			}
			index := 0
			failing, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(state.Event) error {
				index++
				if index == n+1 {
					return protocolFault
				}
				return nil
			}))
			if e != nil {
				t.Fatal(e)
			}
			if e = CollectGarbage(ctx, failing, h, p); !errors.Is(e, protocolFault) {
				t.Fatal("boundary not reached", e)
			}
			if e = CollectGarbage(ctx, s, h, gcClone(t, p)); e != nil {
				t.Fatal("same-plan retry", e)
			}
			root, e := s.Root(ctx)
			if e != nil || len(root.Pointer.Retained) != 1 || root.Pointer.Manifest != second.Pointer.Manifest {
				t.Fatal("mixed target", root, e)
			}
			for _, d := range gcPublicClosure(t, s, root.Pointer.Manifest) {
				if _, e = s.Fetch(ctx, d); e != nil {
					t.Fatal("live object deleted", e)
				}
			}
		})
	}
	t.Logf("checked %d actual GC durability boundaries", len(events))
}
func TestGCHostFailuresAndActiveBlocking(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	for _, after := range []bool{false, true} {
		t.Run(fmt.Sprint(after), func(t *testing.T) {
			s, h, _, _, doc, opts := gcFixture(t)
			p, e := PlanGC(ctx, s, gcOptions())
			if e != nil {
				t.Fatal(e)
			}
			root, _ := s.Root(ctx)
			host := &gcHost{Host: h, deleter: h, fail: 1, after: after}
			if e = CollectGarbage(ctx, s, host, p); !errors.Is(e, protocolFault) || state.CodeOf(e) != "delete" {
				t.Fatal(e)
			}
			current, _ := s.Root(ctx)
			if current.Digest != root.Digest {
				t.Fatal("failed deletion changed pointer")
			}
			doc.Title = "next"
			if _, e = build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts); state.CodeOf(e) != state.CodeBlocked {
				t.Fatal("active GC allowed Prepare", e)
			}
			dry := opts
			dry.DryRun = true
			dry.ScratchDir = t.TempDir() + "/scratch"
			if _, e = build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, dry); state.CodeOf(e) != state.CodeBlocked {
				t.Fatal("active GC allowed dry-run Prepare", e)
			}
			if e = CollectGarbage(ctx, s, h, p); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestGCHostWithoutDeleteAndCandidateConflict(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, h, _, _, doc, opts := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	before := objectFiles(t, s)
	if e = CollectGarbage(ctx, s, &protocolHost{Host: h}, p); state.CodeOf(e) != "delete" {
		t.Fatal("nondeleting host", e)
	}
	if !sameJSON(before, objectFiles(t, s)) {
		t.Fatal("capability check wrote state")
	}
	doc.Title = "new candidate"
	if _, e = build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts); e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, s, h, p); state.CodeOf(e) != state.CodeConflict {
		t.Fatal("new candidate did not invalidate plan", e)
	}
}

func TestGCOwnsValidatedWorklists(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, h, _, second, _, _ := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	host := &gcHost{Host: h, deleter: h, onDelete: func(string) { p.PrivatePaths[0] = "objects/" + string(second.Pointer.Manifest.Digest) + ".cbor.gz" }}
	if e = CollectGarbage(ctx, s, host, p); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Fetch(ctx, second.Pointer.Manifest); e != nil {
		t.Fatal("callback changed the validated deletion list", e)
	}
}
