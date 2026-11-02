package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"github.com/cucumber/godog"
)

func gcFixture(t *testing.T) (*state.Store, *LocalHost, *build.Plan, *build.Plan, build.Document, build.Options) {
	t.Helper()
	ctx := context.Background()
	s, first, doc, opts := preparedEnvelope(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	publish := func(p *build.Plan, minute int) {
		o := protocolOptions(t, p)
		o.Now = func() time.Time { return time.Date(2026, 11, 2, 18, minute, 0, 0, time.UTC) }
		r, e := Publish(ctx, s, h, p, o)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
			t.Fatal(e)
		}
	}
	publish(first, 0)
	opts.Client = nil
	doc.Title = "replacement"
	second, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	publish(second, 30)
	raw, d, e := format.Encode(format.KeyLeaf{Rows: []format.KeyRow{{SourceKey: "orphan", DocID: 77}}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *state.Locked) error { return tx.PutObject(raw, d) }); e != nil {
		t.Fatal(e)
	}
	return s, h, first, second, doc, opts
}
func gcOptions() GCOptions {
	return GCOptions{Now: time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC), Retention: 30 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: 5 * time.Minute}
}
func gcClone(t testing.TB, p *GCPlan) *GCPlan {
	t.Helper()
	raw, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	var clone GCPlan
	if e = json.Unmarshal(raw, &clone); e != nil {
		t.Fatal(e)
	}
	return &clone
}
func gcPublicClosure(t testing.TB, s *state.Store, d format.Descriptor) map[format.Digest]format.Descriptor {
	t.Helper()
	out := map[format.Digest]format.Descriptor{}
	queue := []format.Descriptor{d}
	for len(queue) > 0 {
		d = queue[0]
		queue = queue[1:]
		if _, ok := out[d.Digest]; ok {
			continue
		}
		out[d.Digest] = d
		raw, e := s.Fetch(context.Background(), d)
		if e != nil {
			t.Fatal(e)
		}
		record, e := format.DecodeRecord(raw, d, format.Context{})
		if e != nil {
			t.Fatal(e)
		}
		refs, e := index.PublicReferences(record)
		if e != nil {
			t.Fatal(e)
		}
		queue = append(queue, refs...)
	}
	return out
}
func gcRootClosure(t testing.TB, s *state.Store, roots ...state.Root) map[format.Digest]format.Descriptor {
	t.Helper()
	out := map[format.Digest]format.Descriptor{}
	queue := []format.Descriptor{}
	for _, root := range roots {
		for _, entry := range root.Entries {
			queue = append(queue, entry.Child)
		}
	}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if _, ok := out[d.Digest]; ok {
			continue
		}
		out[d.Digest] = d
		raw, e := s.Fetch(context.Background(), d)
		if e != nil {
			t.Fatal(e)
		}
		record, e := format.DecodeRecord(raw, d, format.Context{Private: true})
		if e != nil {
			t.Fatal(e)
		}
		if node, ok := record.(*format.Node); ok {
			for _, entry := range node.Entries {
				queue = append(queue, entry.Child)
			}
		}
	}
	return out
}
func TestGCExpiredGenerationAndOrphans(t *testing.T) {
	ctx := context.Background()
	s, h, first, second, _, _ := gcFixture(t)
	root, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	live := gcPublicClosure(t, s, second.Pointer.Manifest)
	for digest, d := range gcRootClosure(t, s, root.Pointer.Docs, root.Pointer.Keys, root.Pointer.URLs) {
		live[digest] = d
	}
	protected := map[format.Digest]bool{}
	for digest := range live {
		protected[digest] = true
	}
	for digest := range gcRootClosure(t, s, root.Pointer.Intervals) {
		protected[digest] = true
	}
	inventory, e := s.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	expectedPrivate := []string{}
	for _, digest := range inventory {
		if !protected[digest] {
			expectedPrivate = append(expectedPrivate, "objects/"+string(digest)+".cbor.gz")
		}
	}
	slices.Sort(expectedPrivate)
	old := gcPublicClosure(t, s, first.Pointer.Manifest)
	for digest, d := range gcRootClosure(t, s, first.Pointer.Docs, first.Pointer.Keys, first.Pointer.URLs) {
		old[digest] = d
	}
	expectedHost := []string{}
	for digest, d := range old {
		if _, keep := live[digest]; !keep {
			expectedHost = append(expectedHost, d.Path())
		}
	}
	slices.Sort(expectedHost)
	before := objectFiles(t, s)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, objectFiles(t, s)) {
		t.Fatal("PlanGC wrote state")
	}
	if !reflect.DeepEqual(p.PrivatePaths, expectedPrivate) || !reflect.DeepEqual(p.HostPaths, expectedHost) {
		t.Fatalf("closure oracle differs\nprivate got %v want %v\nhost got %v want %v", p.PrivatePaths, expectedPrivate, p.HostPaths, expectedHost)
	}
	if !slices.Equal(p.Retained, []uint64{2}) || !slices.Equal(p.Expired, []uint64{1}) {
		t.Fatal(p)
	}
	if e = CollectGarbage(ctx, s, h, p); e != nil {
		t.Fatal(e)
	}
	next, e := s.Root(ctx)
	if e != nil || len(next.Pointer.Retained) != 1 || next.Pointer.Manifest != second.Pointer.Manifest {
		t.Fatal("collected pointer", next, e)
	}
	for digest, d := range live {
		if _, e = s.Fetch(ctx, d); e != nil {
			t.Fatalf("live object %s deleted: %v", digest, e)
		}
	}
	if e = CollectGarbage(ctx, s, h, gcClone(t, p)); e != nil {
		t.Fatal("completed retry", e)
	}
	for _, name := range p.PrivatePaths {
		if _, e = os.Stat(s.Dir() + "/" + name); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("private deletion missing", name, e)
		}
	}
}
func TestGCRejectsChangedWorklists(t *testing.T) {
	ctx := context.Background()
	s, h, _, _, _, _ := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	before := objectFiles(t, s)
	for _, mode := range []string{"extra", "missing", "duplicate", "order", "cutoff", "policy", "pointer", "candidate", "interval", "retained", "private", "schema"} {
		t.Run(mode, func(t *testing.T) {
			changed := gcClone(t, p)
			switch mode {
			case "extra":
				changed.HostPaths = append(changed.HostPaths, "client/unknown/file")
			case "missing":
				changed.HostPaths = changed.HostPaths[1:]
			case "duplicate":
				changed.HostPaths = append(changed.HostPaths, changed.HostPaths[0])
			case "order":
				slices.Reverse(changed.PrivatePaths)
			case "cutoff":
				changed.Cutoff = "2020-01-01T00:00:00Z"
			case "policy":
				changed.Policy.Retention = 0
			case "pointer":
				changed.Pointer = hash([]byte("wrong"))
			case "candidate":
				changed.Candidate = hash([]byte("wrong"))
			case "interval":
				changed.Intervals = nil
			case "retained":
				changed.Retained = nil
			case "private":
				changed.PrivatePaths = append(changed.PrivatePaths, "objects/"+string(hash([]byte("unknown")))+".cbor.gz")
			case "schema":
				changed.Schema = "invalid"
			}
			if e := CollectGarbage(ctx, s, h, changed); state.CodeOf(e) != state.CodeConflict {
				t.Fatal("forged plan accepted", e)
			}
			if !reflect.DeepEqual(before, objectFiles(t, s)) {
				t.Fatal("rejected plan wrote state")
			}
		})
	}
}
func TestGCOrphanFailureRetryIdentity(t *testing.T) {
	ctx := context.Background()
	s, h, _, _, _, _ := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	fired := false
	failing, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error {
		if event.Operation == "gc-object-removed" && !fired {
			fired = true
			return protocolFault
		}
		return nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, failing, h, p); !errors.Is(e, protocolFault) || !fired {
		t.Fatal("private deletion fault", e)
	}
	if _, e = PlanGC(ctx, s, gcOptions()); state.CodeOf(e) != state.CodeBlocked {
		t.Fatal("active GC planning not blocked", e)
	}
	forged := gcClone(t, p)
	forged.PrivatePaths = forged.PrivatePaths[1:]
	if e = CollectGarbage(ctx, s, h, forged); state.CodeOf(e) != state.CodeConflict {
		t.Fatal("modified retry accepted", e)
	}
	if e = CollectGarbage(ctx, s, h, gcClone(t, p)); e != nil {
		t.Fatal("original retry failed", e)
	}
}
func TestGCPinsCandidatesAndPendingPublication(t *testing.T) {
	ctx := context.Background()
	s, h, first, _, doc, opts := gcFixture(t)
	options := gcOptions()
	options.Retain = []format.Digest{first.Pointer.Manifest.Digest}
	pin, e := PlanGC(ctx, s, options)
	if e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(pin.Retained, []uint64{1, 2}) || len(pin.HostPaths) != 0 {
		t.Fatal("pin failed", pin)
	}
	doc.Title = "Title" // Restore the first generation's public contribution.
	candidate, e := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if e != nil {
		t.Fatal(e)
	}
	protected := gcPublicClosure(t, s, candidate.Pointer.Manifest)
	plan, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range plan.HostPaths {
		for _, d := range protected {
			if name == d.Path() {
				t.Fatal("candidate object eligible", name)
			}
		}
	}
	// An unresolved visible generation blocks collection before it writes.
	o := protocolOptions(t, candidate)
	o.Now = func() time.Time { return options.Now }
	o.Smoke = func(context.Context, Candidate) error { return protocolFault }
	if _, e = Publish(ctx, s, h, candidate, o); !errors.Is(e, protocolFault) {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, s, h, plan); state.CodeOf(e) != state.CodeBlocked {
		t.Fatal("visible generation not blocked", e)
	}
}
func TestGCRetentionPolicy(t *testing.T) {
	s, _, _, _, _, _ := gcFixture(t)
	for _, mode := range []string{"equal", "negative", "browser", "zero-now", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			opts := gcOptions()
			switch mode {
			case "equal":
				opts.Retention = opts.SnapshotLifetime + opts.CacheGrace
			case "negative":
				opts.CacheGrace = -1
			case "browser":
				opts.SnapshotLifetime = time.Minute
			case "zero-now":
				opts.Now = time.Time{}
			case "overflow":
				opts.SnapshotLifetime = time.Duration(1<<63 - 1)
				opts.CacheGrace = 2
			}
			if _, e := PlanGC(context.Background(), s, opts); state.CodeOf(e) != "invalid_retention" {
				t.Fatal("invalid policy accepted", e)
			}
		})
	}
}
func TestGCScenarios(t *testing.T) {
	tests := map[string]func(*testing.T){"A-SC010-G003": TestGCExpiredGenerationAndOrphans, "A-SC010-G004": TestGCRejectsChangedWorklists, "A-SC010-G005": TestGCOrphanFailureRetryIdentity, "A-SC010-G006": TestGCPinsCandidatesAndPendingPublication, "A-SC010-G007": TestGCOwnsValidatedWorklists, "A-SC010-G008": TestGCTargetBookkeepingRetryBeforeIntent}
	executed := false
	suite := godog.TestSuite{Name: "interval-gc", Options: &godog.Options{Format: "progress", Paths: []string{"specs/gc.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^committed generations and an orphan private object$`, func() error { executed = false; return nil })
		sc.Step(`^(?:retention expires the first generation|the caller changes a deletion worklist|private deletion fails after removing an orphan|a candidate and an explicit pin reference older objects|a host callback changes the caller's private deletion list|target bookkeeping is linked before the intent is durable)$`, func() error { return nil })
		sc.Step(`^assertion (A-SC010-G00[3-8]) (?:.*)$`, func(id string) error {
			executed = t.Run(id, tests[id])
			if !executed {
				return fmt.Errorf("GC assertion %s failed", id)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("GC scenarios failed")
	}
}

func TestGCTargetBookkeepingRetryBeforeIntent(t *testing.T) {
	ctx := context.Background()
	s, h, _, _, _, _ := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	fired := false
	failing, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error {
		if event.Operation == "linked" && !fired {
			fired = true
			return protocolFault
		}
		return nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, failing, h, p); !errors.Is(e, protocolFault) || !fired {
		t.Fatal("target object fault not reached", e)
	}
	if e = CollectGarbage(ctx, s, h, gcClone(t, p)); e != nil {
		t.Fatal("pre-intent retry failed", e)
	}
}
