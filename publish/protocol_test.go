package publish

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

var protocolFault = errors.New("injected protocol fault")

type protocolHost struct {
	Host
	events []string
	put    func(string) error
	read   func(string) error
	alter  func(string, []byte) []byte
	swap   func(context.Context, string, []byte) error
	head   func() error
}

func (h *protocolHost) Put(ctx context.Context, n string, b []byte) error {
	h.events = append(h.events, "put:"+n)
	if h.put != nil {
		if e := h.put(n); e != nil {
			return e
		}
	}
	return h.Host.Put(ctx, n, b)
}
func (h *protocolHost) Read(ctx context.Context, n string, l uint32) ([]byte, error) {
	h.events = append(h.events, "read:"+n)
	if h.read != nil {
		if e := h.read(n); e != nil {
			return nil, e
		}
	}
	b, e := h.Host.Read(ctx, n, l)
	if e == nil && h.alter != nil {
		b = h.alter(n, b)
	}
	return b, e
}
func (h *protocolHost) SwapHead(ctx context.Context, tag string, b []byte) error {
	h.events = append(h.events, "swap")
	if h.swap != nil {
		return h.swap(ctx, tag, b)
	}
	return h.Host.SwapHead(ctx, tag, b)
}
func (h *protocolHost) Head(ctx context.Context) (HeadState, error) {
	h.events = append(h.events, "head")
	if h.head != nil {
		if e := h.head(); e != nil {
			return HeadState{}, e
		}
	}
	return h.Host.Head(ctx)
}
func protocolOptions(t testing.TB, p *build.Plan) Options {
	t.Helper()
	return Options{Now: func() time.Time { return time.Date(2026, 11, 2, 18, 0, 0, 0, time.UTC) }, Verify: func(ctx context.Context, v Candidate) error {
		if v.Manifest.Lineage != p.Manifest.Lineage || v.Manifest.Revision != p.Manifest.Revision || v.Head.Manifest.Digest != p.Pointer.Manifest.Digest {
			return fmt.Errorf("verification opened the wrong generation")
		}
		for _, o := range p.Public {
			b, e := v.Fetch(ctx, o.Descriptor)
			if e != nil {
				return e
			}
			if !bytes.Equal(b, o.Stored) {
				return fmt.Errorf("hosted object differs")
			}
		}
		return nil
	}}
}
func phase(t testing.TB, s *state.Store, want state.Phase) {
	t.Helper()
	j, e := s.Journal(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if want == "" {
		if j != nil {
			t.Fatalf("unexpected journal %s", j.Phase)
		}
		return
	}
	if j == nil || j.Phase != want {
		t.Fatalf("journal=%+v want %s", j, want)
	}
}
func protocolFixture(t testing.TB) (*state.Store, *build.Plan, *protocolHost, Options) {
	s, p, _, _ := preparedEnvelope(t)
	h := &protocolHost{Host: openHost(t, s.OutputDir(), LocalHostOptions{})}
	o := protocolOptions(t, p)
	o.Verify = VerifyCandidate
	return s, p, h, o
}
func protocolSuccess(t *testing.T) {
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	r, e := Publish(ctx, s, h, p, o)
	if e != nil || r == nil || !r.Verified || r.DryRun {
		t.Fatal("publication", r, e)
	}
	phase(t, s, state.PhaseVerified)
	if root, e := s.Root(ctx); e != nil || root != nil {
		t.Fatal("publication promoted private root", e)
	}
	manifestAt, swapAt := -1, -1
	for i, event := range h.events {
		if strings.HasPrefix(event, "put:manifests/") {
			manifestAt = i
		}
		if event == "swap" {
			swapAt = i
		}
		if strings.HasPrefix(event, "put:") && manifestAt >= 0 && i > manifestAt {
			t.Fatal("dependency uploaded after manifest")
		}
	}
	if manifestAt < 0 || swapAt <= manifestAt {
		t.Fatal("head was not last", h.events)
	}
	if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		t.Fatal(e)
	}
	root, e := s.Root(ctx)
	if e != nil || root == nil || root.Pointer.Manifest != p.Pointer.Manifest {
		t.Fatal("commit", e)
	}
	phase(t, s, "")
}
func protocolUploadRetry(t *testing.T) {
	for _, mode := range []string{"put", "read", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			if mode == "put" {
				h.put = func(string) error { return protocolFault }
			} else if mode == "read" {
				h.read = func(string) error { return protocolFault }
			} else {
				h.alter = func(_ string, b []byte) []byte { b = bytes.Clone(b); b[0] ^= 1; return b }
			}
			if _, e := Publish(ctx, s, h, p, o); state.CodeOf(e) != "upload" {
				t.Fatal("upload failure classification", e)
			}
			phase(t, s, state.PhasePrepared)
			if head, e := h.Host.Head(ctx); e != nil || head.Bytes != nil {
				t.Fatal("failed upload changed head", e)
			}
			h.put = nil
			h.read = nil
			h.alter = nil
			r, e := Publish(ctx, s, h, p, o)
			if e != nil || r == nil {
				t.Fatal("retry", e)
			}
		})
	}
}
func protocolRecovery(t *testing.T) {
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	o.Smoke = func(context.Context, Candidate) error { return protocolFault }
	if _, e := Publish(ctx, s, h, p, o); !errors.Is(e, protocolFault) {
		t.Fatal("smoke failure", e)
	}
	phase(t, s, state.PhaseVisible)
	if _, e := Publish(ctx, s, h, p, protocolOptions(t, p)); state.CodeOf(e) != state.CodeBlocked {
		t.Fatal("visible publication not blocked", e)
	}
	reopened, e := state.Open(s.Dir(), s.OutputDir())
	if e != nil {
		t.Fatal(e)
	}
	r, e := Recover(ctx, reopened, h, protocolOptions(t, p))
	if e != nil || r == nil {
		t.Fatal("recover", e)
	}
	phase(t, s, state.PhaseVerified)
	if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		t.Fatal(e)
	}
}
func protocolUncertain(t *testing.T) {
	for _, mode := range []string{"applied", "parent", "foreign", "readback", "precondition"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, h, o := protocolFixture(t)
			attempts := 0
			h.swap = func(ctx context.Context, tag string, raw []byte) error {
				attempts++
				switch mode {
				case "applied":
					if e := h.Host.SwapHead(ctx, tag, raw); e != nil {
						return e
					}
				case "foreign":
					if e := h.Host.SwapHead(ctx, tag, hostHead(t, "foreign")); e != nil {
						return e
					}
				case "readback":
					h.head = func() error { return protocolFault }
				case "precondition":
					return ErrPrecondition
				}
				return ErrUncertain
			}
			r, e := Publish(ctx, s, h, p, o)
			switch mode {
			case "applied":
				if e != nil || r == nil || attempts != 1 {
					t.Fatal(r, e, attempts)
				}
				phase(t, s, state.PhaseVerified)
			case "parent":
				if !errors.Is(e, ErrUncertain) || r != nil || attempts != 3 {
					t.Fatal(r, e, attempts)
				}
				phase(t, s, state.PhaseSwapPending)
			case "foreign", "precondition":
				if state.CodeOf(e) != state.CodeConflict || r != nil {
					t.Fatal(r, e)
				}
				phase(t, s, state.PhaseConflict)
			case "readback":
				if !errors.Is(e, protocolFault) {
					t.Fatal(e)
				}
				phase(t, s, state.PhaseSwapPending)
			}
		})
	}
}
func protocolRollback(t *testing.T) {
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	o.Smoke = func(context.Context, Candidate) error { return protocolFault }
	if _, e := Publish(ctx, s, h, p, o); !errors.Is(e, protocolFault) {
		t.Fatal(e)
	}
	if e := Rollback(ctx, s, h); e != nil {
		t.Fatal(e)
	}
	phase(t, s, "")
	head, e := h.Head(ctx)
	if e != nil || head.Bytes != nil {
		t.Fatal("first rollback left head", e)
	}
	if root, e := s.Root(ctx); e != nil || root != nil {
		t.Fatal("rollback promoted", e)
	}
	// Publish a real parent, then roll back the following candidate.
	r, e := Publish(ctx, s, h, p, protocolOptions(t, p))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		t.Fatal(e)
	}
	parentHead := bytes.Clone(p.Head)
	_, _, doc, opts := preparedEnvelope(t)
	doc.Title = "Replacement"
	next, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	nextOptions := protocolOptions(t, next)
	nextOptions.Smoke = o.Smoke
	if _, e = Publish(ctx, s, h, next, nextOptions); !errors.Is(e, protocolFault) {
		t.Fatal(e)
	}
	if e = Rollback(ctx, s, h); e != nil {
		t.Fatal(e)
	}
	head, e = h.Head(ctx)
	if e != nil || !bytes.Equal(head.Bytes, parentHead) {
		t.Fatal("wrong rollback parent", e)
	}
	root, e := s.Root(ctx)
	if e != nil || root.Pointer.Manifest != p.Pointer.Manifest {
		t.Fatal("private parent changed", e)
	}
}
func TestPublicationProtocol(t *testing.T) {
	t.Run("success", protocolSuccess)
	t.Run("upload-retry", protocolUploadRetry)
	t.Run("recovery", protocolRecovery)
	t.Run("uncertainty", protocolUncertain)
	t.Run("rollback", protocolRollback)
}
func TestPublicationRejectsMissingVerifierAndDryRun(t *testing.T) {
	ctx := context.Background()
	s, p, h, o := protocolFixture(t)
	if _, e := Publish(ctx, s, h, p, Options{}); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal(e)
	}
	p.DryRun = true
	if _, e := Publish(ctx, s, h, p, o); state.CodeOf(e) != state.CodeInvalidPlan {
		t.Fatal(e)
	}
	phase(t, s, "")
	if len(h.events) != 0 {
		t.Fatal("rejected input touched host")
	}
}
func TestPublicationScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	tests := map[string]func(*testing.T){"A-SC074-P001": protocolSuccess, "A-SC074-P002": protocolUploadRetry, "A-SC074-P003": protocolRecovery, "A-SC074-P004": protocolUncertain, "A-SC074-P005": protocolRollback, "A-SC074-P006": TestPublicationRollbackRevokesVerifiedReceipt, "A-SC074-P007": TestPublicationAbruptFailureMatrix, "A-SC074-P008": TestPublicationRequiresDurableCandidateObjects}
	suite := godog.TestSuite{Name: "publication-protocol", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a prepared publication candidate$`, func() error { return nil })
		sc.Step(`^(?:publication uploads, verifies and switches the head|a public upload fails and the same plan is retried|its smoke check fails after the head switch|guarded head switches have uncertain outcomes|the visible candidate is rolled back|rollback loses the head-switch response|publication exits at each observed durability boundary|a stored public or private addition is lost)$`, func() error { return nil })
		sc.Step(`^assertion (A-SC074-P00[1-8]) (?:.*)$`, func(id string) error {
			if !t.Run(id, tests[id]) {
				return errors.New("protocol assertion failed")
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"specs/protocol.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("publication scenarios failed")
	}
}

// Keep the fixture's host paths explicitly separate from the private store.
func TestPublicationAbsentRecovery(t *testing.T) {
	base := t.TempDir()
	s, e := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if e != nil {
		t.Fatal(e)
	}
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	if _, e = Recover(context.Background(), s, h, Options{Verify: func(context.Context, Candidate) error { return nil }}); state.CodeOf(e) != "nothing_to_recover" {
		t.Fatal(e)
	}
}
