package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

var gcLeaves = state.Options{LeafBytes: 1, DocsPerLeaf: 2, Fanout: 4}

type gcFixture struct {
	t     *testing.T
	store state.DirStore
	host  *LocalHost
	now   time.Time
}

func newGC(t *testing.T) *gcFixture {
	dir := t.TempDir()
	return &gcFixture{t: t, store: state.DirStore{Dir: filepath.Join(dir, "private")}, host: &LocalHost{Dir: filepath.Join(dir, "public")},
		now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func upsert(t *testing.T, key, text string) build.Change {
	e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body><p>`+text+`</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	return build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Title: key, Extraction: e}}
}

func (f *gcFixture) prepare(changes ...build.Change) (*build.Plan, build.MemorySink) {
	sink := build.MemorySink{}
	p, err := build.PrepareStore(context.Background(), f.store, "gc", gcLeaves, changes, sink)
	if err != nil {
		f.t.Fatal(err)
	}
	return p, sink
}

// publish publishes and commits changes at the fixture's time.
func (f *gcFixture) publish(changes ...build.Change) (*build.Plan, state.Receipt) {
	p, sink := f.prepare(changes...)
	r, _, err := Publish(context.Background(), f.store, f.host, p, sink, Options{Now: func() time.Time { return f.now }})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.store.Commit(r); err != nil {
		f.t.Fatal(err)
	}
	return p, r
}

func (f *gcFixture) history() *state.History {
	h, err := f.store.History()
	if err != nil {
		f.t.Fatal(err)
	}
	return h
}

func (f *gcFixture) opts(now time.Time) GCOptions {
	return GCOptions{Now: now, Retention: time.Hour, SnapshotLifetime: 10 * time.Minute, CacheGrace: 5 * time.Minute}
}

func TestCommitRecordsHistory(t *testing.T) {
	f := newGC(t)
	p1, _ := f.publish(upsert(t, "a", "heron"), upsert(t, "b", "gull"))
	t1 := f.now
	f.now = f.now.Add(time.Minute)
	p2, r2 := f.publish(build.Change{Remove: "a"})
	if r2.VerifiedAt != f.now {
		t.Fatalf("receipt verified at %v, want %v", r2.VerifiedAt, f.now)
	}
	h := f.history()
	if len(h.Generations) != 2 || h.Lineage != "gc" {
		t.Fatalf("history %+v", h)
	}
	g1, g2 := h.Generations[0], h.Generations[1]
	if g1.Manifest != p1.Manifest || !g1.PublishedAt.Equal(t1) || g1.SupersededAt == nil || !g1.SupersededAt.Equal(f.now) {
		t.Fatalf("generation 1 %+v", g1)
	}
	if g2.Manifest != p2.Manifest || !g2.PublishedAt.Equal(f.now) || g2.SupersededAt != nil {
		t.Fatalf("generation 2 %+v", g2)
	}
	pub, _, _ := f.store.Published()
	if len(g2.Paths) != len(pub.Inventory) || !slices.Contains(g2.Paths, p2.Manifest.Path) {
		t.Fatalf("generation 2 paths %v, inventory %d", g2.Paths, len(pub.Inventory))
	}
	// A retried commit records nothing twice.
	before := h.Digest()
	if err := f.store.Commit(r2); err != nil {
		t.Fatal(err)
	}
	if f.history().Digest() != before {
		t.Fatal("a retried commit changed the history")
	}
}

func TestHistoryStartsAtAPublishedGenerationWithoutOne(t *testing.T) {
	f := newGC(t)
	p1, _ := f.publish(upsert(t, "a", "heron"))
	if err := os.Remove(filepath.Join(f.store.Dir, "history.json")); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	f.publish(upsert(t, "b", "gull"))
	h := f.history()
	if len(h.Generations) != 2 || h.Generations[0].Manifest != p1.Manifest || !h.Generations[0].PublishedAt.Equal(f.now) || !h.Generations[0].SupersededAt.Equal(f.now) {
		t.Fatalf("history %+v", h.Generations)
	}
}

func TestMalformedHistoryIsCorrupt(t *testing.T) {
	f := newGC(t)
	f.publish(upsert(t, "a", "heron"))
	path := filepath.Join(f.store.Dir, "history.json")
	b, _ := os.ReadFile(path)
	for name, mutate := range map[string]func(string) string{
		"unknown field": func(s string) string { return strings.Replace(s, `"schema"`, `"extra": 1, "schema"`, 1) },
		"schema":        func(s string) string { return strings.Replace(s, "tsuri-history-v1", "tsuri-history-v2", 1) },
		"superseded now": func(s string) string {
			return strings.Replace(s, `"published_at"`, `"superseded_at": "2026-01-01T12:00:00Z", "published_at"`, 1)
		},
		"no manifest":   func(s string) string { return strings.Replace(s, `"manifests/`, `"objects/x`, 1) },
		"trailing data": func(s string) string { return s + "{}" },
	} {
		if err := os.WriteFile(path, []byte(mutate(string(b))), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.History(); state.CodeOf(err) != state.CodeCorrupt {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := PlanGC(f.store, f.opts(f.now)); state.CodeOf(err) != state.CodeCorrupt {
			t.Errorf("%s: PlanGC gave %v", name, err)
		}
	}
}

func TestPlanGCRejectsRetention(t *testing.T) {
	f := newGC(t)
	for _, o := range []GCOptions{
		{Now: f.now, Retention: 15 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: 5 * time.Minute},
		{Now: f.now, Retention: 0},
		{Now: f.now, Retention: time.Hour, SnapshotLifetime: -time.Minute},
		{Retention: time.Hour},
		// The sum of lifetime and grace overflows to a negative duration.
		{Now: f.now, Retention: time.Hour, SnapshotLifetime: math.MaxInt64/2 + 1, CacheGrace: math.MaxInt64/2 + 1},
	} {
		if _, err := PlanGC(f.store, o); CodeOf(err) != CodeInvalidRetention {
			t.Errorf("%+v: %v", o, err)
		}
	}
	p, err := PlanGC(f.store, f.opts(f.now))
	if err != nil || len(p.Delete)+len(p.Retained)+len(p.Expired) != 0 {
		t.Fatalf("an empty store gave %+v, %v", p, err)
	}
}

// failingHost fails Put for objects and records deletions.
type failingHost struct {
	*LocalHost
	failPut    bool
	failDelete string
	deleted    []string
}

func (h *failingHost) Put(ctx context.Context, p string, b []byte, ct, cc string) error {
	if h.failPut && strings.HasPrefix(p, "objects/") {
		return errors.New("injected upload failure")
	}
	return h.LocalHost.Put(ctx, p, b, ct, cc)
}

func (h *failingHost) Delete(ctx context.Context, p string) error {
	if p == h.failDelete {
		h.failDelete = ""
		return errors.New("injected delete failure")
	}
	h.deleted = append(h.deleted, p)
	return h.LocalHost.Delete(ctx, p)
}

type plainHost struct{ Host }

func TestCollectGarbage(t *testing.T) {
	ctx := context.Background()
	f := newGC(t)
	f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
	f.now = f.now.Add(time.Minute)
	p2, _ := f.publish(build.Change{Remove: "a"})
	later := f.now.Add(2 * time.Hour)
	plan, err := PlanGC(f.store, f.opts(later))
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(p2.Obsolete)
	slices.Sort(want)
	if !slices.Equal(plan.Delete, want) || !slices.Equal(plan.Expired, []uint64{1}) || !slices.Equal(plan.Retained, []uint64{2}) {
		t.Fatalf("plan %+v, obsolete %v", plan, want)
	}

	if err := CollectGarbage(ctx, f.store, plainHost{f.host}, plan); CodeOf(err) != CodeDelete {
		t.Fatalf("a host without Delete gave %v", err)
	}

	// A planned path that is reachable again is refused.
	bad := *plan
	bad.Delete = append(slices.Clone(plan.Delete), p2.Manifest.Path)
	if err := CollectGarbage(ctx, f.store, f.host, &bad); CodeOf(err) != CodeConflict {
		t.Fatalf("deleting the current manifest gave %v", err)
	}
	bad = *plan
	bad.Expired = []uint64{1, 2}
	if err := CollectGarbage(ctx, f.store, f.host, &bad); CodeOf(err) != CodeConflict {
		t.Fatalf("expiring the current generation gave %v", err)
	}

	// A failed deletion leaves the history; the same plan can be retried.
	h := &failingHost{LocalHost: f.host, failDelete: plan.Delete[len(plan.Delete)-1]}
	if err := CollectGarbage(ctx, f.store, h, plan); CodeOf(err) != CodeDelete {
		t.Fatalf("an injected delete failure gave %v", err)
	}
	if len(f.history().Generations) != 2 {
		t.Fatal("a failed collection changed the history")
	}
	if err := CollectGarbage(ctx, f.store, h, plan); err != nil {
		t.Fatal(err)
	}
	for _, p := range plan.Delete {
		if _, err := os.Stat(filepath.Join(f.host.Dir, filepath.FromSlash(p))); !os.IsNotExist(err) {
			t.Fatalf("%s survived: %v", p, err)
		}
	}
	if g := f.history().Generations; len(g) != 1 || g[0].Revision != 2 {
		t.Fatalf("history after collection %+v", g)
	}
	if _, err := search.Verify(ctx, Fetcher(f.host)); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Delete(ctx, "head.json"); err == nil {
		t.Fatal("Delete removed the head")
	}
	if err := f.host.Delete(ctx, plan.Delete[0]); err != nil {
		t.Fatalf("deleting a missing file: %v", err)
	}
}

func TestPlanGCKeepsAPublicationInProgress(t *testing.T) {
	f := newGC(t)
	p1, _ := f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
	f.now = f.now.Add(time.Minute)
	f.publish(build.Change{Remove: "a"})
	// Re-adding a stages the same objects generation 1 had; its upload
	// fails, leaving a prepared journal and candidate.
	p3, sink := f.prepare(upsert(t, "a", "heron dawn"))
	h := &failingHost{LocalHost: f.host, failPut: true}
	if _, _, err := Publish(context.Background(), f.store, h, p3, sink, Options{}); CodeOf(err) != CodeUpload {
		t.Fatalf("publish gave %v", err)
	}
	reused := 0
	for p := range p3.Candidate.Inventory {
		if slices.Contains(f.history().Generations[0].Paths, p) && !slices.Contains(f.history().Generations[1].Paths, p) {
			reused++
		}
	}
	if reused == 0 {
		t.Fatal("the candidate shares no path with generation 1 alone")
	}
	plan, err := PlanGC(f.store, f.opts(f.now.Add(2*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plan.Delete {
		if _, ok := p3.Candidate.Inventory[p]; ok {
			t.Fatalf("the plan deletes %s, which the candidate in progress references", p)
		}
	}
	if !slices.Equal(plan.Expired, []uint64{1}) || len(plan.Delete) == 0 {
		t.Fatalf("plan %+v", plan)
	}
	// Explicitly retaining generation 1 deletes nothing.
	o := f.opts(f.now.Add(2 * time.Hour))
	o.Retain = []format.FileRef{p1.Manifest}
	if plan, err := PlanGC(f.store, o); err != nil || len(plan.Delete) != 0 || !slices.Equal(plan.Retained, []uint64{1, 2}) {
		t.Fatalf("retained plan %+v, %v", plan, err)
	}
}

func TestRollbackUndoesAnInterruptedCommitInTheHistory(t *testing.T) {
	ctx := context.Background()
	f := newGC(t)
	p1, _ := f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
	f.now = f.now.Add(time.Minute)
	p2, sink := f.prepare(build.Change{Remove: "a"})
	if _, _, err := Publish(ctx, f.store, f.host, p2, sink, Options{Now: func() time.Time { return f.now }}); err != nil {
		t.Fatal(err)
	}
	// Commit recorded the candidate and then stopped before promotion.
	h := f.history()
	at := f.now
	h.Generations[0].SupersededAt = &at
	h.Generations = append(h.Generations, state.Generation{Revision: 2, Manifest: p2.Manifest, Paths: []string{p2.Manifest.Path}, PublishedAt: at})
	if err := f.store.SaveHistory(h); err != nil {
		t.Fatal(err)
	}
	// Before reconciliation GC already keeps the published generation.
	plan, err := PlanGC(f.store, f.opts(f.now.Add(2*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _ := f.store.Published()
	for _, p := range plan.Delete {
		if _, ok := pub.Inventory[p]; ok {
			t.Fatalf("the plan deletes published %s", p)
		}
	}
	if err := Rollback(ctx, f.store, f.host); err != nil {
		t.Fatal(err)
	}
	g := f.history().Generations
	if len(g) != 1 || g[0].Manifest != p1.Manifest || g[0].SupersededAt != nil {
		t.Fatalf("history after rollback %+v", g)
	}
	if _, err := search.Verify(ctx, Fetcher(f.host)); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	f.publish(build.Change{Remove: "a"})
	if g := f.history().Generations; len(g) != 2 || g[1].Revision != 2 {
		t.Fatalf("history after a new publication %+v", g)
	}
}

func TestPlanGCKeepsAStoredCandidateWithoutJournal(t *testing.T) {
	f := newGC(t)
	f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
	f.now = f.now.Add(time.Minute)
	f.publish(build.Change{Remove: "a"})
	p3, _ := f.prepare(upsert(t, "a", "heron dawn"))
	if err := f.store.SaveCandidate(p3.Candidate); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanGC(f.store, f.opts(f.now.Add(2*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plan.Delete {
		if _, ok := p3.Candidate.Inventory[p]; ok {
			t.Fatalf("the plan deletes %s, which the stored candidate references", p)
		}
	}
}

func TestConflictLeavesVerifiedPhase(t *testing.T) {
	f := newGC(t)
	f.publish(upsert(t, "a", "heron"))
	p2, sink := f.prepare(upsert(t, "b", "gull"))
	if _, _, err := Publish(context.Background(), f.store, f.host, p2, sink, Options{}); err != nil {
		t.Fatal(err)
	}
	j, err := f.store.Journal()
	if err != nil || j.Phase != state.PhaseVerified {
		t.Fatalf("journal %+v, %v", j, err)
	}
	if err := conflict(f.store, j, errors.New("test")); CodeOf(err) != CodeConflict {
		t.Fatalf("conflict gave %v", err)
	}
	if j, err := f.store.Journal(); err != nil || j.Phase != state.PhaseConflict || j.VerifiedAt != nil {
		t.Fatalf("journal after conflict %+v, %v", j, err)
	}
}

// TSURI-008.6: reject edited worklists before any deletion or history change.
func TestCollectGarbageRejectsForgedWorklists(t *testing.T) {
	for _, name := range []string{"unaged expiry", "unrelated path", "omitted deletion", "duplicate deletion", "unknown revision", "duplicate expiry", "omitted retained", "omitted expiry", "added retained", "reordered deletion"} {
		t.Run(name, func(t *testing.T) {
			f := newGC(t)
			f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
			f.now = f.now.Add(time.Minute)
			p2, _ := f.publish(build.Change{Remove: "a"})
			now := f.now.Add(2 * time.Hour)
			if name == "unaged expiry" {
				now = f.now
			}
			plan, err := PlanGC(f.store, f.opts(now))
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "unaged expiry":
				plan.Expired = []uint64{1}
				plan.Retained = []uint64{2}
				plan.Delete = slices.Clone(p2.Obsolete)
				slices.Sort(plan.Delete)
			case "unrelated path":
				if err := f.host.Put(context.Background(), "site/unrelated.txt", []byte("keep"), "text/plain", ""); err != nil {
					t.Fatal(err)
				}
				plan.Delete = append(plan.Delete, "site/unrelated.txt")
				slices.Sort(plan.Delete)
			case "omitted deletion":
				plan.Delete = plan.Delete[1:]
			case "duplicate deletion":
				plan.Delete = append(plan.Delete, plan.Delete[0])
				slices.Sort(plan.Delete)
			case "unknown revision":
				plan.Expired = append(plan.Expired, 999)
			case "duplicate expiry":
				plan.Expired = append(plan.Expired, 1)
			case "omitted retained":
				plan.Retained = nil
			case "omitted expiry":
				plan.Expired = nil
			case "added retained":
				plan.Retained = append(plan.Retained, 999)
			case "reordered deletion":
				slices.Reverse(plan.Delete)
			}
			before := f.history().Digest()
			host := &failingHost{LocalHost: f.host}
			err = CollectGarbage(context.Background(), f.store, host, plan)
			if CodeOf(err) != CodeConflict {
				t.Errorf("forged plan gave %v, want conflict", err)
			}
			if len(host.deleted) != 0 {
				t.Errorf("forged plan deleted %v", host.deleted)
			}
			if f.history().Digest() != before {
				t.Error("forged plan changed history")
			}
		})
	}
}

func TestCollectGarbageValidatesPolicy(t *testing.T) {
	f := newGC(t)
	f.publish(upsert(t, "a", "heron"))
	for _, name := range []string{"nil", "legacy", "cutoff", "zero time", "zero retention", "negative lifetime", "negative grace", "equal window", "overflow"} {
		t.Run(name, func(t *testing.T) {
			plan, err := PlanGC(f.store, f.opts(f.now))
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "nil":
				plan = nil
			case "legacy":
				plan.Policy = GCOptions{}
				plan.Cutoff = time.Time{}
			case "cutoff":
				plan.Cutoff = plan.Cutoff.Add(time.Nanosecond)
			case "zero time":
				plan.Policy.Now = time.Time{}
			case "zero retention":
				plan.Policy.Retention = 0
			case "negative lifetime":
				plan.Policy.SnapshotLifetime = -1
			case "negative grace":
				plan.Policy.CacheGrace = -1
			case "equal window":
				plan.Policy.Retention = plan.Policy.SnapshotLifetime + plan.Policy.CacheGrace
			case "overflow":
				plan.Policy.SnapshotLifetime = math.MaxInt64/2 + 1
				plan.Policy.CacheGrace = math.MaxInt64/2 + 1
			}
			before := f.history().Digest()
			host := &failingHost{LocalHost: f.host}
			if err := CollectGarbage(context.Background(), f.store, host, plan); CodeOf(err) != CodeConflict {
				t.Fatalf("invalid policy gave %v", err)
			}
			if len(host.deleted) != 0 || f.history().Digest() != before {
				t.Fatal("invalid policy caused mutation")
			}
		})
	}
}

func TestGCPolicyRoundTripAndCutoff(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			f := newGC(t)
			p1, _ := f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
			f.now = f.now.Add(time.Minute)
			p2, _ := f.publish(build.Change{Remove: "a"})
			opt := f.opts(f.now.Add(time.Hour))
			if explicit {
				opt.Retain = []format.FileRef{p1.Manifest}
			}
			plan, err := PlanGC(f.store, opt)
			if err != nil {
				t.Fatal(err)
			}
			if !plan.Cutoff.Equal(f.now) {
				t.Fatalf("cutoff %v, want %v", plan.Cutoff, f.now)
			}
			if explicit {
				opt.Retain[0] = p2.Manifest
				if plan.Policy.Retain[0] != p1.Manifest {
					t.Fatal("plan aliases caller retention list")
				}
				if len(plan.Expired) != 0 || len(plan.Delete) != 0 {
					t.Fatal("explicitly retained generation expired")
				}
			} else if !slices.Equal(plan.Expired, []uint64{1}) {
				t.Fatal("generation at cutoff did not expire")
			}
			b, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			var restored GCPlan
			if err := json.Unmarshal(b, &restored); err != nil {
				t.Fatal(err)
			}
			if err := CollectGarbage(context.Background(), f.store, f.host, &restored); err != nil {
				t.Fatal(err)
			}
			if _, err := search.Verify(context.Background(), Fetcher(f.host)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCollectGarbageRechecksProtectionUnderLock(t *testing.T) {
	for _, protection := range []string{"candidate", "rollback parent", "history changed"} {
		t.Run(protection, func(t *testing.T) {
			f := newGC(t)
			p1, _ := f.publish(upsert(t, "a", "heron dawn"), upsert(t, "b", "gull"))
			f.now = f.now.Add(time.Minute)
			p2, _ := f.publish(build.Change{Remove: "a"})
			opt := f.opts(f.now.Add(2 * time.Hour))
			plan, err := PlanGC(f.store, opt)
			if err != nil {
				t.Fatal(err)
			}
			switch protection {
			case "candidate":
				p3, _ := f.prepare(upsert(t, "a", "heron dawn"))
				if err := f.store.SaveCandidate(p3.Candidate); err != nil {
					t.Fatal(err)
				}
			case "rollback parent":
				j := &state.Journal{Phase: state.PhasePrepared, Lineage: "gc", Revision: 2, Parent: p1.Manifest, ParentTag: p1.Manifest.Digest, Candidate: p2.Manifest, CandTag: p2.Manifest.Digest}
				if err := f.store.SaveJournal(j); err != nil {
					t.Fatal(err)
				}
			case "history changed":
				f.now = f.now.Add(time.Minute)
				f.publish(upsert(t, "c", "tern"))
			}
			before := f.history().Digest()
			host := &failingHost{LocalHost: f.host}
			if err := CollectGarbage(context.Background(), f.store, host, plan); CodeOf(err) != CodeConflict {
				t.Fatalf("stale protection gave %v", err)
			}
			if len(host.deleted) != 0 || f.history().Digest() != before {
				t.Fatal("stale plan caused mutation")
			}
			fresh, err := PlanGC(f.store, opt)
			if err != nil {
				t.Fatal(err)
			}
			if protection == "rollback parent" && (len(fresh.Expired) != 0 || len(fresh.Delete) != 0) {
				t.Fatal("rollback parent expired")
			}
			if err := CollectGarbage(context.Background(), f.store, host, fresh); err != nil {
				t.Fatal(err)
			}
			if protection == "rollback parent" && len(f.history().Generations) != 2 {
				t.Fatal("rollback parent removed from history")
			}
			if _, err := search.Verify(context.Background(), Fetcher(f.host)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
