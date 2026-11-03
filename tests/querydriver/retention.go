package querydriver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

const snapshotLifetime = 10 * time.Minute
const retentionWindow = 30 * time.Minute
const cacheGrace = 5 * time.Minute

type retentionHost struct {
	*publish.LocalHost
	puts, deletes []string
}

func (h *retentionHost) Put(c context.Context, p string, b []byte) error {
	h.puts = append(h.puts, p)
	return h.LocalHost.Put(c, p, b)
}
func (h *retentionHost) Delete(c context.Context, p string) error {
	h.deletes = append(h.deletes, p)
	return h.LocalHost.Delete(c, p)
}

type retentionFetch struct {
	host  *retentionHost
	paths []string
}

func (f *retentionFetch) Fetch(c context.Context, p string, n int64) ([]byte, error) {
	f.paths = append(f.paths, p)
	if n < 0 || n > int64(^uint32(0)) {
		return nil, fmt.Errorf("invalid retention fetch limit")
	}
	return f.host.Read(c, p, uint32(n))
}

type retentionObservation struct {
	oldURLs, oldFetch, removed, puts, uploads []string
	newTotal                                  int
	newReach, newFetch                        []string
	refreshedURLs, refreshLog, staleFetch     []string
	manifest                                  string
	staleCode                                 format.Code
	plan                                      *publish.GCPlan
	wantHost, wantPrivate, current            []string
	unchanged                                 bool
}

func checkRetained(o retentionObservation) error {
	if len(o.removed) != 2 || !slices.Equal(o.oldURLs, []string{"/a.html"}) || !slices.Contains(o.puts, o.manifest) {
		return fmt.Errorf("A-SC010-001 missing verified retained/publication observation")
	}
	for _, p := range o.removed {
		if !slices.Contains(o.oldFetch, p) || slices.Contains(o.puts, p) || slices.Contains(o.uploads, p) {
			return fmt.Errorf("A-SC010-001 retained path %s was not lazily fetched or was republished", p)
		}
	}
	return nil
}
func checkNewSnapshot(o retentionObservation) error {
	if len(o.removed) != 2 || o.newTotal != 0 || len(o.newReach) == 0 {
		return fmt.Errorf("A-SC010-002 incomplete new generation observation")
	}
	for _, p := range o.removed {
		if slices.Contains(o.newReach, p) || slices.Contains(o.newFetch, p) {
			return fmt.Errorf("A-SC010-002 new generation reaches %s", p)
		}
	}
	return nil
}
func checkRefresh(o retentionObservation) error {
	if !slices.Equal(o.refreshedURLs, []string{"/b.html", "/c.html"}) || len(o.refreshLog) < 3 || o.refreshLog[0] != "head.json" || o.refreshLog[1] != o.manifest || o.staleCode != search.CodeInconsistent || len(o.staleFetch) != 0 {
		return fmt.Errorf("A-SC010-003 refresh order, live results or rejected stale reference differs")
	}
	return nil
}
func checkGCWorklists(o retentionObservation) error {
	if o.plan == nil || !o.unchanged || len(o.wantHost) == 0 || len(o.wantPrivate) == 0 || !slices.Equal(o.plan.HostPaths, o.wantHost) || !slices.Equal(o.plan.PrivatePaths, o.wantPrivate) || !slices.Equal(o.plan.Retained, []uint64{2}) || !slices.Equal(o.plan.Expired, []uint64{1}) {
		return fmt.Errorf("A-SC010-004 interval worklists differ from independent closures/inventory or planning wrote state")
	}
	for _, p := range o.plan.HostPaths {
		if p == "head.json" || slices.Contains(o.current, p) {
			return fmt.Errorf("A-SC010-004 current object scheduled for deletion: %s", p)
		}
	}
	return nil
}

type retentionWorld struct {
	repo, tmp     string
	store         *state.Store
	host          *retentionHost
	now, t0, t1   time.Time
	first, second *state.Snapshot
	plan          *build.Plan
	reader        *search.Engine
	fetch         *retentionFetch
	oldHits       []search.Result
	observation   retentionObservation
}

func (w *retentionWorld) close() error {
	var err error
	if w.host != nil {
		err = w.host.Close()
	}
	if w.tmp != "" {
		err = errors.Join(err, os.RemoveAll(w.tmp))
	}
	return err
}
func (w *retentionWorld) fixture(file string) (build.Change, error) {
	b, e := os.ReadFile(filepath.Join(w.repo, "testdata/fixtures/deletion", file))
	if e != nil {
		return build.Change{}, e
	}
	key := file[:len(file)-len(".html")]
	ex, e := analysis.ExtractHTML(key, b)
	if e != nil {
		return build.Change{}, e
	}
	return build.Change{Upsert: &build.Document{SourceKey: key, URL: "/" + key + ".html", Title: key, Extraction: ex}}, nil
}
func (w *retentionWorld) publish(changes []build.Change) error {
	c := context.Background()
	p, e := build.Prepare(c, w.store, build.ChangeSet{Changes: changes}, build.Options{Lineage: "retention", Config: state.Config{}})
	if e != nil {
		return e
	}
	r, e := publish.Publish(c, w.store, w.host, p, publish.Options{Verify: publish.VerifyCandidate, Now: func() time.Time { return w.now }})
	if e != nil {
		return e
	}
	if r == nil || !r.Verified || r.DryRun {
		return fmt.Errorf("retention publication lacks verified receipt")
	}
	if e = w.store.WithLock(c, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		return e
	}
	w.plan = p
	root, e := w.store.Root(c)
	if e != nil {
		return e
	}
	if root == nil || root.Pointer.Manifest != p.Pointer.Manifest {
		return fmt.Errorf("retention pointer was not committed")
	}
	b, e := w.host.Read(c, "head.json", format.MaxHeadSize)
	if e != nil {
		return e
	}
	if !bytes.Equal(b, p.Head) {
		return fmt.Errorf("retention hosted head was not promoted")
	}
	_, e = search.Verify(c, &retentionFetch{host: w.host})
	return e
}

// retentionClosure follows complete record references independently of GC's interval scan.
func retentionClosure(s *state.Store, manifest format.Descriptor, roots ...state.Root) (map[format.Digest]format.Descriptor, error) {
	c := context.Background()
	out := map[format.Digest]format.Descriptor{}
	type item struct {
		d       format.Descriptor
		private bool
	}
	queue := []item{}
	if manifest.Digest != "" {
		queue = append(queue, item{manifest, false})
	}
	for _, r := range roots {
		for _, e := range r.Entries {
			queue = append(queue, item{e.Child, true})
		}
	}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if _, ok := out[x.d.Digest]; ok {
			continue
		}
		out[x.d.Digest] = x.d
		b, e := s.Fetch(c, x.d)
		if e != nil {
			return nil, e
		}
		rec, e := format.DecodeRecord(b, x.d, format.Context{Private: x.private})
		if e != nil {
			return nil, e
		}
		if x.private {
			if n, ok := rec.(*format.Node); ok {
				for _, entry := range n.Entries {
					queue = append(queue, item{entry.Child, true})
				}
			}
		} else {
			refs, e := index.PublicReferences(rec)
			if e != nil {
				return nil, e
			}
			for _, d := range refs {
				queue = append(queue, item{d, false})
			}
		}
	}
	return out, nil
}
func snapshotClosure(s *state.Store, p *state.Snapshot) (map[format.Digest]format.Descriptor, error) {
	return retentionClosure(s, p.Pointer.Manifest, p.Pointer.Docs, p.Pointer.Keys, p.Pointer.URLs)
}
func (w *retentionWorld) retiredPaths() ([]string, error) {
	c := context.Background()
	b, e := w.store.Fetch(c, w.first.Pointer.Manifest)
	if e != nil {
		return nil, e
	}
	r, e := format.DecodeRecord(b, w.first.Pointer.Manifest, format.Context{})
	if e != nil {
		return nil, e
	}
	var root format.Root
	for _, p := range r.(*format.Manifest).Profiles {
		if p.Name == "en" {
			for _, f := range p.Fields {
				if f.Name == "body" {
					root = f.Terms
				}
			}
		}
	}
	entries := root.Entries
	termPath := ""
	for len(entries) > 0 {
		var d format.Descriptor
		for _, entry := range entries {
			if entry.Low.Text <= "dawn" && "dawn" <= entry.High.Text {
				d = entry.Child
				break
			}
		}
		if d.Digest == "" {
			return nil, fmt.Errorf("dawn has no canonical descriptor route")
		}
		b, e = w.store.Fetch(c, d)
		if e != nil {
			return nil, e
		}
		r, e = format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return nil, e
		}
		if n, ok := r.(*format.Node); ok {
			entries = n.Entries
			continue
		}
		leaf, ok := r.(*format.TermLeaf)
		if !ok {
			return nil, fmt.Errorf("dawn route ends outside terms")
		}
		found := false
		for _, row := range leaf.Terms {
			if row.Key == "dawn" {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("dawn route does not contain literal term")
		}
		termPath = d.Path()
		break
	}
	docs, e := retentionClosure(w.store, format.Descriptor{}, w.first.Pointer.Docs)
	if e != nil {
		return nil, e
	}
	fragment := ""
	for _, d := range docs {
		b, e = w.store.Fetch(c, d)
		if e != nil {
			return nil, e
		}
		r, e = format.DecodeRecord(b, d, format.Context{Private: true})
		if e != nil {
			return nil, e
		}
		if leaf, ok := r.(*format.DocLeaf); ok {
			for _, doc := range leaf.Docs {
				if doc.SourceKey == "a" {
					fragment = doc.Fragment.Path()
				}
			}
		}
	}
	if termPath == "" || fragment == "" {
		return nil, fmt.Errorf("missing retired term/fragment descriptor")
	}
	return []string{termPath, fragment}, nil
}
func (w *retentionWorld) pinned() error {
	base := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(base) {
		return fmt.Errorf("absolute TSURI_SCRATCH_DIR required")
	}
	tmp, e := os.MkdirTemp(base, "retention-")
	if e != nil {
		return e
	}
	w.tmp = tmp
	w.t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.now = w.t0
	w.store, e = state.Open(filepath.Join(tmp, "private"), filepath.Join(tmp, "public"))
	if e != nil {
		return e
	}
	h, e := publish.NewLocalHost(context.Background(), w.store.OutputDir(), publish.LocalHostOptions{})
	if e != nil {
		return e
	}
	w.host = &retentionHost{LocalHost: h}
	var changes []build.Change
	for _, file := range []string{"a.html", "b.html", "c.html"} {
		ch, e := w.fixture(file)
		if e != nil {
			return e
		}
		changes = append(changes, ch)
	}
	if e = w.publish(changes); e != nil {
		return e
	}
	w.first, e = w.store.Root(context.Background())
	if e != nil {
		return e
	}
	w.observation.removed, e = w.retiredPaths()
	if e != nil {
		return e
	}
	w.fetch = &retentionFetch{host: w.host}
	w.reader, e = search.OpenWith(context.Background(), w.fetch, search.Options{CacheBytes: -1, SnapshotLifetime: snapshotLifetime, Now: func() time.Time { return w.now }})
	return e
}
func (w *retentionWorld) remove() error {
	w.now = w.t0.Add(time.Minute)
	w.t1 = w.now
	w.host.puts = nil
	if e := w.publish([]build.Change{{Remove: "a"}}); e != nil {
		return e
	}
	var e error
	w.second, e = w.store.Root(context.Background())
	if e != nil {
		return e
	}
	w.observation.manifest = w.second.Pointer.Manifest.Path()
	w.observation.puts = slices.Clone(w.host.puts)
	for _, d := range w.plan.Public {
		w.observation.uploads = append(w.observation.uploads, d.Descriptor.Path())
	}
	for _, p := range w.observation.removed {
		found := false
		for _, d := range w.plan.Released {
			if d.Path() == p {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("retired path not privately released: %s", p)
		}
	}
	return nil
}
func (w *retentionWorld) lazy() error {
	w.now = w.t0.Add(5 * time.Minute)
	w.fetch.paths = nil
	c := context.Background()
	resp, e := w.reader.Query(c, search.Request{Text: "dawn", Profile: "en"})
	if e != nil {
		return e
	}
	w.oldHits = resp.Results
	for _, r := range resp.Results {
		d, _, e := w.reader.Data(c, r.Reference())
		if e != nil {
			return e
		}
		w.observation.oldURLs = append(w.observation.oldURLs, d.URL)
	}
	w.observation.oldFetch = slices.Clone(w.fetch.paths)
	return nil
}
func (w *retentionWorld) retained() error { return checkRetained(w.observation) }
func (w *retentionWorld) newTab() error {
	c := context.Background()
	f := &retentionFetch{host: w.host}
	reach, e := search.Verify(c, f)
	if e != nil {
		return e
	}
	w.observation.newReach = reach
	f = &retentionFetch{host: w.host}
	reader, e := search.Open(c, f)
	if e != nil {
		return e
	}
	resp, e := reader.Query(c, search.Request{Text: "dawn", Profile: "en"})
	if e != nil {
		return e
	}
	w.observation.newTotal = int(resp.Total)
	w.observation.newFetch = slices.Clone(f.paths)
	return checkNewSnapshot(w.observation)
}
func (w *retentionWorld) expires() error {
	w.now = w.t0.Add(snapshotLifetime + time.Second)
	return nil
}
func (w *retentionWorld) refreshes() error {
	c := context.Background()
	w.fetch.paths = nil
	resp, e := w.reader.Query(c, search.Request{Text: "marsh", Profile: "en"})
	if e != nil {
		return e
	}
	for _, r := range resp.Results {
		d, _, e := w.reader.Data(c, r.Reference())
		if e != nil {
			return e
		}
		w.observation.refreshedURLs = append(w.observation.refreshedURLs, d.URL)
	}
	slices.Sort(w.observation.refreshedURLs)
	w.observation.refreshLog = slices.Clone(w.fetch.paths)
	if len(w.oldHits) != 1 {
		return fmt.Errorf("A-SC010-003 missing old result")
	}
	w.fetch.paths = nil
	_, _, e = w.reader.Data(c, w.oldHits[0].Reference())
	w.observation.staleCode = search.CodeOf(e)
	w.observation.staleFetch = slices.Clone(w.fetch.paths)
	return checkRefresh(w.observation)
}
func (w *retentionWorld) gc() error {
	c := context.Background()
	opt := publish.GCOptions{Now: w.now, Retention: retentionWindow, SnapshotLifetime: snapshotLifetime, CacheGrace: cacheGrace}
	short := opt
	short.Retention = snapshotLifetime + cacheGrace
	if _, e := publish.PlanGC(c, w.store, short); state.CodeOf(e) != "invalid_retention" {
		return fmt.Errorf("A-SC010-004 invalid retention accepted: %v", e)
	}
	before, e := filterFiles(filepath.Join(w.tmp, "private"))
	if e != nil {
		return e
	}
	publicBefore, e := filterFiles(w.store.OutputDir())
	if e != nil {
		return e
	}
	p, e := publish.PlanGC(c, w.store, opt)
	if e != nil {
		return e
	}
	if len(p.HostPaths) != 0 || !slices.Equal(p.Retained, []uint64{1, 2}) {
		return fmt.Errorf("A-SC010-004 unexpired generation is not retained")
	}
	opt.Now = w.t1.Add(retentionWindow + time.Second)
	pin := opt
	pin.Retain = []format.Digest{w.first.Pointer.Manifest.Digest}
	p, e = publish.PlanGC(c, w.store, pin)
	if e != nil {
		return e
	}
	if len(p.HostPaths) != 0 || !slices.Equal(p.Retained, []uint64{1, 2}) {
		return fmt.Errorf("A-SC010-004 explicit pin lost generation 1")
	}
	old, e := snapshotClosure(w.store, w.first)
	if e != nil {
		return e
	}
	live, e := snapshotClosure(w.store, w.second)
	if e != nil {
		return e
	}
	bookkeeping, e := retentionClosure(w.store, format.Descriptor{}, w.second.Pointer.Intervals)
	if e != nil {
		return e
	}
	for digest, d := range old {
		if _, ok := live[digest]; !ok {
			w.observation.wantHost = append(w.observation.wantHost, d.Path())
		}
	}
	protected := map[format.Digest]bool{}
	for digest, d := range live {
		protected[digest] = true
		w.observation.current = append(w.observation.current, d.Path())
	}
	for digest := range bookkeeping {
		protected[digest] = true
	}
	inventory, e := w.store.Inventory(c)
	if e != nil {
		return e
	}
	for _, digest := range inventory {
		if !protected[digest] {
			w.observation.wantPrivate = append(w.observation.wantPrivate, "objects/"+string(digest)+".cbor.gz")
		}
	}
	slices.Sort(w.observation.wantHost)
	slices.Sort(w.observation.wantPrivate)
	p, e = publish.PlanGC(c, w.store, opt)
	if e != nil {
		return e
	}
	w.observation.plan = p
	after, e := filterFiles(filepath.Join(w.tmp, "private"))
	if e != nil {
		return e
	}
	publicAfter, e := filterFiles(w.store.OutputDir())
	if e != nil {
		return e
	}
	w.observation.unchanged = reflect.DeepEqual(before, after) && reflect.DeepEqual(publicBefore, publicAfter)
	if e = checkGCWorklists(w.observation); e != nil {
		return e
	}
	if e = publish.CollectGarbage(c, w.store, w.host, p); e != nil {
		return e
	}
	if !slices.Equal(w.host.deletes, p.HostPaths) {
		return fmt.Errorf("A-SC010-004 actual host deletions differ")
	}
	for _, path := range p.HostPaths {
		if _, e = os.Stat(filepath.Join(w.store.OutputDir(), filepath.FromSlash(path))); !os.IsNotExist(e) {
			return fmt.Errorf("A-SC010-004 obsolete host object survived: %s (%v)", path, e)
		}
	}
	for _, path := range p.PrivatePaths {
		if _, e = os.Stat(filepath.Join(w.tmp, "private", filepath.FromSlash(path))); !os.IsNotExist(e) {
			return fmt.Errorf("A-SC010-004 obsolete private object survived: %s (%v)", path, e)
		}
	}
	if _, e = search.Verify(c, &retentionFetch{host: w.host}); e != nil {
		return fmt.Errorf("A-SC010-004 live generation failed Verify: %w", e)
	}
	deletes := slices.Clone(w.host.deletes)
	if e = publish.CollectGarbage(c, w.store, w.host, p); e != nil || !slices.Equal(deletes, w.host.deletes) {
		return fmt.Errorf("A-SC010-004 completed retry was not idempotent: %v", e)
	}
	again, e := publish.PlanGC(c, w.store, opt)
	if e != nil {
		return e
	}
	if len(again.HostPaths) != 0 || !slices.Equal(again.Retained, []uint64{2}) {
		return fmt.Errorf("A-SC010-004 repeated planning deletes live objects")
	}
	return nil
}
func InitialiseRetention(ctx *godog.ScenarioContext, repo string) {
	w := &retentionWorld{repo: repo}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		*w = retentionWorld{repo: repo}
		return c, nil
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) { return c, w.close() })
	ctx.Step(`^an old tab pinned to a retained unexpired manifest$`, w.pinned)
	ctx.Step(`^a new manifest no longer references a removed segment$`, w.remove)
	ctx.Step(`^the old tab lazily requests a previously published object$`, w.lazy)
	ctx.Step(`^the retained object is still available without being republished$`, w.retained)
	ctx.Step(`^a new tab never selects that object through the new manifest$`, w.newTab)
	ctx.Step(`^the old snapshot expires$`, w.expires)
	ctx.Step(`^the client refreshes its manifest before further lazy requests$`, w.refreshes)
	ctx.Step(`^interval GC matches independent public and private closures, preserves retained snapshots and permits a completed retry$`, w.gc)
}
