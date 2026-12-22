package querydriver

import (
	"bytes"
	"context"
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

type retentionFetch struct {
	dir   string
	paths []string
}

func (f *retentionFetch) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	f.paths = append(f.paths, p)
	raw, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(p)))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("exceeds limit")
	}
	return raw, nil
}

type retentionObservation struct {
	oldURLs, oldFetch, removed, puts, uploads []string
	newTotal                                  int
	newReach, newFetch                        []string
	refreshedURLs, refreshLog, staleFetch     []string
	manifest                                  string
	staleCode                                 format.Code
	plan                                      *publish.GCPlan
	wantHost, current                         []string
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
	if o.plan == nil || !o.unchanged || len(o.wantHost) == 0 || !slices.Equal(o.plan.UnreferencedPaths, o.wantHost) || !slices.Equal(o.plan.Retained, []uint64{2}) || !slices.Equal(o.plan.Expired, []uint64{1}) {
		return fmt.Errorf("A-SC010-004 GC worklists differ from independent closures or dry-run wrote state")
	}
	for _, p := range o.plan.UnreferencedPaths {
		if p == "head.json" || slices.Contains(o.current, p) {
			return fmt.Errorf("A-SC010-004 current object scheduled for deletion: %s", p)
		}
	}
	return nil
}

type retentionWorld struct {
	repo, tmp     string
	store         *state.Store
	now, t0, t1   time.Time
	first, second *state.Snapshot
	plan          *build.Plan
	lastPuts      []string
	lastStaged    []string
	reader        *search.Engine
	fetch         *retentionFetch
	oldHits       []search.Result
	observation   retentionObservation
}

func (w *retentionWorld) close() error {
	if w.tmp != "" {
		return os.RemoveAll(w.tmp)
	}
	return nil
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

func fetchStagingOrPublic(s *state.Store, d format.Descriptor) ([]byte, error) {
	stageFile := filepath.Join(s.Dir(), "staging", filepath.FromSlash(d.Path()))
	if b, err := os.ReadFile(stageFile); err == nil {
		return b, nil
	}
	return s.FetchPublic(context.Background(), d)
}

func publicClosureOf(s *state.Store, manifest format.Descriptor) (map[format.Digest]format.Descriptor, error) {
	out := map[format.Digest]format.Descriptor{}
	queue := []format.Descriptor{}
	if manifest.Digest != "" {
		queue = append(queue, manifest)
	}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if _, ok := out[d.Digest]; ok {
			continue
		}
		out[d.Digest] = d
		b, e := fetchStagingOrPublic(s, d)
		if e != nil {
			return nil, e
		}
		rec, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return nil, e
		}
		refs, e := index.PublicReferences(rec)
		if e != nil {
			return nil, e
		}
		queue = append(queue, refs...)
	}
	return out, nil
}

func rootClosureOf(s *state.Store, root format.Root) (map[format.Digest]format.Descriptor, error) {
	out := map[format.Digest]format.Descriptor{}
	var walk func([]format.Entry) error
	walk = func(entries []format.Entry) error {
		for _, ent := range entries {
			d := ent.Child
			if _, ok := out[d.Digest]; ok {
				continue
			}
			out[d.Digest] = d
			b, e := fetchStagingOrPublic(s, d)
			if e != nil {
				return e
			}
			r, e := format.DecodeRecord(b, d, format.Context{})
			if e != nil {
				return e
			}
			if n, ok := r.(*format.Node); ok {
				if e := walk(n.Entries); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return out, walk(root.Entries)
}

func (w *retentionWorld) publish(changes []build.Change) error {
	c := context.Background()
	before, _ := filterFiles(w.store.IndexDir())
	p, e := build.Prepare(c, w.store, build.ChangeSet{Changes: changes}, build.Options{IndexDir: w.store.IndexDir(), Lineage: "retention", Config: state.Config{}})
	if e != nil {
		return e
	}
	w.lastStaged = nil
	if entries, re := os.ReadDir(filepath.Join(w.store.Dir(), "staging", "objects")); re == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				w.lastStaged = append(w.lastStaged, "objects/"+ent.Name())
			}
		}
	}
	r, e := publish.Publish(c, w.store, p, publish.Options{Now: func() time.Time { return w.now }})
	if e != nil || r == nil {
		return fmt.Errorf("retention publication failed: %w", e)
	}
	w.plan = p
	after, e := filterFiles(w.store.IndexDir())
	if e != nil {
		return e
	}
	w.lastPuts = nil
	for rel, raw := range after {
		if rel == "head.json" {
			continue
		}
		if prev, ok := before[rel]; !ok || !bytes.Equal(prev, raw) {
			w.lastPuts = append(w.lastPuts, rel)
		}
	}
	slices.Sort(w.lastPuts)
	_, e = search.Verify(c, &retentionFetch{dir: w.store.IndexDir()})
	return e
}

func (w *retentionWorld) retiredPaths() ([]string, error) {
	c := context.Background()
	b, e := w.store.FetchPublic(c, w.first.Pointer.Manifest)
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
			pb, pe := w.store.FetchPublic(c, p.Index)
			if pe != nil {
				return nil, pe
			}
			pr, pe := format.DecodeRecord(pb, p.Index, format.Context{Profile: p.Name})
			if pe != nil {
				return nil, pe
			}
			root = pr.(*format.ProfileIndex).Terms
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
		b, e = w.store.FetchPublic(c, d)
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
	recs, e := w.store.ReadRecords(c)
	if e != nil {
		return nil, e
	}
	fragment := ""
	for _, doc := range recs {
		if doc.SourceKey == "a" {
			fragment = doc.Fragment.Path()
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
	w.fetch = &retentionFetch{dir: w.store.IndexDir()}
	w.reader, e = search.OpenWith(context.Background(), w.fetch, search.Options{CacheBytes: -1, SnapshotLifetime: snapshotLifetime, Now: func() time.Time { return w.now }})
	return e
}

func (w *retentionWorld) remove() error {
	w.now = w.t0.Add(time.Minute)
	w.t1 = w.now
	if e := w.publish([]build.Change{{Remove: "a"}}); e != nil {
		return e
	}
	var e error
	w.second, e = w.store.Root(context.Background())
	if e != nil {
		return e
	}
	w.observation.manifest = w.second.Pointer.Manifest.Path()
	w.observation.puts = slices.Clone(w.lastPuts)
	w.observation.uploads = slices.Clone(w.lastStaged)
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
	f := &retentionFetch{dir: w.store.IndexDir()}
	reach, e := search.Verify(c, f)
	if e != nil {
		return e
	}
	w.observation.newReach = reach
	f = &retentionFetch{dir: w.store.IndexDir()}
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
	if _, e := publish.GC(c, w.store, publish.GCOptions{KeepGenerations: -1}); state.CodeOf(e) != state.CodeInvalidPlan {
		return fmt.Errorf("A-SC010-004 negative KeepGenerations accepted: %v", e)
	}
	before, e := filterFiles(filepath.Join(w.tmp, "private"))
	if e != nil {
		return e
	}
	publicBefore, e := filterFiles(w.store.IndexDir())
	if e != nil {
		return e
	}
	// Default KeepGenerations=2 retains both generation 1 and generation 2!
	both, e := publish.GC(c, w.store, publish.GCOptions{KeepGenerations: 2, Apply: false})
	if e != nil || len(both.UnreferencedPaths) != 0 || !slices.Equal(both.Retained, []uint64{1, 2}) {
		return fmt.Errorf("A-SC010-004 default KeepGenerations=2 did not retain previous generation: %+v %v", both, e)
	}
	// Pinning generation 1 while requesting KeepGenerations=1 also retains both!
	pinned, e := publish.GC(c, w.store, publish.GCOptions{KeepGenerations: 1, Retain: []format.Digest{w.first.Pointer.Manifest.Digest}, Apply: false})
	if e != nil || len(pinned.UnreferencedPaths) != 0 || !slices.Equal(pinned.Retained, []uint64{1, 2}) {
		return fmt.Errorf("A-SC010-004 explicit pin lost generation 1: %+v %v", pinned, e)
	}
	// KeepGenerations=1 expires generation 1 and collects its unreferenced closure.
	old, e := publicClosureOf(w.store, w.first.Pointer.Manifest)
	if e != nil {
		return e
	}
	live, e := publicClosureOf(w.store, w.second.Pointer.Manifest)
	if e != nil {
		return e
	}
	for digest, d := range old {
		if _, ok := live[digest]; !ok {
			w.observation.wantHost = append(w.observation.wantHost, d.Path())
		}
	}
	for _, d := range live {
		w.observation.current = append(w.observation.current, d.Path())
	}
	slices.Sort(w.observation.wantHost)
	p, e := publish.GC(c, w.store, publish.GCOptions{KeepGenerations: 1, Apply: false})
	if e != nil {
		return e
	}
	w.observation.plan = p
	after, e := filterFiles(filepath.Join(w.tmp, "private"))
	if e != nil {
		return e
	}
	publicAfter, e := filterFiles(w.store.IndexDir())
	if e != nil {
		return e
	}
	w.observation.unchanged = reflect.DeepEqual(before, after) && reflect.DeepEqual(publicBefore, publicAfter)
	if e = checkGCWorklists(w.observation); e != nil {
		return e
	}
	if _, e = publish.GC(c, w.store, publish.GCOptions{KeepGenerations: 1, Apply: true}); e != nil {
		return e
	}
	for _, path := range p.UnreferencedPaths {
		if _, e = os.Stat(filepath.Join(w.store.IndexDir(), filepath.FromSlash(path))); !os.IsNotExist(e) {
			return fmt.Errorf("A-SC010-004 obsolete public object survived: %s (%v)", path, e)
		}
	}
	if _, e = search.Verify(c, &retentionFetch{dir: w.store.IndexDir()}); e != nil {
		return fmt.Errorf("A-SC010-004 live generation failed Verify: %w", e)
	}
	again, e := publish.GC(c, w.store, publish.GCOptions{KeepGenerations: 1, Apply: true})
	if e != nil || len(again.UnreferencedPaths) != 0 || !slices.Equal(again.Retained, []uint64{2}) {
		return fmt.Errorf("A-SC010-004 repeated GC was not idempotent: %+v %v", again, e)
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
	ctx.Step(`^manifest-walk GC keeps the configured last N generations and deletes only unreferenced objects$`, w.gc)
}
