package publish

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestPublicationVerificationFailures(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"native", "manifest", "foreign-before", "foreign-after", "head-read"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			calls := 0
			original := o.Verify
			o.Verify = func(ctx context.Context, v Candidate) error {
				calls++
				if mode == "native" {
					return protocolFault
				}
				if mode == "foreign-after" {
					head, e := h.Host.Head(ctx)
					if e != nil {
						return e
					}
					return h.Host.SwapHead(ctx, head.ETag, hostHead(t, "foreign-after"))
				}
				if mode == "head-read" {
					h.head = func() error { return protocolFault }
				}
				return original(ctx, v)
			}
			if mode == "manifest" {
				h.alter = func(n string, b []byte) []byte {
					if n == p.Pointer.Manifest.Path() {
						b = bytes.Clone(b)
						b[0] ^= 1
					}
					return b
				}
			}
			if mode == "foreign-before" {
				h.swap = func(ctx context.Context, tag string, _ []byte) error {
					return h.Host.SwapHead(ctx, tag, hostHead(t, "foreign-before"))
				}
			}
			if _, e := Publish(ctx, s, h, p, o); e == nil {
				t.Fatal("verification failure accepted")
			}
			switch mode {
			case "manifest":
				phase(t, s, state.PhasePrepared)
				if calls != 0 {
					t.Fatal("verifier ran after failed upload")
				}
			case "foreign-before", "foreign-after":
				phase(t, s, state.PhaseConflict)
			default:
				phase(t, s, state.PhaseVisible)
			}
		})
	}
}
func TestPublicationRecoveryReconcilesParentAndForeign(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"parent", "foreign", "uncertain-applied"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			h.swap = func(ctx context.Context, tag string, raw []byte) error {
				if mode != "parent" {
					next := raw
					if mode == "foreign" {
						next = hostHead(t, "foreign")
					}
					if e := h.Host.SwapHead(ctx, tag, next); e != nil {
						return e
					}
				}
				h.head = func() error { return protocolFault }
				return ErrUncertain
			}
			if _, e := Publish(ctx, s, h, p, o); !errors.Is(e, protocolFault) {
				t.Fatal(e)
			}
			phase(t, s, state.PhaseSwapPending)
			h.head = nil
			h.swap = nil
			r, e := Recover(ctx, s, h, o)
			switch mode {
			case "parent":
				if state.CodeOf(e) != "nothing_to_recover" || r != nil {
					t.Fatal(r, e)
				}
				phase(t, s, "")
			case "foreign":
				if state.CodeOf(e) != state.CodeConflict {
					t.Fatal(e)
				}
				phase(t, s, state.PhaseConflict)
			default:
				if e != nil || r == nil {
					t.Fatal(r, e)
				}
				phase(t, s, state.PhaseVerified)
			}
		})
	}
}
func TestPublicationRollbackRevokesVerifiedReceipt(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	receipt, e := Publish(ctx, s, h, p, o)
	if e != nil {
		t.Fatal(e)
	}
	h.swap = func(ctx context.Context, tag string, raw []byte) error {
		if e := h.Host.SwapHead(ctx, tag, raw); e != nil {
			return e
		}
		h.head = func() error { return protocolFault }
		return ErrUncertain
	}
	if e = Rollback(ctx, s, h); !errors.Is(e, protocolFault) {
		t.Fatal(e)
	}
	phase(t, s, state.PhaseSwapPending)
	e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) })
	if state.CodeOf(e) != state.CodeInvalidReceipt {
		t.Fatal("rollback left a committable receipt", e)
	}
	h.head = nil
	if e = Rollback(ctx, s, h); e != nil {
		t.Fatal(e)
	}
	phase(t, s, "")
}
func TestPublicationRollbackForeignAndUncertain(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"foreign", "precondition", "applied", "parent-stays"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			if _, e := Publish(ctx, s, h, p, o); e != nil {
				t.Fatal(e)
			}
			before, _ := h.Head(ctx)
			attempts := 0
			h.swap = func(ctx context.Context, tag string, raw []byte) error {
				attempts++
				switch mode {
				case "foreign":
					if e := h.Host.SwapHead(ctx, tag, hostHead(t, "foreign")); e != nil {
						return e
					}
				case "precondition":
					return ErrPrecondition
				case "applied":
					if e := h.Host.SwapHead(ctx, tag, raw); e != nil {
						return e
					}
				}
				return ErrUncertain
			}
			e := Rollback(ctx, s, h)
			switch mode {
			case "applied":
				if e != nil {
					t.Fatal(e)
				}
				phase(t, s, "")
			case "parent-stays":
				if !errors.Is(e, ErrUncertain) || attempts != 3 {
					t.Fatal(e, attempts)
				}
				phase(t, s, state.PhaseSwapPending)
			default:
				if state.CodeOf(e) != state.CodeConflict {
					t.Fatal(e)
				}
				phase(t, s, state.PhaseConflict)
			}
			if mode == "precondition" {
				after, _ := h.Head(ctx)
				if !bytes.Equal(before.Bytes, after.Bytes) {
					t.Fatal("failed condition overwrote head")
				}
			}
		})
	}
}
func TestPublicationNoOpAndStoredCandidateBinding(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	receipt, e := Publish(ctx, s, h, p, o)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); e != nil {
		t.Fatal(e)
	}
	noop, e := build.Prepare(ctx, s, build.ChangeSet{}, build.Options{})
	if e != nil || !noop.Unchanged {
		t.Fatal(e)
	}
	before := objectFiles(t, s)
	h.events = nil
	if r, e := Publish(ctx, s, h, noop, o); e != nil || r != nil {
		t.Fatal(r, e)
	}
	if len(h.events) != 0 {
		t.Fatal("no-op touched host", h.events)
	}
	after := objectFiles(t, s)
	if !sameJSON(before, after) {
		t.Fatal("no-op wrote state")
	}
	// A valid plan is insufficient if its stored candidate was lost.
	s2, p2, h2, o2 := protocolFixture(t)
	if e = os.Remove(s2.Dir() + "/candidate.json"); e != nil {
		t.Fatal(e)
	}
	if _, e = Publish(ctx, s2, h2, p2, o2); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal("missing candidate accepted", e)
	}
	if len(h2.events) != 0 {
		t.Fatal("missing candidate touched host")
	}
}
func TestPublicationRepeatedVerifiedRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	first, e := Publish(ctx, s, h, p, o)
	if e != nil {
		t.Fatal(e)
	}
	second, e := Recover(ctx, s, h, o)
	if e != nil || second == nil || *first != *second {
		t.Fatal(first, second, e)
	}
	if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*second) }); e != nil {
		t.Fatal(e)
	}
}
func TestPublicationDurableFailureMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	var events []state.Event
	s, p, h, o := protocolFixture(t)
	tracked, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error { events = append(events, event); return nil }))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Publish(ctx, tracked, h, p, o); e != nil {
		t.Fatal(e)
	}
	if len(events) < 20 {
		t.Fatal("durability events missing", len(events))
	}
	for n, event := range events {
		t.Run(string(event.Operation)+"/"+event.Path+"/"+strconv.Itoa(n), func(t *testing.T) {
			s, p, h, o := protocolFixture(t)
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
			if _, e = Publish(ctx, failing, h, p, o); !errors.Is(e, protocolFault) {
				t.Fatal("fault not reached", n, event, e)
			}
			root, e := s.Root(ctx)
			if e != nil || root != nil {
				t.Fatal("publication changed root", e)
			}
			head, e := h.Head(ctx)
			if e != nil {
				t.Fatal(e)
			}
			r, e := Recover(ctx, s, h, o)
			if head.Bytes == nil {
				if state.CodeOf(e) != "nothing_to_recover" {
					t.Fatal("parent reconciliation", e)
				}
				phase(t, s, "")
				return
			}
			if !bytes.Equal(head.Bytes, p.Head) || e != nil || r == nil {
				t.Fatal("candidate reconciliation", e)
			}
			if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
				t.Fatal(e)
			}
			root, e = s.Root(ctx)
			if e != nil || root == nil || root.Pointer.Manifest != p.Pointer.Manifest {
				t.Fatal("mixed recovered root", e)
			}
		})
	}
	t.Logf("checked %d actual publication durability events", len(events))
}

func TestPublicationMissingPublishedHeadIsConflict(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	receipt, err := Publish(ctx, s, h, p, o)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
		t.Fatal(err)
	}
	doc := p.Changes.Changes[0].Upsert
	changed := *doc
	changed.Title = "next"
	next, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &changed}}}, build.Options{})
	if err != nil {
		t.Fatal(err)
	}
	current, err := h.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Host.SwapHead(ctx, current.ETag, nil); err != nil {
		t.Fatal(err)
	}
	before := objectFiles(t, s)
	h.events = nil
	if _, err = Publish(ctx, s, h, next, protocolOptions(t, next)); state.CodeOf(err) != state.CodeConflict {
		t.Fatal("missing published head classification", err)
	}
	if !sameJSON(before, objectFiles(t, s)) {
		t.Fatal("preflight conflict wrote private state")
	}
	for _, event := range h.events {
		if strings.HasPrefix(event, "put:") || event == "swap" {
			t.Fatal("preflight conflict wrote host")
		}
	}
}
func TestPublicationRollbackDurableFailureMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	var events []state.Event
	s, p, h, o := protocolFixture(t)
	if _, err := Publish(ctx, s, h, p, o); err != nil {
		t.Fatal(err)
	}
	tracked, err := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error { events = append(events, event); return nil }))
	if err != nil {
		t.Fatal(err)
	}
	if err = Rollback(ctx, tracked, h); err != nil {
		t.Fatal(err)
	}
	for n, event := range events {
		t.Run(event.Operation+"/"+event.Path+"/"+strconv.Itoa(n), func(t *testing.T) {
			s, p, h, o := protocolFixture(t)
			original, err := Publish(ctx, s, h, p, o)
			if err != nil {
				t.Fatal(err)
			}
			index := 0
			failing, err := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(state.Event) error {
				index++
				if index == n+1 {
					return protocolFault
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err = Rollback(ctx, failing, h); !errors.Is(err, protocolFault) {
				t.Fatal("fault not reached", err)
			}
			head, err := h.Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if head.Bytes == nil {
				if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*original) }); state.CodeOf(err) != state.CodeInvalidReceipt {
					t.Fatal("rolled-back receipt promoted", err)
				}
				if err = Rollback(ctx, s, h); err != nil && state.CodeOf(err) != "nothing_to_recover" {
					t.Fatal(err)
				}
			} else {
				if !bytes.Equal(head.Bytes, p.Head) {
					t.Fatal("foreign rollback head")
				}
				if _, err = Recover(ctx, s, h, o); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	t.Logf("checked %d actual rollback durability events", len(events))
}

func TestPublicationRequiresDurableCandidateObjects(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, private := range []bool{false, true} {
		t.Run(strconv.FormatBool(private), func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			objects := p.Public
			if private {
				objects = p.Private
			}
			if len(objects) == 0 {
				t.Fatal("missing candidate object fixture")
			}
			name := s.Dir() + "/objects/" + string(objects[0].Descriptor.Digest) + ".cbor.gz"
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			if _, err := Publish(ctx, s, h, p, o); state.CodeOf(err) != state.CodeCorruptState {
				t.Fatal("missing stored addition accepted", err)
			}
			if len(h.events) != 0 {
				t.Fatal("missing stored object touched host")
			}
			phase(t, s, "")
		})
	}
}

func TestPublicationRecoveryRequiresDurableCandidateObjects(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, private := range []bool{false, true} {
		t.Run(strconv.FormatBool(private), func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			o.Smoke = func(context.Context, Candidate) error { return protocolFault }
			if _, err := Publish(ctx, s, h, p, o); !errors.Is(err, protocolFault) {
				t.Fatal(err)
			}
			objects := p.Public
			if private {
				objects = p.Private
			}
			if err := os.Remove(s.Dir() + "/objects/" + string(objects[0].Descriptor.Digest) + ".cbor.gz"); err != nil {
				t.Fatal(err)
			}
			if _, err := Recover(ctx, s, h, protocolOptions(t, p)); err == nil {
				t.Fatal("lost stored addition recovered as verified")
			}
			phase(t, s, state.PhaseVisible)
			if err := Rollback(ctx, s, h); err != nil {
				t.Fatal("lost object prevented safe rollback", err)
			}
		})
	}
}

func TestPublicationPrivateDeltaSparseBound(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, _, doc, o := preparedEnvelope(t)
	docs := make([]build.Document, 512)
	changes := build.ChangeSet{Complete: true}
	for i := range docs {
		docs[i] = doc
		docs[i].SourceKey = fmt.Sprintf("key-%04d", i)
		docs[i].URL = fmt.Sprintf("/doc-%04d", i)
		changes.Changes = append(changes.Changes, build.Change{Upsert: &docs[i]})
	}
	parent := nextPrivate(t, s, changes, o)
	fixtureCommit(t, s, parent)
	o.Client = nil
	docs[256].Title = "changed"
	nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[256]}}}, o)
	reads, fragments := 0, 0
	observed := tree.Observe(ctx, tree.Observer{Read: func(_ format.Role, d format.Descriptor) {
		reads++
		if d.Kind == format.KindFragment {
			fragments++
		}
	}})
	if err := s.WithLock(observed, func(tx *state.Locked) error { return verifyPrivateDelta(observed, tx) }); err != nil {
		t.Fatal(err)
	}
	if reads == 0 || reads >= 100 || fragments != 0 {
		t.Fatal("unbounded persisted private verification", reads, fragments)
	}
	t.Logf("512-holder persisted private delta: %d fetches, %d fragments", reads, fragments)
}
