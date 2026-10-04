package publish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// flakyHost can apply a head swap but report an error (swapLost), or fail
// a swap without applying it (swapFails). Either arms readFails failures
// of the following head reads.
type flakyHost struct {
	*LocalHost
	swapLost, swapFails bool
	readFails, armed    int
}

func (h *flakyHost) SwapHead(ctx context.Context, ifTag string, body []byte) error {
	if h.swapFails {
		h.swapFails, h.armed = false, h.readFails
		return errors.New("connection reset")
	}
	if err := h.LocalHost.SwapHead(ctx, ifTag, body); err != nil {
		return err
	}
	if h.swapLost {
		h.swapLost, h.armed = false, h.readFails
		return errors.New("response lost")
	}
	return nil
}

func (h *flakyHost) ReadHead(ctx context.Context) ([]byte, string, error) {
	if h.armed > 0 {
		h.armed--
		return nil, "", errors.New("read failed")
	}
	return h.LocalHost.ReadHead(ctx)
}

func publishCommitted(t *testing.T, store state.DirStore, host Host, st *state.State, key, text string) *state.State {
	t.Helper()
	p, sink := plan(t, st, key, text)
	r, _, err := Publish(context.Background(), store, host, p, sink, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(r); err != nil {
		t.Fatal(err)
	}
	return p.Candidate
}

func journalPhase(t *testing.T, store state.DirStore) string {
	t.Helper()
	j, err := store.Journal()
	if err != nil {
		t.Fatal(err)
	}
	if j == nil {
		return ""
	}
	return j.Phase
}

func TestUncertainSwapKeepsRecoveryIdentity(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	st := publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron")
	p2, sink2 := plan(t, st, "b", "egret")
	host := &flakyHost{LocalHost: local, swapLost: true, readFails: 1}
	if _, _, err := Publish(ctx, store, host, p2, sink2, Options{}); CodeOf(err) != CodeUpload {
		t.Fatalf("uncertain swap: %v", err)
	}
	if ph := journalPhase(t, store); ph != state.PhaseSwapPending {
		t.Fatalf("journal phase %q after an uncertain swap", ph)
	}
	// A different publication must not overwrite the candidate or journal.
	p3, sink3 := plan(t, st, "c", "gull")
	if _, _, err := Publish(ctx, store, local, p3, sink3, Options{}); CodeOf(err) != CodeBlocked {
		t.Fatalf("publication over a pending swap: %v", err)
	}
	if c, err := store.Candidate(); err != nil || c.Manifest != p2.Manifest {
		t.Fatalf("candidate overwritten: %v", err)
	}
	r, _, err := Recover(ctx, store, local, Options{})
	if err != nil || r.Candidate != p2.Manifest {
		t.Fatalf("recover: %v", err)
	}
	if err := store.Commit(r); err != nil {
		t.Fatal(err)
	}
}

func TestUncertainSwapNotAppliedClears(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	st := publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron")
	p2, sink2 := plan(t, st, "b", "egret")
	// The swap fails before it is applied and the read-back fails.
	host := &flakyHost{LocalHost: local, swapFails: true, readFails: 1}
	if _, _, err := Publish(ctx, store, host, p2, sink2, Options{}); CodeOf(err) != CodeUpload {
		t.Fatalf("uncertain swap: %v", err)
	}
	if ph := journalPhase(t, store); ph != state.PhaseSwapPending {
		t.Fatalf("journal phase %q", ph)
	}
	if _, _, err := Recover(ctx, store, local, Options{}); CodeOf(err) != CodeNoRecovery {
		t.Fatalf("recover with the parent visible: %v", err)
	}
	publishCommitted(t, store, local, st, "c", "gull")
}

func TestInterruptedPromotionRecovers(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"commit", "recover", "rollback", "publish"} {
		t.Run(how, func(t *testing.T) {
			store, local, _ := newHost(t)
			p, sink := plan(t, state.New("t", state.Options{}), "a", "heron")
			r, _, err := Publish(ctx, store, local, p, sink, Options{})
			if err != nil {
				t.Fatal(err)
			}
			// Crash between the rename and the journal removal.
			if err := os.Rename(filepath.Join(store.Dir, "candidate.json.gz"), filepath.Join(store.Dir, "published.json.gz")); err != nil {
				t.Fatal(err)
			}
			switch how {
			case "commit":
				err = store.Commit(r)
			case "recover":
				var rr state.Receipt
				rr, _, err = Recover(ctx, store, local, Options{})
				if err == nil {
					err = store.Commit(rr)
				}
			case "rollback":
				if err = Rollback(ctx, store, local); CodeOf(err) == CodeNoRecovery {
					err = nil
				}
			case "publish":
				publishCommitted(t, store, local, p.Candidate, "b", "egret")
			}
			if err != nil {
				t.Fatal(err)
			}
			if ph := journalPhase(t, store); ph != "" {
				t.Fatalf("journal left in %s", ph)
			}
		})
	}
}

func TestLocalHostLockIsSharedAcrossHandles(t *testing.T) {
	dir := t.TempDir()
	for trial := 0; trial < 20; trial++ {
		sub := filepath.Join(dir, string(rune('a'+trial)))
		hosts := []*LocalHost{{Dir: sub}, {Dir: sub + "/."}}
		var wg sync.WaitGroup
		errs := make([]error, len(hosts))
		for i, h := range hosts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = h.SwapHead(context.Background(), "", []byte{byte('0' + i)})
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else if !errors.Is(err, ErrPrecondition) {
				t.Fatal(err)
			}
		}
		if ok != 1 {
			t.Fatalf("trial %d: %d conditional swaps from the same parent succeeded", trial, ok)
		}
	}
}

func TestSymlinkedStoreInsideOutputIsRefused(t *testing.T) {
	_, local, tmp := newHost(t)
	if err := os.MkdirAll(filepath.Join(local.Dir, "private"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "elsewhere")
	if err := os.Symlink(filepath.Join(local.Dir, "private"), link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{link, filepath.Join(link, "deeper", "store")} {
		store := state.DirStore{Dir: dir}
		p, sink := plan(t, state.New("t", state.Options{}), "a", "heron")
		if _, _, err := Publish(context.Background(), store, local, p, sink, Options{}); CodeOf(err) != CodeInvalidPlan {
			t.Fatalf("%s: %v", dir, err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(local.Dir, "private")); len(entries) != 0 {
		t.Fatalf("private files written into the public output: %d", len(entries))
	}
}

func TestLineageAndCandidateMismatches(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	st := publishCommitted(t, store, local, state.New("review", state.Options{}), "a", "heron")
	for name, mk := range map[string]func() (*build.Plan, build.ObjectSource){
		"other lineage and revision": func() (*build.Plan, build.ObjectSource) {
			p, s := plan(t, st, "b", "egret")
			p.Lineage, p.Revision = "different", 77
			p.Candidate.Lineage, p.Candidate.Revision = "different", 77
			return p, s
		},
		"skipped revision": func() (*build.Plan, build.ObjectSource) {
			p, s := plan(t, st, "b", "egret")
			p.Revision++
			p.Candidate.Revision++
			return p, s
		},
		"candidate lineage only": func() (*build.Plan, build.ObjectSource) {
			p, s := plan(t, st, "b", "egret")
			p.Candidate.Lineage = "different"
			return p, s
		},
		"candidate without documents": func() (*build.Plan, build.ObjectSource) {
			p, s := plan(t, st, "b", "egret")
			p.Candidate.Docs = map[uint32]*state.Doc{}
			return p, s
		},
		"candidate missing a document": func() (*build.Plan, build.ObjectSource) {
			p, s := plan(t, st, "b", "egret")
			for id, d := range p.Candidate.Docs {
				if d.SourceKey == "a" {
					delete(p.Candidate.Docs, id)
				}
			}
			return p, s
		},
		"candidate inventory": func() (*build.Plan, build.ObjectSource) {
			p, s := plan(t, st, "b", "egret")
			p.Candidate.Inventory["objects/extra"] = 1
			return p, s
		},
	} {
		p, s := mk()
		if _, _, err := Publish(ctx, store, local, p, s, Options{}); CodeOf(err) != CodeInvalidPlan {
			t.Errorf("%s: %v", name, err)
		}
		if ph := journalPhase(t, store); ph != "" {
			t.Fatalf("%s: journal %s written for a rejected plan", name, ph)
		}
	}
	publishCommitted(t, store, local, st, "b", "egret")
}

func TestConcurrentPublishersSerialise(t *testing.T) {
	ctx := context.Background()
	for trial := 0; trial < 5; trial++ {
		store, local, _ := newHost(t)
		st := publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron")
		plans := make([]*build.Plan, 2)
		sinks := make([]build.MemorySink, 2)
		plans[0], sinks[0] = plan(t, st, "b", "egret")
		plans[1], sinks[1] = plan(t, st, "c", "gull")
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range plans {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, errs[i] = Publish(ctx, store, local, plans[i], sinks[i], Options{})
			}()
		}
		wg.Wait()
		won := -1
		for i, err := range errs {
			switch {
			case err == nil:
				if won >= 0 {
					t.Fatal("both publications succeeded")
				}
				won = i
			case CodeOf(err) != CodeBlocked:
				t.Fatalf("loser: %v", err)
			}
		}
		if won < 0 {
			t.Fatal("no publication succeeded")
		}
		c, err := store.Candidate()
		_, tag, _ := local.ReadHead(ctx)
		if err != nil || c.Manifest != plans[won].Manifest || tag != Tag(plans[won].Head) {
			t.Fatalf("store and head disagree with the winner: %v", err)
		}
	}
}

func TestCandidateMustDescribeThePublicGeneration(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	st := publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron tide")
	for name, mutate := range map[string]func(c *state.State){
		"URL changed":        func(c *state.State) { c.Docs[1].URL = "/elsewhere" },
		"analysis changed":   func(c *state.State) { c.Docs[1].Analysis.Terms = c.Docs[1].Analysis.Terms[:0] },
		"fragment changed":   func(c *state.State) { c.Docs[1].Fragment.Digest = c.Docs[0].Fragment.Digest },
		"doc values changed": func(c *state.State) { e := c.DocValues[0]; e.High = "zz"; c.DocValues[0] = e },
	} {
		p, sink := plan(t, st, "b", "egret marsh")
		if len(p.Candidate.Docs) != 2 || p.Candidate.Docs[1] == nil {
			t.Fatal("fixture: expected documents 0 and 1")
		}
		mutate(p.Candidate)
		if _, _, err := Publish(ctx, store, local, p, sink, Options{}); CodeOf(err) != CodeInvalidPlan {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRecoverRequiresTheJournalCandidate(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	st := publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron")
	p, sink := plan(t, st, "b", "egret")
	smokeFails := Options{Smoke: func(context.Context, *search.Engine) error { return errors.New("smoke") }}
	if _, _, err := Publish(ctx, store, local, p, sink, smokeFails); CodeOf(err) != CodeVerify {
		t.Fatalf("smoke failure: %v", err)
	}
	c, err := store.Candidate()
	if err != nil {
		t.Fatal(err)
	}
	c.Head = append([]byte(nil), st.Head...)
	if err := store.SaveCandidate(c); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Recover(ctx, store, local, Options{}); CodeOf(err) != CodeNoRecovery {
		t.Fatalf("substituted candidate head: %v", err)
	}
}

func TestRollbackFirstPublication(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	p, sink := plan(t, state.New("t", state.Options{}), "a", "heron")
	smokeFails := Options{Smoke: func(context.Context, *search.Engine) error { return errors.New("smoke") }}
	if _, _, err := Publish(ctx, store, local, p, sink, smokeFails); CodeOf(err) != CodeVerify {
		t.Fatalf("smoke failure: %v", err)
	}
	if err := Rollback(ctx, store, local); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if b, tag, err := local.ReadHead(ctx); err != nil || b != nil || tag != "" {
		t.Fatalf("head after rolling back a first publication: %q %v", tag, err)
	}
	if ph := journalPhase(t, store); ph != "" {
		t.Fatalf("journal %s", ph)
	}
	publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron")
}

func TestRegistryOnlyGrows(t *testing.T) {
	ctx := context.Background()
	store, local, _ := newHost(t)
	st := publishCommitted(t, store, local, state.New("t", state.Options{}), "a", "heron")
	st = publishCommitted(t, store, local, st, "b", "egret")
	for name, mutate := range map[string]func(c *state.State){
		"remapped key": func(c *state.State) { c.IDs["a"], c.IDs["b"] = c.IDs["b"], c.IDs["a"] },
		"cursor back":  func(c *state.State) { c.NextID = 1 },
		"options":      func(c *state.State) { c.Options.Fanout++ },
	} {
		p, sink := plan(t, st, "c", "gull")
		mutate(p.Candidate)
		if _, _, err := Publish(ctx, store, local, p, sink, Options{}); CodeOf(err) != CodeInvalidPlan {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRecoveryRefusesStoreInsideOutput(t *testing.T) {
	_, local, _ := newHost(t)
	store := state.DirStore{Dir: filepath.Join(local.Dir, "private")}
	if err := Rollback(context.Background(), store, local); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("rollback: %v", err)
	}
	if _, _, err := Recover(context.Background(), store, local, Options{}); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("recover: %v", err)
	}
}
