//go:build bdd

package bdd

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func urlsOf(rs []search.Result) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.URL)
	}
	return out
}

// logFetcher records every fetched path in order.
type logFetcher struct {
	f   search.Fetcher
	log []string
}

func (l *logFetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	l.log = append(l.log, p)
	return l.f.Fetch(ctx, p, limit)
}

func (l *logFetcher) fetched(p string) bool { return slices.Contains(l.log, p) }

type filterJSON struct {
	Field string   `json:"field"`
	Any   []string `json:"any"`
	All   []string `json:"all"`
	None  []string `json:"none"`
}

type sortJSON struct {
	Field      string `json:"field"`
	Descending bool   `json:"descending"`
}

type queryJSON struct {
	ID           string                    `json:"id"`
	Kind         string                    `json:"kind"`
	Profile      string                    `json:"profile"`
	Text         string                    `json:"text"`
	Filters      []filterJSON              `json:"filters"`
	Sort         *sortJSON                 `json:"sort"`
	Ordered      bool                      `json:"ordered"`
	Facets       bool                      `json:"facets"`
	Before       []string                  `json:"before"`
	After        []string                  `json:"after"`
	FacetsBefore map[string]map[string]int `json:"facets_before"`
	FacetsAfter  map[string]map[string]int `json:"facets_after"`
}

func (q queryJSON) request(profile string) search.Request {
	r := search.Request{Text: q.Text, Profile: profile, Facets: q.Facets}
	if q.Profile != "" {
		r.Profile = q.Profile
	}
	for _, f := range q.Filters {
		r.Filters = append(r.Filters, search.Filter{Field: f.Field, Any: f.Any, All: f.All, None: f.None})
	}
	if q.Sort != nil {
		r.Sort = &search.Sort{Field: q.Sort.Field, Descending: q.Sort.Descending}
	}
	return r
}

type deletionExpected struct {
	Schema     string   `json:"schema"`
	Profile    string   `json:"profile"`
	Pages      []string `json:"pages"`
	Removed    string   `json:"removed"`
	OnlyTerm   string   `json:"only_term"`
	SharedTerm string   `json:"shared_term"`
	Filter     struct {
		Field string `json:"field"`
		Value string `json:"value"`
	} `json:"filter"`
	Requests           []queryJSON               `json:"requests"`
	FilterValuesBefore map[string]map[string]int `json:"filter_values_before"`
	FilterValuesAfter  map[string]map[string]int `json:"filter_values_after"`
}

type sequenceJSON struct {
	Schema string `json:"schema"`
	Steps  []struct {
		Name   string   `json:"name"`
		Upsert []string `json:"upsert"`
		Remove []string `json:"remove"`
	} `json:"steps"`
	Final []string `json:"final"`
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type gcSite struct {
	store state.DirStore
	host  *faultHost
}

type deletionWorld struct {
	root  string
	tmp   string
	clock *clock
	exp   deletionExpected
	site  gcSite
	// parent and candidate states and the removal plan
	parent *state.State
	plan   *build.Plan
	sink   build.MemorySink
	// readers
	rec    *logFetcher
	engine *search.Engine
	// SC-010
	gen1     *build.Plan
	t0, t1   time.Time
	old      *search.Engine
	oldRec   *logFetcher
	oldHits  []search.Result
	removedP []string // the removed document's segment and fragment paths
	// SC-011
	seq     sequenceJSON
	incr    gcSite
	full    gcSite
	incrEng *search.Engine
	fullEng *search.Engine
	queries []queryJSON
	incrPub *state.State
	fullPub *state.State
}

func (w *deletionWorld) fixture(dir, file string) (build.Change, error) {
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", dir, file))
	if err != nil {
		return build.Change{}, err
	}
	key := strings.SplitN(strings.TrimSuffix(file, ".html"), "-", 2)[0]
	e, err := analysis.ExtractHTML(key, b)
	if err != nil {
		return build.Change{}, err
	}
	return build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key + ".html", Title: key, Extraction: e}}, nil
}

func (w *deletionWorld) newGCSite(name string) (gcSite, error) {
	dir, err := os.MkdirTemp(w.tmp, name+"-")
	if err != nil {
		return gcSite{}, err
	}
	return gcSite{store: state.DirStore{Dir: filepath.Join(dir, "private")}, host: &faultHost{LocalHost: &publish.LocalHost{Dir: filepath.Join(dir, "public")}}}, nil
}

func (w *deletionWorld) prepare(s gcSite, lineage string, changes []build.Change) (*build.Plan, build.MemorySink, error) {
	sink := build.MemorySink{}
	plan, err := build.PrepareStore(context.Background(), s.store, lineage, smallLeaves, changes, sink)
	return plan, sink, err
}

func (w *deletionWorld) publish(s gcSite, plan *build.Plan, sink build.MemorySink) error {
	r, _, err := publish.Publish(context.Background(), s.store, s.host, plan, sink, publish.Options{Now: w.clock.now})
	if err != nil {
		return err
	}
	return s.store.Commit(r)
}

func (w *deletionWorld) apply(s gcSite, lineage, dir string, files []string, removals []string) (*build.Plan, error) {
	var changes []build.Change
	for _, f := range files {
		c, err := w.fixture(dir, f)
		if err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	for _, k := range removals {
		changes = append(changes, build.Change{Remove: k})
	}
	plan, sink, err := w.prepare(s, lineage, changes)
	if err != nil {
		return nil, err
	}
	return plan, w.publish(s, plan, sink)
}

func (w *deletionWorld) read(s gcSite, d format.Descriptor) (format.Record, error) {
	b, err := s.host.Get(context.Background(), d.Path(), int64(d.StoredSize))
	if err != nil {
		return nil, err
	}
	return format.DecodeRecord(d, b)
}

// covering returns the entry whose range holds key, if any.
func covering(entries map[string]format.DirEntry, key string) (format.DirEntry, bool) {
	for _, e := range entries {
		if e.Low <= key && key <= e.High {
			return e, true
		}
	}
	return format.DirEntry{}, false
}

func postingsDocs(rec format.Record, key string, load func(format.Descriptor) (format.Record, error)) ([]uint32, int, error) {
	var ids []uint32
	keys := map[string]bool{}
	var walk func(format.Record) error
	walk = func(rec format.Record) error {
		switch r := rec.(type) {
		case *format.PostingsRoot:
			child, err := load(r.Blocks.Descriptor())
			if err != nil {
				return err
			}
			return walk(child)
		case *format.Directory:
			for _, e := range r.Entries {
				child, err := load(e.Descriptor())
				if err != nil {
					return err
				}
				if err := walk(child); err != nil {
					return err
				}
			}
		case *format.PostingsLeaf:
			for _, t := range r.Terms {
				keys[t.Key] = true
				if t.Key == key {
					for _, o := range t.Occurrences() {
						if !slices.Contains(ids, o.DocID) {
							ids = append(ids, o.DocID)
						}
					}
				}
			}
		default:
			return fmt.Errorf("unexpected postings dependency %T", rec)
		}
		return nil
	}
	if err := walk(rec); err != nil {
		return nil, 0, err
	}
	return ids, len(keys), nil
}

func filterDocs(rec format.Record, key string) []uint32 {
	for _, m := range rec.(*format.FilterLeaf).Memberships {
		if m.Key() == key {
			return m.IDs()
		}
	}
	return nil
}

func sameURLs(got, want []string, ordered bool) bool {
	if want == nil {
		want = []string{}
	}
	if !ordered {
		got, want = slices.Clone(got), slices.Clone(want)
		sort.Strings(got)
		sort.Strings(want)
	}
	return slices.Equal(got, want)
}

func (w *deletionWorld) open(s gcSite) (*search.Engine, *logFetcher, error) {
	rec := &logFetcher{f: publish.Fetcher(s.host)}
	e, err := search.Open(context.Background(), rec)
	return e, rec, err
}

// checkRequests runs the reviewed requests against e for the given phase.
func (w *deletionWorld) checkRequests(e *search.Engine, after bool) []string {
	var bad []string
	for _, q := range w.exp.Requests {
		want, facets := q.Before, q.FacetsBefore
		if after {
			want, facets = q.After, q.FacetsAfter
		}
		resp, err := e.Query(context.Background(), q.request(w.exp.Profile))
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", q.ID, err))
			continue
		}
		for i := range resp.Results {
			resolved, err := e.ResolveReference(context.Background(), resp.Results[i].Reference())
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s lazy data: %v", q.ID, err))
				continue
			}
			resp.Results[i].URL = resolved.URL
		}
		if got := urlsOf(resp.Results); !sameURLs(got, want, q.Ordered) {
			bad = append(bad, fmt.Sprintf("%s (%s): got %v, want %v", q.ID, q.Kind, got, want))
		}
		if q.Facets && !reflect.DeepEqual(resp.Facets, facets) {
			bad = append(bad, fmt.Sprintf("%s facets: got %v, want %v", q.ID, resp.Facets, facets))
		}
	}
	want := w.exp.FilterValuesBefore
	if after {
		want = w.exp.FilterValuesAfter
	}
	if got, err := e.FilterValues(context.Background(), w.exp.Profile); err != nil || !reflect.DeepEqual(got, want) {
		bad = append(bad, fmt.Sprintf("filter values: got %v (%v), want %v", got, err, want))
	}
	return bad
}

// SC-009

func (w *deletionWorld) aloneInLeaf(doc string) error {
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "deletion", "expected.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &w.exp); err != nil {
		return err
	}
	if w.exp.Removed != doc {
		return fmt.Errorf("the fixture removes %q, not %q", w.exp.Removed, doc)
	}
	if w.site, err = w.newGCSite("sc009"); err != nil {
		return err
	}
	var files []string
	for _, p := range w.exp.Pages {
		files = append(files, p+".html")
	}
	if _, err := w.apply(w.site, "deletion-fixture", "deletion", files, nil); err != nil {
		return err
	}
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	w.parent = pub
	entry, ok := covering(pub.Postings[w.exp.Profile], w.exp.OnlyTerm)
	if !ok {
		return fmt.Errorf("no leaf holds %q", w.exp.OnlyTerm)
	}
	rec, err := w.read(w.site, entry.Descriptor())
	if err != nil {
		return err
	}
	docs, terms, err := postingsDocs(rec, w.exp.OnlyTerm, func(d format.Descriptor) (format.Record, error) { return w.read(w.site, d) })
	if err != nil {
		return err
	}
	if terms != 1 || !slices.Equal(docs, []uint32{pub.IDs[doc]}) {
		return fmt.Errorf("the %q leaf holds %d terms and documents %v", w.exp.OnlyTerm, terms, docs)
	}
	e, _, err := w.open(w.site)
	if err != nil {
		return err
	}
	if bad := w.checkRequests(e, false); len(bad) > 0 {
		return fmt.Errorf("before the removal: %s", strings.Join(bad, "; "))
	}
	return nil
}

func (w *deletionWorld) sharedLeaves(doc string) error {
	id := w.parent.IDs[doc]
	entry, ok := covering(w.parent.Postings[w.exp.Profile], w.exp.SharedTerm)
	if !ok {
		return fmt.Errorf("no leaf holds %q", w.exp.SharedTerm)
	}
	rec, err := w.read(w.site, entry.Descriptor())
	if err != nil {
		return err
	}
	docs, _, err := postingsDocs(rec, w.exp.SharedTerm, func(d format.Descriptor) (format.Record, error) { return w.read(w.site, d) })
	if err != nil {
		return err
	}
	if len(docs) < 2 || !slices.Contains(docs, id) {
		return fmt.Errorf("%q is not shared by %q: %v", w.exp.SharedTerm, doc, docs)
	}
	key := format.FilterKey(w.exp.Filter.Field, w.exp.Filter.Value)
	fe, ok := covering(w.parent.Filters[w.exp.Profile], key)
	if !ok {
		return fmt.Errorf("no filter leaf holds %q", key)
	}
	frec, err := w.read(w.site, fe.Descriptor())
	if err != nil {
		return err
	}
	if docs := filterDocs(frec, key); len(docs) < 2 || !slices.Contains(docs, id) {
		return fmt.Errorf("filter %q is not shared by %q: %v", key, doc, docs)
	}
	return nil
}

func (w *deletionWorld) removeAndPrepare(doc string) (err error) {
	w.plan, w.sink, err = w.prepare(w.site, "deletion-fixture", []build.Change{{Remove: doc}})
	return err
}

// A-SC009-001
func (w *deletionWorld) emptyLeafOmitted() error {
	old, _ := covering(w.parent.Postings[w.exp.Profile], w.exp.OnlyTerm)
	c := w.plan.Candidate
	if e, ok := covering(c.Postings[w.exp.Profile], w.exp.OnlyTerm); ok {
		return fmt.Errorf("A-SC009-001 the candidate still has a leaf %q–%q for %q", e.Low, e.High, w.exp.OnlyTerm)
	}
	p := old.Descriptor().Path()
	if _, ok := c.Inventory[p]; ok || !slices.Contains(w.plan.Obsolete, p) {
		return fmt.Errorf("A-SC009-001 the old %q leaf %s is referenced or not obsolete", w.exp.OnlyTerm, p)
	}
	return nil
}

// A-SC009-002
func (w *deletionWorld) nothingEmptyStaged() error {
	var bad []string
	uploaded := map[string]bool{}
	for _, u := range w.plan.Uploads {
		uploaded[u.Path] = true
		if _, ok := w.plan.Candidate.Inventory[u.Path]; !ok {
			bad = append(bad, "unreferenced upload "+u.Path)
		}
	}
	for p := range w.sink {
		if !uploaded[p] && !slices.Contains(w.plan.Reused, p) {
			bad = append(bad, "staged but not uploaded "+p)
		}
	}
	c := w.plan.Candidate
	var entries []format.DirEntry
	for _, m := range c.Postings {
		for _, e := range m {
			entries = append(entries, e)
		}
	}
	for _, m := range c.Filters {
		for _, e := range m {
			entries = append(entries, e)
		}
	}
	for _, e := range c.DocValues {
		entries = append(entries, e)
	}
	for _, e := range entries {
		d := e.Descriptor()
		b, ok := w.sink[d.Path()]
		if !ok {
			continue
		}
		rec, err := format.DecodeRecord(d, b)
		if err != nil {
			return err
		}
		empty := false
		switch r := rec.(type) {
		case *format.PostingsLeaf:
			empty = len(r.Terms) == 0
		case *format.FilterLeaf:
			empty = len(r.Memberships) == 0
			for _, m := range r.Memberships {
				empty = empty || len(m.Docs) == 0
			}
		case *format.DocValues:
			empty = len(r.Docs) == 0
		}
		if empty {
			bad = append(bad, "empty leaf "+d.Path())
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC009-002 %s", strings.Join(bad, "; "))
	}
	return nil
}

// A-SC009-003
func (w *deletionWorld) sharedReplaced(doc string) error {
	id := w.parent.IDs[doc]
	c := w.plan.Candidate
	key := format.FilterKey(w.exp.Filter.Field, w.exp.Filter.Value)
	type pair struct {
		old, new map[string]format.DirEntry
		key      string
		docs     func(format.Record, string) ([]uint32, error)
	}
	load := func(d format.Descriptor) (format.Record, error) {
		b, ok := w.sink[d.Path()]
		if !ok {
			return w.read(w.site, d)
		}
		return format.DecodeRecord(d, b)
	}
	pdocs := func(r format.Record, k string) ([]uint32, error) {
		ids, _, err := postingsDocs(r, k, load)
		return ids, err
	}
	fdocs := func(r format.Record, k string) ([]uint32, error) { return filterDocs(r, k), nil }
	for _, p := range []pair{
		{w.parent.Postings[w.exp.Profile], c.Postings[w.exp.Profile], w.exp.SharedTerm, pdocs},
		{w.parent.Filters[w.exp.Profile], c.Filters[w.exp.Profile], key, fdocs},
	} {
		oe, _ := covering(p.old, p.key)
		ne, ok := covering(p.new, p.key)
		if !ok {
			return fmt.Errorf("A-SC009-003 the candidate has no leaf for %q", p.key)
		}
		if ne.Digest == oe.Digest || !slices.Contains(w.plan.Obsolete, oe.Descriptor().Path()) {
			return fmt.Errorf("A-SC009-003 the leaf for %q was not replaced", p.key)
		}
		rec, err := format.DecodeRecord(ne.Descriptor(), w.sink[ne.Descriptor().Path()])
		if err != nil {
			return fmt.Errorf("A-SC009-003 %q: %v", p.key, err)
		}
		docs, err := p.docs(rec, p.key)
		if err != nil {
			return err
		}
		if len(docs) == 0 || slices.Contains(docs, id) {
			return fmt.Errorf("A-SC009-003 the new leaf for %q holds %v", p.key, docs)
		}
	}
	return nil
}

func (w *deletionWorld) searchNew() (err error) {
	if err := w.publish(w.site, w.plan, w.sink); err != nil {
		return err
	}
	w.engine, w.rec, err = w.open(w.site)
	return err
}

// A-SC009-004
func (w *deletionWorld) contributesNothing(string) error {
	if bad := w.checkRequests(w.engine, true); len(bad) > 0 {
		return fmt.Errorf("A-SC009-004 %s", strings.Join(bad, "; "))
	}
	return nil
}

// A-SC009-005
func (w *deletionWorld) noObsoleteFragment() error {
	frag := w.parent.Docs[w.parent.IDs[w.exp.Removed]].Fragment.Path()
	for _, q := range w.exp.Requests {
		resp, err := w.engine.Query(context.Background(), q.request(w.exp.Profile))
		if err != nil {
			return fmt.Errorf("A-SC009-005 %s: %v", q.ID, err)
		}
		for _, r := range resp.Results {
			f, err := w.engine.Fragment(context.Background(), r)
			if err != nil {
				return fmt.Errorf("A-SC009-005 %s %s: %v", q.ID, r.URL, err)
			}
			if f.URL == "/"+w.exp.Removed+".html" {
				return fmt.Errorf("A-SC009-005 %s returned the removed document's fragment", q.ID)
			}
		}
	}
	if w.rec.fetched(frag) {
		return fmt.Errorf("A-SC009-005 the obsolete fragment %s was fetched", frag)
	}
	return nil
}

// A-SC009-006
func (w *deletionWorld) obsoleteOnlyPrivate() error {
	if len(w.plan.Obsolete) == 0 {
		return fmt.Errorf("A-SC009-006 the plan lists no obsolete paths")
	}
	paths, err := search.Verify(context.Background(), publish.Fetcher(w.site.host))
	if err != nil {
		return fmt.Errorf("A-SC009-006 %v", err)
	}
	m, err := w.site.host.Get(context.Background(), w.plan.Manifest.Path, format.MaxManifestSize)
	if err != nil {
		return err
	}
	for _, p := range w.plan.Obsolete {
		digest := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		if slices.Contains(paths, p) || strings.Contains(string(m), digest) || strings.Contains(string(w.plan.Head), digest) {
			return fmt.Errorf("A-SC009-006 obsolete %s is reachable from the published generation", p)
		}
		if _, err := os.Stat(filepath.Join(w.site.host.Dir, filepath.FromSlash(p))); err != nil {
			return fmt.Errorf("A-SC009-006 obsolete %s was deleted during publication: %v", p, err)
		}
	}
	return nil
}

// SC-010

const (
	lifetime  = 10 * time.Minute
	grace     = 5 * time.Minute
	retention = 30 * time.Minute
)

func (w *deletionWorld) pinnedOldTab() (err error) {
	if w.site, err = w.newGCSite("sc010"); err != nil {
		return err
	}
	w.t0 = w.clock.t
	if w.gen1, err = w.apply(w.site, "retention-fixture", "deletion", []string{"a.html", "b.html", "c.html"}, nil); err != nil {
		return err
	}
	if w.parent, _, err = w.site.store.Published(); err != nil {
		return err
	}
	w.oldRec = &logFetcher{f: publish.Fetcher(w.site.host)}
	w.old, err = search.OpenWith(context.Background(), w.oldRec, search.Options{SnapshotLifetime: lifetime, Now: w.clock.now})
	return err
}

func (w *deletionWorld) newManifestWithoutSegment() (err error) {
	w.clock.t = w.t0.Add(time.Minute)
	w.t1 = w.clock.t
	w.site.host.ops = nil
	if w.plan, err = w.apply(w.site, "retention-fixture", "deletion", nil, []string{"a"}); err != nil {
		return err
	}
	leaf, ok := covering(w.parent.Postings["en"], "dawn")
	if !ok {
		return fmt.Errorf("no leaf holds %q", "dawn")
	}
	w.removedP = []string{leaf.Descriptor().Path(), w.parent.Docs[w.parent.IDs["a"]].Fragment.Path()}
	for _, p := range w.removedP {
		if !slices.Contains(w.plan.Obsolete, p) {
			return fmt.Errorf("%s is not obsolete in generation 2", p)
		}
	}
	return nil
}

func (w *deletionWorld) oldTabLazyRequest() (err error) {
	w.clock.t = w.t0.Add(5 * time.Minute)
	w.oldHits, err = w.old.Search(context.Background(), "dawn", "en")
	if err != nil {
		return err
	}
	for i, r := range w.oldHits {
		resolved, err := w.old.ResolveReference(context.Background(), r.Reference())
		if err != nil {
			return err
		}
		w.oldHits[i].URL = resolved.URL
		if _, err := w.old.Fragment(context.Background(), r); err != nil {
			return err
		}
	}
	return nil
}

// A-SC010-001
func (w *deletionWorld) retainedAvailable() error {
	if !slices.Contains(w.site.host.ops, "put "+w.plan.Manifest.Path) {
		return fmt.Errorf("A-SC010-001 candidate publication writes were not observed")
	}
	if got := urlsOf(w.oldHits); !slices.Equal(got, []string{"/a.html"}) {
		return fmt.Errorf("A-SC010-001 the old tab found %v", got)
	}
	for _, p := range w.removedP {
		if !w.oldRec.fetched(p) {
			return fmt.Errorf("A-SC010-001 the old tab did not load %s", p)
		}
		if slices.Contains(w.site.host.ops, "put "+p) {
			return fmt.Errorf("A-SC010-001 generation 2 wrote retained object %s", p)
		}
		for _, u := range w.plan.Uploads {
			if u.Path == p {
				return fmt.Errorf("A-SC010-001 generation 2 republished %s", p)
			}
		}
	}
	return nil
}

// A-SC010-002
func (w *deletionWorld) newTabNeverSelects() error {
	paths, err := search.Verify(context.Background(), publish.Fetcher(w.site.host))
	if err != nil {
		return fmt.Errorf("A-SC010-002 %v", err)
	}
	e, rec, err := w.open(w.site)
	if err != nil {
		return fmt.Errorf("A-SC010-002 %v", err)
	}
	rs, err := e.Search(context.Background(), "dawn", "en")
	if err != nil || len(rs) > 0 {
		return fmt.Errorf("A-SC010-002 a new tab found %v (%v)", urlsOf(rs), err)
	}
	for _, p := range w.removedP {
		if slices.Contains(paths, p) || rec.fetched(p) {
			return fmt.Errorf("A-SC010-002 generation 2 reaches %s", p)
		}
	}
	return nil
}

func (w *deletionWorld) oldSnapshotExpires() error {
	w.clock.t = w.t0.Add(lifetime + time.Second)
	return nil
}

// A-SC010-003
func (w *deletionWorld) refreshesFirst() error {
	w.oldRec.log = nil
	rs, err := w.old.Search(context.Background(), "marsh", "en")
	if err != nil {
		return fmt.Errorf("A-SC010-003 %v", err)
	}
	for i := range rs {
		resolved, err := w.old.ResolveReference(context.Background(), rs[i].Reference())
		if err != nil {
			return err
		}
		rs[i].URL = resolved.URL
	}
	if got := urlsOf(rs); !sameURLs(got, []string{"/b.html", "/c.html"}, false) {
		return fmt.Errorf("A-SC010-003 after expiry the old tab found %v", got)
	}
	log := w.oldRec.log
	if len(log) < 2 || log[0] != "head.json" || log[1] != w.plan.Manifest.Path {
		return fmt.Errorf("A-SC010-003 the first requests after expiry were %v, want head.json then %s", log, w.plan.Manifest.Path)
	}
	w.oldRec.log = nil
	_, err = w.old.Fragment(context.Background(), w.oldHits[0])
	if search.CodeOf(err) != search.CodeStaleResult {
		return fmt.Errorf("A-SC010-003 an old result's fragment gave %v, want %s", err, search.CodeStaleResult)
	}
	for _, p := range w.oldRec.log {
		if p != "head.json" && p != w.plan.Manifest.Path {
			return fmt.Errorf("A-SC010-003 a stale fragment request fetched %s", p)
		}
	}
	return nil
}

// A-SC010-004
func (w *deletionWorld) gcKeepsRetained() error {
	opt := publish.GCOptions{Now: w.clock.t, Retention: retention, SnapshotLifetime: lifetime, CacheGrace: grace}
	short := opt
	short.Retention = lifetime + grace
	if _, err := publish.PlanGC(w.site.store, short); publish.CodeOf(err) != publish.CodeInvalidRetention {
		return fmt.Errorf("A-SC010-004 a retention of lifetime plus grace gave %v, want %s", err, publish.CodeInvalidRetention)
	}
	p, err := publish.PlanGC(w.site.store, opt)
	if err != nil {
		return fmt.Errorf("A-SC010-004 %v", err)
	}
	if len(p.Delete) > 0 || !slices.Equal(p.Retained, []uint64{1, 2}) {
		return fmt.Errorf("A-SC010-004 within retention the plan deletes %v and retains %v", p.Delete, p.Retained)
	}
	opt.Now = w.t1.Add(retention + time.Second)
	pinned := opt
	pinned.Retain = []format.FileRef{w.gen1.Manifest}
	if p, err := publish.PlanGC(w.site.store, pinned); err != nil || len(p.Delete) > 0 {
		return fmt.Errorf("A-SC010-004 a retained generation 1 still loses %v (%v)", p, err)
	}
	p, err = publish.PlanGC(w.site.store, opt)
	if err != nil {
		return fmt.Errorf("A-SC010-004 %v", err)
	}
	want := slices.Clone(w.plan.Obsolete)
	sort.Strings(want)
	if !slices.Equal(p.Delete, want) || !slices.Equal(p.Expired, []uint64{1}) {
		return fmt.Errorf("A-SC010-004 after retention the plan deletes %v and expires %v, want %v and [1]", p.Delete, p.Expired, want)
	}
	reach, err := search.Verify(context.Background(), publish.Fetcher(w.site.host))
	if err != nil {
		return err
	}
	for _, d := range p.Delete {
		if slices.Contains(reach, d) {
			return fmt.Errorf("A-SC010-004 the plan deletes %s, reachable from generation 2", d)
		}
	}
	if err := publish.CollectGarbage(context.Background(), w.site.store, w.site.host, p); err != nil {
		return fmt.Errorf("A-SC010-004 %v", err)
	}
	for _, d := range p.Delete {
		if _, err := os.Stat(filepath.Join(w.site.host.Dir, filepath.FromSlash(d))); !os.IsNotExist(err) {
			return fmt.Errorf("A-SC010-004 %s survived collection (%v)", d, err)
		}
	}
	if _, err := search.Verify(context.Background(), publish.Fetcher(w.site.host)); err != nil {
		return fmt.Errorf("A-SC010-004 generation 2 no longer verifies: %v", err)
	}
	if err := publish.CollectGarbage(context.Background(), w.site.store, w.site.host, p); publish.CodeOf(err) != publish.CodeConflict {
		return fmt.Errorf("A-SC010-004 replaying a collected plan gave %v, want %s", err, publish.CodeConflict)
	}
	again, err := publish.PlanGC(w.site.store, opt)
	if err != nil || len(again.Delete) > 0 || !slices.Equal(again.Retained, []uint64{2}) {
		return fmt.Errorf("A-SC010-004 after collection the plan is %+v (%v)", again, err)
	}
	return nil
}

// SC-011

func (w *deletionWorld) differentialSequence() error {
	dir := filepath.Join(w.root, "testdata", "fixtures", "differential")
	b, err := os.ReadFile(filepath.Join(dir, "sequence.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &w.seq); err != nil {
		return err
	}
	if b, err = os.ReadFile(filepath.Join(dir, "queries.json")); err != nil {
		return err
	}
	var qs struct {
		Schema   string      `json:"schema"`
		Requests []queryJSON `json:"requests"`
	}
	if err := decodeStrict(b, &qs); err != nil {
		return err
	}
	w.queries = qs.Requests
	return nil
}

func (w *deletionWorld) applyIncrementally() (err error) {
	if w.incr, err = w.newGCSite("sc011-incremental"); err != nil {
		return err
	}
	for _, s := range w.seq.Steps {
		if _, err := w.apply(w.incr, "differential-incremental", "differential", s.Upsert, s.Remove); err != nil {
			return fmt.Errorf("step %q: %v", s.Name, err)
		}
		if _, err := search.Verify(context.Background(), publish.Fetcher(w.incr.host)); err != nil {
			return fmt.Errorf("step %q: %v", s.Name, err)
		}
	}
	if w.incrPub, _, err = w.incr.store.Published(); err != nil {
		return err
	}
	w.incrEng, _, err = w.open(w.incr)
	return err
}

func (w *deletionWorld) buildFromScratch() (err error) {
	if w.full, err = w.newGCSite("sc011-full"); err != nil {
		return err
	}
	if _, err := w.apply(w.full, "differential-full", "differential", w.seq.Final, nil); err != nil {
		return err
	}
	if w.fullPub, _, err = w.full.store.Published(); err != nil {
		return err
	}
	w.fullEng, _, err = w.open(w.full)
	return err
}

type observed struct {
	URLs      []string
	Positions [][]uint32
	Excerpts  []string
	Facets    map[string]map[string]int
	scores    []float64
}

func observe(e *search.Engine, q queryJSON) (observed, error) {
	var o observed
	resp, err := e.Query(context.Background(), q.request("en"))
	if err != nil {
		return o, err
	}
	o.Facets = resp.Facets
	for _, r := range resp.Results {
		resolved, err := e.ResolveReference(context.Background(), r.Reference())
		if err != nil {
			return o, err
		}
		r.URL = resolved.URL
		f, err := e.Fragment(context.Background(), r)
		if err != nil {
			return o, err
		}
		x := search.MakeExcerpt(f, r.Positions, 30)
		hl, _ := json.Marshal(x)
		o.URLs = append(o.URLs, r.URL)
		o.Positions = append(o.Positions, r.Positions)
		o.Excerpts = append(o.Excerpts, string(hl))
		o.scores = append(o.scores, r.Score)
	}
	return o, nil
}

func (w *deletionWorld) compare(id string, fn func(q queryJSON, a, b observed) string) error {
	var bad []string
	expectedMatches := 0
	for _, q := range w.queries {
		expectedMatches += len(q.After)
		a, err := observe(w.incrEng, q)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s incremental: %v", q.ID, err))
			continue
		}
		b, err := observe(w.fullEng, q)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s full: %v", q.ID, err))
			continue
		}
		for _, observation := range []observed{a, b} {
			got, want := slices.Clone(observation.URLs), slices.Clone(q.After)
			if q.Sort == nil && !q.Ordered {
				sort.Strings(got)
				sort.Strings(want)
			}
			if !slices.Equal(got, want) || (q.Facets && !reflect.DeepEqual(observation.Facets, q.FacetsAfter) && (len(observation.Facets) != 0 || len(q.FacetsAfter) != 0)) {
				bad = append(bad, fmt.Sprintf("%s independent expectation: URLs %v want %v; facets %v want %v", q.ID, got, want, observation.Facets, q.FacetsAfter))
			}
		}
		if msg := fn(q, a, b); msg != "" {
			bad = append(bad, q.ID+": "+msg)
		}
	}
	if len(w.queries) == 0 || expectedMatches == 0 {
		return fmt.Errorf("%s no independent positive query expectations", id)
	}
	if len(bad) > 0 {
		return fmt.Errorf("%s %s", id, strings.Join(bad, "; "))
	}
	return nil
}

// A-SC011-001
func (w *deletionWorld) resultsAgree() error {
	return w.compare("A-SC011-001", func(_ queryJSON, a, b observed) string {
		if !reflect.DeepEqual(a.URLs, b.URLs) || !reflect.DeepEqual(a.Positions, b.Positions) ||
			!reflect.DeepEqual(a.Excerpts, b.Excerpts) || !reflect.DeepEqual(a.Facets, b.Facets) {
			return fmt.Sprintf("incremental %v %v, full %v %v", a.URLs, a.Facets, b.URLs, b.Facets)
		}
		return ""
	})
}

// A-SC011-002
func (w *deletionWorld) scoresAgree() error {
	positive := 0
	err := w.compare("A-SC011-002", func(q queryJSON, a, b observed) string {
		if len(a.scores) != len(q.After) || len(b.scores) != len(q.After) {
			return fmt.Sprintf("score cardinalities %d/%d; want %d", len(a.scores), len(b.scores), len(q.After))
		}
		for i := range a.scores {
			x, y := a.scores[i], b.scores[i]
			if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) || x < 0 || y < 0 {
				return fmt.Sprintf("non-finite/negative scores %v and %v", x, y)
			}
			if q.Text != "" {
				if x <= 0 || y <= 0 {
					return fmt.Sprintf("non-positive text scores %v and %v", x, y)
				}
				positive++
			}
			if d := math.Abs(x - y); d > 1e-9*math.Max(math.Abs(x), math.Abs(y)) {
				return fmt.Sprintf("%s scores %v and %v", a.URLs[i], x, y)
			}
		}
		return ""
	})
	if err != nil {
		return err
	}
	if positive == 0 {
		return fmt.Errorf("A-SC011-002 no positive scores compared")
	}
	return nil
}

// A-SC011-003
func (w *deletionWorld) statisticsLive() error {
	want := map[string][2]uint64{}
	for _, d := range w.fullPub.Docs {
		s := want[d.Analysis.Profile]
		want[d.Analysis.Profile] = [2]uint64{s[0] + 1, s[1] + uint64(d.Analysis.WordCount)}
	}
	if len(w.incrPub.Docs) != len(w.seq.Final) {
		return fmt.Errorf("A-SC011-003 incremental state has %d live documents, want %d", len(w.incrPub.Docs), len(w.seq.Final))
	}
	for _, e := range []*search.Engine{w.incrEng, w.fullEng} {
		got := map[string][2]uint64{}
		for _, l := range e.Manifest().Languages {
			got[l.Profile] = [2]uint64{uint64(l.Documents), l.TotalWords}
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("A-SC011-003 statistics %v, want %v", got, want)
		}
	}
	return nil
}

// A-SC011-004
func (w *deletionWorld) registriesDiffer() error {
	if reflect.DeepEqual(w.incrPub.IDs, w.fullPub.IDs) {
		return fmt.Errorf("A-SC011-004 the registries are equal, so the comparison does not exercise differing IDs")
	}
	if _, ok := w.incrPub.IDs["p3"]; !ok {
		return fmt.Errorf("A-SC011-004 the incremental registry forgot the removed key p3")
	}
	if w.incrPub.Manifest.Digest == w.fullPub.Manifest.Digest {
		return fmt.Errorf("A-SC011-004 the manifests are byte-identical")
	}
	return nil
}

func initializeDeletionSteps(ctx *godog.ScenarioContext, root string) {
	w := &deletionWorld{root: root}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		dir, err := os.MkdirTemp("", "tsuri-deletion-")
		*w = deletionWorld{root: root, tmp: dir, clock: &clock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}}
		return c, err
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		if w.tmp != "" {
			os.RemoveAll(w.tmp)
		}
		return c, err
	})
	// SC-009
	ctx.Step(`^a published corpus with document "([^"]*)" alone in one postings leaf$`, w.aloneInLeaf)
	ctx.Step(`^document "([^"]*)" also belongs to a filter and a shared postings leaf$`, w.sharedLeaves)
	ctx.Step(`^I explicitly remove document "([^"]*)" and prepare the next generation$`, w.removeAndPrepare)
	ctx.Step(`^the private plan omits the now-empty leaf from the new manifest$`, w.emptyLeafOmitted)
	ctx.Step(`^no empty leaf, tombstone or deletion-delta file is staged for publication$`, w.nothingEmptyStaged)
	ctx.Step(`^the shared postings and filter leaves are replaced without document "([^"]*)"$`, w.sharedReplaced)
	ctx.Step(`^I search the new published generation$`, w.searchNew)
	ctx.Step(`^document "([^"]*)" contributes no result, phrase, facet count, negated-filter match or sort entry$`, w.contributesNothing)
	ctx.Step(`^no current result references its obsolete fragment$`, w.noObsoleteFragment)
	ctx.Step(`^obsolete object keys exist only in the private cleanup plan$`, w.obsoleteOnlyPrivate)
	// SC-010
	ctx.Step(`^an old tab pinned to a retained unexpired manifest$`, w.pinnedOldTab)
	ctx.Step(`^a new manifest no longer references a removed segment$`, w.newManifestWithoutSegment)
	ctx.Step(`^the old tab lazily requests a previously published object$`, w.oldTabLazyRequest)
	ctx.Step(`^the retained object is still available without being republished$`, w.retainedAvailable)
	ctx.Step(`^a new tab never selects that object through the new manifest$`, w.newTabNeverSelects)
	ctx.Step(`^the old snapshot expires$`, w.oldSnapshotExpires)
	ctx.Step(`^the client refreshes its manifest before further lazy requests$`, w.refreshesFirst)
	ctx.Step(`^garbage collection never removes objects reachable from a retained snapshot$`, w.gcKeepsRetained)
	// SC-011
	ctx.Step(`^a fixture sequence with insertion, replacement, removal, language change and new metadata fields$`, w.differentialSequence)
	ctx.Step(`^I apply the sequence incrementally with persisted IDs and partitions$`, w.applyIncrementally)
	ctx.Step(`^I build the final live corpus from scratch under the same semantic profile$`, w.buildFromScratch)
	ctx.Step(`^canonical result URLs, ordering, filter counts, phrase matches and excerpts agree for every fixture query$`, w.resultsAgree)
	ctx.Step(`^scores agree within the specified numerical tolerance$`, w.scoresAgree)
	ctx.Step(`^all corpus statistics describe only the final live documents$`, w.statisticsLive)
	ctx.Step(`^object bytes need not match when the independent document registries differ$`, w.registriesDiffer)
}
