package querydriver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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

type deletionVectors struct {
	Schema             string                        `json:"schema"`
	Profile            string                        `json:"profile"`
	Pages              []string                      `json:"pages"`
	Removed            string                        `json:"removed"`
	OnlyTerm           string                        `json:"only_term"`
	SharedTerm         string                        `json:"shared_term"`
	Filter             struct{ Field, Value string } `json:"filter"`
	Requests           []differentialRequest         `json:"requests"`
	FilterValuesBefore map[string]map[string]int     `json:"filter_values_before"`
	FilterValuesAfter  map[string]map[string]int     `json:"filter_values_after"`
}

func readDeletionVectors(repo string) (deletionVectors, error) {
	var out deletionVectors
	if e := strictDifferential(filepath.Join(repo, "testdata/fixtures/deletion/expected.json"), &out); e != nil {
		return out, e
	}
	if out.Schema != "tsuri-deletion-fixtures-v1" || out.Profile != "en" || out.Removed != "a" || len(out.Pages) != 3 || len(out.Requests) != 8 {
		return out, fmt.Errorf("unexpected reviewed deletion corpus")
	}
	for i, q := range out.Requests {
		if q.ID != fmt.Sprintf("D%02d", i+1) {
			return out, fmt.Errorf("missing reviewed deletion request")
		}
	}
	return out, nil
}

type deletionObservation struct {
	leafCount, soleRows, stagedCount                       int
	solePath                                               string
	soleKeys, newKeys, candidate, released                 []string
	stagedInvalid                                          []string
	removedID                                              uint32
	identified                                             bool
	sharedBefore, sharedAfter, filterBefore, filterAfter   []uint32
	termOld, termNew, filterOld, filterNew                 string
	requests                                               []differentialRequest
	actual                                                 map[string]differentialObservation
	values, wantValues                                     map[string]map[string]int
	fragment                                               string
	fetches, resolvedURLs                                  []string
	expectedReleased, actualPublicReleased, retainedOnHost []string
}

func checkSoleDeletion(o deletionObservation) error {
	if o.leafCount < 3 || o.soleRows < 2 || o.soleRows != len(o.soleKeys) || o.solePath == "" || slices.Contains(o.candidate, o.solePath) || !slices.Contains(o.released, o.solePath) {
		return fmt.Errorf("A-SC009-001 missing independent sole-owner leaf omission")
	}
	for _, k := range o.soleKeys {
		if slices.Contains(o.newKeys, k) {
			return fmt.Errorf("A-SC009-001 removed sole-owner term %q remains", k)
		}
	}
	return nil
}
func checkDeletionStaging(o deletionObservation) error {
	if o.stagedCount == 0 || len(o.stagedInvalid) > 0 {
		return fmt.Errorf("A-SC009-002 invalid or empty public records staged: %v", o.stagedInvalid)
	}
	return nil
}
func checkSharedDeletion(o deletionObservation) error {
	for _, pair := range []struct {
		old, new      string
		before, after []uint32
	}{{o.termOld, o.termNew, o.sharedBefore, o.sharedAfter}, {o.filterOld, o.filterNew, o.filterBefore, o.filterAfter}} {
		if !o.identified || pair.old == "" || pair.new == "" || pair.old == pair.new || !slices.Contains(o.released, pair.old) || !slices.Contains(pair.before, o.removedID) || len(pair.before) < 2 || len(pair.after) == 0 || slices.Contains(pair.after, o.removedID) {
			return fmt.Errorf("A-SC009-003 shared leaf replacement: removed=%d old=%s new=%s before=%v after=%v released=%t", o.removedID, pair.old, pair.new, pair.before, pair.after, slices.Contains(o.released, pair.old))
		}
		want := []uint32{}
		for _, id := range pair.before {
			if id != o.removedID {
				want = append(want, id)
			}
		}
		if !slices.Equal(want, pair.after) {
			return fmt.Errorf("A-SC009-003 surviving shared membership differs")
		}
	}
	return nil
}
func checkDeletionQueries(o deletionObservation) error {
	if len(o.requests) != 8 || len(o.actual) != 8 || !reflect.DeepEqual(o.values, o.wantValues) {
		return fmt.Errorf("A-SC009-004 missing reviewed responses or wrong live filter values")
	}
	for _, q := range o.requests {
		got, ok := o.actual[q.ID]
		urls := []string{}
		for _, r := range got.Rows {
			urls = append(urls, r.URL)
		}
		want := slices.Clone(q.After)
		if !q.Ordered && q.Sort == nil {
			slices.Sort(want)
		}
		if !ok || got.Total != len(q.After) || !slices.Equal(urls, want) || q.Facets && !reflect.DeepEqual(got.Facets, q.FacetsAfter) {
			return fmt.Errorf("A-SC009-004 %s URLs, totals or facets differ", q.ID)
		}
	}
	return nil
}
func checkDeletedFragment(o deletionObservation) error {
	if o.fragment == "" || len(o.resolvedURLs) == 0 || slices.Contains(o.resolvedURLs, "/a.html") || slices.Contains(o.fetches, o.fragment) {
		return fmt.Errorf("A-SC009-005 current results fetched or resolved the obsolete fragment")
	}
	return nil
}
func checkPrivateRelease(o deletionObservation) error {
	if len(o.expectedReleased) == 0 || !slices.Equal(o.expectedReleased, o.actualPublicReleased) || !slices.Equal(o.expectedReleased, o.retainedOnHost) {
		return fmt.Errorf("A-SC009-006 public closure difference does not match private releases/retained objects")
	}
	for _, p := range o.actualPublicReleased {
		if slices.Contains(o.candidate, p) {
			return fmt.Errorf("A-SC009-006 released object remains publicly reachable")
		}
	}
	return nil
}

type deletionWorld struct {
	repo                   string
	site                   *retentionWorld
	vectors                deletionVectors
	parent                 *state.Snapshot
	plan                   *build.Plan
	oldClosure, newClosure map[format.Digest]format.Descriptor
	oldProfile, newProfile format.Profile
	observation            deletionObservation
}

func deletionProfile(s *state.Store, d format.Descriptor) (format.Profile, error) {
	b, e := s.Fetch(context.Background(), d)
	if e != nil {
		return format.Profile{}, e
	}
	r, e := format.DecodeRecord(b, d, format.Context{})
	if e != nil {
		return format.Profile{}, e
	}
	for _, p := range r.(*format.Manifest).Profiles {
		if p.Name == "en" {
			return p, nil
		}
	}
	return format.Profile{}, fmt.Errorf("missing en profile")
}
func deletionBody(p format.Profile) format.Root {
	for _, f := range p.Fields {
		if f.Name == "body" {
			return f.Terms
		}
	}
	return format.Root{}
}

// deletionRoute follows inclusive canonical bounds and returns the actual leaf, without a one-key assumption.
func deletionRoute(s *state.Store, root format.Root, key format.Key) (format.Descriptor, format.Record, error) {
	entries := root.Entries
	for len(entries) > 0 {
		var d format.Descriptor
		for _, x := range entries {
			if format.Compare(x.Low, key) <= 0 && format.Compare(key, x.High) <= 0 {
				d = x.Child
				break
			}
		}
		if d.Digest == "" {
			return d, nil, fmt.Errorf("no descriptor route for %v", key)
		}
		b, e := s.Fetch(context.Background(), d)
		if e != nil {
			return d, nil, e
		}
		r, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return d, nil, e
		}
		if n, ok := r.(*format.Node); ok {
			entries = n.Entries
			continue
		}
		return d, r, nil
	}
	return format.Descriptor{}, nil, fmt.Errorf("empty descriptor route")
}
func deletionPostings(term format.Term) ([]uint32, error) {
	if term.Body.Chunked {
		return nil, fmt.Errorf("routing fixture unexpectedly uses posting chunks")
	}
	ids := []uint32{}
	var id uint32
	for _, p := range term.Body.Postings {
		id += p.DocDelta
		ids = append(ids, id)
	}
	return ids, nil
}
func deletionTerm(s *state.Store, p format.Profile, key string) (string, []uint32, error) {
	d, r, e := deletionRoute(s, deletionBody(p), format.TextKey(key))
	if e != nil {
		return "", nil, e
	}
	leaf, ok := r.(*format.TermLeaf)
	if !ok {
		return "", nil, fmt.Errorf("body route is not a term leaf")
	}
	for _, t := range leaf.Terms {
		if t.Key == key {
			ids, e := deletionPostings(t)
			return d.Path(), ids, e
		}
	}
	return "", nil, fmt.Errorf("routed body term absent")
}
func deletionFilter(s *state.Store, p format.Profile, field, value string) (string, []uint32, error) {
	// A filter route uses the codec's field/value key encoding.
	key := format.TextKey(field + "\x00" + value)
	d, r, e := deletionRoute(s, p.Filters, key)
	if e != nil {
		return "", nil, e
	}
	leaf, ok := r.(*format.FilterLeaf)
	if !ok {
		return "", nil, fmt.Errorf("filter route is not a filter leaf")
	}
	for _, m := range leaf.Memberships {
		if m.Field == field && m.Value == value {
			if m.Body.Chunked {
				return "", nil, fmt.Errorf("routing fixture unexpectedly uses member chunks")
			}
			ids := []uint32{}
			var id uint32
			for _, delta := range m.Body.Docs {
				id += delta
				ids = append(ids, id)
			}
			if int(m.Count) != len(ids) {
				return "", nil, fmt.Errorf("membership count differs")
			}
			return d.Path(), ids, nil
		}
	}
	return "", nil, fmt.Errorf("routed filter absent")
}
func (w *deletionWorld) initialise(key string) error {
	if key != "a" {
		return fmt.Errorf("unexpected removed source")
	}
	var e error
	w.vectors, e = readDeletionVectors(w.repo)
	if e != nil {
		return e
	}
	w.site = &retentionWorld{repo: w.repo}
	if e = w.site.pinned(); e != nil {
		return e
	}
	b, e := os.ReadFile(filepath.Join(w.repo, "testdata/fixtures/deletion/a.html"))
	if e != nil {
		return e
	}
	var padding strings.Builder
	for i := 0; i < 4096; i++ {
		padding.WriteString(" dawnzz")
		n := i
		for j := 0; j < 4; j++ {
			padding.WriteByte(byte('a' + n%26))
			n /= 26
		}
		padding.WriteString("q")
	}
	html := bytes.Replace(b, []byte("</body>"), []byte("<p>"+padding.String()+"</p></body>"), 1)
	if bytes.Equal(b, html) {
		return fmt.Errorf("padding was not inserted into body")
	}
	ex, e := analysis.ExtractHTML("a", html)
	if e != nil {
		return e
	}
	if e = w.site.publish([]build.Change{{Upsert: &build.Document{SourceKey: "a", URL: "/a.html", Title: "a", Extraction: ex}}}); e != nil {
		return e
	}
	w.parent, e = w.site.store.Root(context.Background())
	if e != nil {
		return e
	}
	w.oldProfile, e = deletionProfile(w.site.store, w.parent.Pointer.Manifest)
	if e != nil {
		return e
	}
	w.oldClosure, e = retentionClosure(w.site.store, w.parent.Pointer.Manifest)
	if e != nil {
		return e
	}
	docs, e := retentionClosure(w.site.store, format.Descriptor{}, w.parent.Pointer.Docs)
	if e != nil {
		return e
	}
	for _, d := range docs {
		b, e := w.site.store.Fetch(context.Background(), d)
		if e != nil {
			return e
		}
		r, e := format.DecodeRecord(b, d, format.Context{Private: true})
		if e != nil {
			return e
		}
		if leaf, ok := r.(*format.DocLeaf); ok {
			for _, doc := range leaf.Docs {
				if doc.SourceKey == "a" {
					w.observation.identified = true
					w.observation.removedID = doc.DocID
					w.observation.fragment = doc.Fragment.Path()
				}
			}
		}
	}
	// Inspect all body leaves, then prove the selected leaf is reached through its first key.
	closure, e := retentionClosure(w.site.store, format.Descriptor{}, state.Root(deletionBody(w.oldProfile)))
	if e != nil {
		return e
	}
	for _, d := range closure {
		if d.Kind != format.KindTermLeaf {
			continue
		}
		w.observation.leafCount++
		b, e := w.site.store.Fetch(context.Background(), d)
		if e != nil {
			return e
		}
		r, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return e
		}
		leaf := r.(*format.TermLeaf)
		keys := []string{}
		for _, term := range leaf.Terms {
			ids, e := deletionPostings(term)
			if e != nil {
				return e
			}
			if !strings.HasPrefix(term.Key, "dawnzz") || !slices.Equal(ids, []uint32{w.observation.removedID}) {
				keys = nil
				break
			}
			keys = append(keys, term.Key)
		}
		if len(keys) > 1 && (w.observation.solePath == "" || d.Path() < w.observation.solePath) {
			route, _, e := deletionRoute(w.site.store, deletionBody(w.oldProfile), format.TextKey(keys[0]))
			if e != nil {
				return e
			}
			if route != d {
				return fmt.Errorf("sole-owner route differs")
			}
			w.observation.solePath = d.Path()
			w.observation.soleKeys = keys
			w.observation.soleRows = len(keys)
		}
	}
	if w.observation.leafCount < 3 || w.observation.soleRows < 2 {
		return fmt.Errorf("routing fixture has no non-vacuous sole-owner leaf: %d leaves/%d rows", w.observation.leafCount, w.observation.soleRows)
	}
	f := &retentionFetch{host: w.site.host}
	reader, e := search.Open(context.Background(), f)
	if e != nil {
		return e
	}
	for _, q := range w.vectors.Requests {
		o, e := observeDifferential(reader, q)
		if e != nil {
			return e
		}
		urls := []string{}
		for _, r := range o.Rows {
			urls = append(urls, r.URL)
		}
		want := slices.Clone(q.Before)
		if !q.Ordered && q.Sort == nil {
			slices.Sort(want)
		}
		if o.Total != len(q.Before) || !slices.Equal(urls, want) || q.Facets && !reflect.DeepEqual(o.Facets, q.FacetsBefore) {
			return fmt.Errorf("reviewed before vector %s differs", q.ID)
		}
	}
	values, e := reader.FilterValues(context.Background(), "en")
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(values, w.vectors.FilterValuesBefore) {
		return fmt.Errorf("before filter values differ")
	}
	return nil
}
func (w *deletionWorld) shared(key string) error {
	if key != "a" {
		return fmt.Errorf("unexpected shared source")
	}
	var e error
	w.observation.termOld, w.observation.sharedBefore, e = deletionTerm(w.site.store, w.oldProfile, w.vectors.SharedTerm)
	if e != nil {
		return e
	}
	w.observation.filterOld, w.observation.filterBefore, e = deletionFilter(w.site.store, w.oldProfile, w.vectors.Filter.Field, w.vectors.Filter.Value)
	return e
}
func (w *deletionWorld) prepare(key string) error {
	if key != "a" {
		return fmt.Errorf("unexpected removal")
	}
	var e error
	w.plan, e = build.Prepare(context.Background(), w.site.store, build.ChangeSet{Changes: []build.Change{{Remove: key}}}, build.Options{Lineage: "retention", Config: state.Config{}})
	if e != nil {
		return e
	}
	w.newProfile, e = deletionProfile(w.site.store, w.plan.Pointer.Manifest)
	if e != nil {
		return e
	}
	w.newClosure, e = retentionClosure(w.site.store, w.plan.Pointer.Manifest)
	if e != nil {
		return e
	}
	for _, d := range w.newClosure {
		w.observation.candidate = append(w.observation.candidate, d.Path())
		if d.Kind == format.KindTermLeaf {
			b, e := w.site.store.Fetch(context.Background(), d)
			if e != nil {
				return e
			}
			r, e := format.DecodeRecord(b, d, format.Context{})
			if e != nil {
				return e
			}
			for _, t := range r.(*format.TermLeaf).Terms {
				w.observation.newKeys = append(w.observation.newKeys, t.Key)
			}
		}
	}
	for _, d := range w.plan.Released {
		w.observation.released = append(w.observation.released, d.Path())
	}
	return nil
}
func (w *deletionWorld) omitted() error { return checkSoleDeletion(w.observation) }
func (w *deletionWorld) staging() error {
	for _, o := range w.plan.Public {
		w.observation.stagedCount++
		if _, live := w.newClosure[o.Descriptor.Digest]; !live {
			w.observation.stagedInvalid = append(w.observation.stagedInvalid, o.Descriptor.Path())
		}
		r, e := format.DecodeRecord(o.Stored, o.Descriptor, format.Context{})
		if e != nil {
			return e
		}
		if _, e = index.PublicReferences(r); e != nil {
			return e
		}
		empty := false
		switch r := r.(type) {
		case *format.TermLeaf:
			empty = len(r.Terms) == 0
		case *format.FilterLeaf:
			empty = len(r.Memberships) == 0
		case *format.PostingChunk:
			empty = len(r.Postings) == 0
		case *format.MemberChunk:
			empty = len(r.Docs) == 0
		case *format.StatsLeaf:
			empty = len(r.Rows) == 0
		case *format.ValuesLeaf:
			empty = len(r.Rows) == 0
		case *format.SortLeaf:
			empty = len(r.Rows) == 0
		case *format.Node:
			empty = len(r.Entries) == 0
		}
		if empty {
			w.observation.stagedInvalid = append(w.observation.stagedInvalid, o.Descriptor.Path())
		}
	}
	return checkDeletionStaging(w.observation)
}
func (w *deletionWorld) replaced(key string) error {
	if key != "a" {
		return fmt.Errorf("unexpected source")
	}
	var e error
	w.observation.termNew, w.observation.sharedAfter, e = deletionTerm(w.site.store, w.newProfile, w.vectors.SharedTerm)
	if e != nil {
		return e
	}
	w.observation.filterNew, w.observation.filterAfter, e = deletionFilter(w.site.store, w.newProfile, w.vectors.Filter.Field, w.vectors.Filter.Value)
	if e != nil {
		return e
	}
	return checkSharedDeletion(w.observation)
}
func (w *deletionWorld) searchNew() error {
	c := context.Background()
	r, e := publish.Publish(c, w.site.store, w.site.host, w.plan, publish.Options{Verify: publish.VerifyCandidate, Now: func() time.Time { return w.site.now }})
	if e != nil {
		return e
	}
	if r == nil || !r.Verified || r.DryRun {
		return fmt.Errorf("deletion lacks verified receipt")
	}
	if e = w.site.store.WithLock(c, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		return e
	}
	root, e := w.site.store.Root(c)
	if e != nil {
		return e
	}
	if root.Pointer.Manifest != w.plan.Pointer.Manifest {
		return fmt.Errorf("deletion pointer not promoted")
	}
	head, e := w.site.host.Read(c, "head.json", format.MaxHeadSize)
	if e != nil {
		return e
	}
	if !bytes.Equal(head, w.plan.Head) {
		return fmt.Errorf("deletion head differs")
	}
	if _, e = search.Verify(c, &retentionFetch{host: w.site.host}); e != nil {
		return e
	}
	f := &retentionFetch{host: w.site.host}
	reader, e := search.Open(c, f)
	if e != nil {
		return e
	}
	w.observation.actual = map[string]differentialObservation{}
	w.observation.requests = w.vectors.Requests
	for _, q := range w.vectors.Requests {
		o, e := observeDifferential(reader, q)
		if e != nil {
			return e
		}
		w.observation.actual[q.ID] = o
		for _, r := range o.Rows {
			w.observation.resolvedURLs = append(w.observation.resolvedURLs, r.URL)
		}
	}
	w.observation.values, e = reader.FilterValues(c, "en")
	if e != nil {
		return e
	}
	w.observation.wantValues = w.vectors.FilterValuesAfter
	w.observation.fetches = slices.Clone(f.paths)
	return nil
}
func (w *deletionWorld) contributes(key string) error {
	if key != "a" {
		return fmt.Errorf("unexpected source")
	}
	return checkDeletionQueries(w.observation)
}
func (w *deletionWorld) fragments() error { return checkDeletedFragment(w.observation) }
func (w *deletionWorld) privateRelease() error {
	for digest, d := range w.oldClosure {
		if _, live := w.newClosure[digest]; !live {
			w.observation.expectedReleased = append(w.observation.expectedReleased, d.Path())
			if _, e := os.Stat(filepath.Join(w.site.store.OutputDir(), filepath.FromSlash(d.Path()))); e == nil {
				w.observation.retainedOnHost = append(w.observation.retainedOnHost, d.Path())
			}
		}
	}
	for _, d := range w.plan.Released {
		if _, public := w.oldClosure[d.Digest]; public {
			w.observation.actualPublicReleased = append(w.observation.actualPublicReleased, d.Path())
		}
	}
	slices.Sort(w.observation.expectedReleased)
	slices.Sort(w.observation.actualPublicReleased)
	slices.Sort(w.observation.retainedOnHost)
	return checkPrivateRelease(w.observation)
}
func InitialiseDeletion(ctx *godog.ScenarioContext, repo string) {
	w := &deletionWorld{repo: repo}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		*w = deletionWorld{repo: repo}
		return c, nil
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.site != nil {
			return c, w.site.close()
		}
		return c, nil
	})
	ctx.Step(`^a published corpus with document "([^"]*)" owning a routed term leaf among at least three canonical leaves$`, w.initialise)
	ctx.Step(`^document "([^"]*)" also belongs to a filter and a shared body-term leaf$`, w.shared)
	ctx.Step(`^I explicitly remove document "([^"]*)" and prepare the next generation$`, w.prepare)
	ctx.Step(`^the private plan omits the now-empty leaf from the new manifest$`, w.omitted)
	ctx.Step(`^no empty leaf, tombstone or deletion-delta file is staged for publication$`, w.staging)
	ctx.Step(`^the shared postings and filter leaves are replaced without document "([^"]*)"$`, w.replaced)
	ctx.Step(`^I search the new published generation$`, w.searchNew)
	ctx.Step(`^document "([^"]*)" contributes no result, phrase, facet count, negated-filter match or sort entry$`, w.contributes)
	ctx.Step(`^no current result references its obsolete fragment$`, w.fragments)
	ctx.Step(`^obsolete object keys exist only in the private cleanup plan$`, w.privateRelease)
}
