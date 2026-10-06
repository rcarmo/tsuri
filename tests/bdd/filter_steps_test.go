//go:build bdd

package bdd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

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

type filterRequest struct {
	ID      string                    `json:"id"`
	Text    string                    `json:"text"`
	Filters []filterJSON              `json:"filters"`
	Sort    *sortJSON                 `json:"sort"`
	Results []string                  `json:"results"`
	Ordered bool                      `json:"ordered"`
	Facets  map[string]map[string]int `json:"facets"`
}

type filterExpected struct {
	Schema       string                     `json:"schema"`
	Profile      string                     `json:"profile"`
	Pages        []string                   `json:"pages"`
	Fields       map[string]json.RawMessage `json:"fields"`
	Requests     []filterRequest            `json:"requests"`
	FilterValues map[string]map[string]int  `json:"filter_values"`
	Update       struct {
		Upsert map[string]string `json:"upsert"`
		Remove []string          `json:"remove"`
	} `json:"update"`
	After struct {
		Requests     []filterRequest           `json:"requests"`
		FilterValues map[string]map[string]int `json:"filter_values"`
	} `json:"after"`
	Conflict struct {
		Upsert map[string]string `json:"upsert"`
		Code   string            `json:"code"`
	} `json:"conflict"`
}

// pathRecorder records every path fetched through it.
type pathRecorder struct {
	f     search.Fetcher
	mu    sync.Mutex
	paths map[string]bool
}

func (r *pathRecorder) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	r.mu.Lock()
	r.paths[p] = true
	r.mu.Unlock()
	return r.f.Fetch(ctx, p, limit)
}

type filterWorld struct {
	root     string
	expected filterExpected
	pages    map[string]analysis.Extraction
	plan     *build.Plan
	sink     build.MemorySink
	rec      *pathRecorder
	engine   *search.Engine
	after    *search.Engine
}

func (w *filterWorld) dir() string { return filepath.Join(w.root, "testdata", "fixtures", "filters") }

func (w *filterWorld) extract(key, file string) (analysis.Extraction, error) {
	b, err := os.ReadFile(filepath.Join(w.dir(), file))
	if err != nil {
		return analysis.Extraction{}, err
	}
	return analysis.ExtractHTML(key, b)
}

func upsertOf(key string, e analysis.Extraction) build.Change {
	return build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key + ".html", Title: key, Extraction: e}}
}

func (w *filterWorld) fixturePages(dir string) error {
	b, err := os.ReadFile(filepath.Join(w.root, dir, "expected.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &w.expected); err != nil {
		return err
	}
	w.pages = map[string]analysis.Extraction{}
	for _, k := range w.expected.Pages {
		if w.pages[k], err = w.extract(k, k+".html"); err != nil {
			return err
		}
	}
	return nil
}

// open builds pages from scratch, or from parent when given, and opens an
// engine over the result.
func (w *filterWorld) open(parent *state.State, changes []build.Change, sink build.MemorySink) (*build.Plan, *search.Engine, *pathRecorder, error) {
	if parent == nil {
		parent = state.New("filter-fixture", build.Defaults(state.Options{LeafBytes: 1, Fanout: 3}))
	}
	plan, err := build.Prepare(context.Background(), parent, changes, sink)
	if err != nil {
		return nil, nil, nil, err
	}
	sink["head.json"] = plan.Head
	rec := &pathRecorder{f: &search.MapFetcher{Files: sink}, paths: map[string]bool{}}
	eng, err := search.Open(context.Background(), rec)
	return plan, eng, rec, err
}

func (w *filterWorld) buildAll() error {
	var changes []build.Change
	for _, k := range w.expected.Pages {
		changes = append(changes, upsertOf(k, w.pages[k]))
	}
	w.sink = build.MemorySink{}
	var err error
	w.plan, w.engine, w.rec, err = w.open(nil, changes, w.sink)
	return err
}

// A-SC027-001
func (w *filterWorld) fieldsMatch() error {
	var bad []string
	for _, k := range w.expected.Pages {
		var want, got any
		if err := json.Unmarshal(w.expected.Fields[k], &want); err != nil {
			return err
		}
		b, err := json.Marshal(w.pages[k].Fields)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			bad = append(bad, fmt.Sprintf("%s: got %s, want %s", k, b, w.expected.Fields[k]))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC027-001 %s", strings.Join(bad, "; "))
	}
	return nil
}

func requestOf(r filterRequest, profile string) search.Request {
	q := search.Request{Text: r.Text, Profile: profile, Facets: r.Facets != nil}
	for _, f := range r.Filters {
		q.Filters = append(q.Filters, search.Filter{Field: f.Field, Any: f.Any, All: f.All, None: f.None})
	}
	if r.Sort != nil {
		q.Sort = &search.Sort{Field: r.Sort.Field, Descending: r.Sort.Descending}
	}
	return q
}

func urlsOf(rs []search.Result) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.URL)
	}
	return out
}

func checkRequests(eng *search.Engine, profile string, rs []filterRequest, facets bool) []string {
	var bad []string
	for _, r := range rs {
		resp, err := eng.Query(context.Background(), requestOf(r, profile))
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", r.ID, err))
			continue
		}
		for i := range resp.Results {
			resolved, err := eng.ResolveReference(context.Background(), resp.Results[i].Reference())
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s lazy data: %v", r.ID, err))
				continue
			}
			resp.Results[i].URL = resolved.URL
		}
		got := urlsOf(resp.Results)
		want := append([]string{}, r.Results...)
		if !r.Ordered {
			sort.Strings(got)
			sort.Strings(want)
		}
		if !reflect.DeepEqual(got, want) {
			bad = append(bad, fmt.Sprintf("%s: got %v, want %v", r.ID, got, want))
		}
		if facets && r.Facets != nil && !reflect.DeepEqual(resp.Facets, r.Facets) {
			bad = append(bad, fmt.Sprintf("%s facets: got %v, want %v", r.ID, resp.Facets, r.Facets))
		}
	}
	return bad
}

// A-SC027-002
func (w *filterWorld) requestsMatch() error {
	if bad := checkRequests(w.engine, w.expected.Profile, w.expected.Requests, false); len(bad) > 0 {
		return fmt.Errorf("A-SC027-002 %s", strings.Join(bad, "; "))
	}
	return nil
}

// A-SC027-003
func (w *filterWorld) countsMatch() error {
	bad := checkRequests(w.engine, w.expected.Profile, w.expected.Requests, true)
	got, err := w.engine.FilterValues(context.Background(), w.expected.Profile)
	if err != nil {
		bad = append(bad, err.Error())
	} else if !reflect.DeepEqual(got, w.expected.FilterValues) {
		bad = append(bad, fmt.Sprintf("filter values: got %v, want %v", got, w.expected.FilterValues))
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC027-003 %s", strings.Join(bad, "; "))
	}
	return nil
}

// A-SC027-004
func (w *filterWorld) onlyNamedLeaf(field, value string) error {
	leafOf := map[string]string{}
	for _, e := range w.plan.Candidate.Filters[w.expected.Profile] {
		if e.Low != e.High {
			return fmt.Errorf("A-SC027-004 precondition: filter leaf %q..%q holds several keys", e.Low, e.High)
		}
		leafOf[e.Low] = e.Descriptor().Path()
	}
	key := field + "\x00" + value
	if leafOf[key] == "" {
		return fmt.Errorf("A-SC027-004 no filter leaf for %q", key)
	}
	// A fresh engine over the same files, so no leaf is cached.
	rec := &pathRecorder{f: &search.MapFetcher{Files: w.sink}, paths: map[string]bool{}}
	fresh, err := search.Open(context.Background(), rec)
	if err != nil {
		return err
	}
	if _, err := fresh.Query(context.Background(), search.Request{Profile: w.expected.Profile, Filters: []search.Filter{{Field: field, Any: []string{value}}}}); err != nil {
		return err
	}
	var loaded []string
	for k, p := range leafOf {
		if rec.paths[p] {
			loaded = append(loaded, k)
		}
	}
	sort.Strings(loaded)
	if !reflect.DeepEqual(loaded, []string{key}) {
		return fmt.Errorf("A-SC027-004 loaded filter leaves %q, want only %q", loaded, key)
	}
	return nil
}

func (w *filterWorld) updatePages() (map[string]analysis.Extraction, []build.Change, error) {
	pages := map[string]analysis.Extraction{}
	for k, v := range w.pages {
		pages[k] = v
	}
	var changes []build.Change
	keys := make([]string, 0, len(w.expected.Update.Upsert))
	for k := range w.expected.Update.Upsert {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e, err := w.extract(k, w.expected.Update.Upsert[k])
		if err != nil {
			return nil, nil, err
		}
		pages[k] = e
		changes = append(changes, upsertOf(k, e))
	}
	for _, k := range w.expected.Update.Remove {
		delete(pages, k)
		changes = append(changes, build.Change{Remove: k})
	}
	return pages, changes, nil
}

func (w *filterWorld) applyUpdate() error {
	_, changes, err := w.updatePages()
	if err != nil {
		return err
	}
	sink := build.MemorySink{}
	for p, b := range w.sink {
		sink[p] = b
	}
	plan, eng, _, err := w.open(w.plan.Candidate, changes, sink)
	if err != nil {
		return err
	}
	w.after = eng
	w.plan = plan
	return nil
}

// A-SC027-005
func (w *filterWorld) afterMatches() error {
	bad := checkRequests(w.after, w.expected.Profile, w.expected.After.Requests, true)
	got, err := w.after.FilterValues(context.Background(), w.expected.Profile)
	if err != nil {
		bad = append(bad, err.Error())
	} else if !reflect.DeepEqual(got, w.expected.After.FilterValues) {
		bad = append(bad, fmt.Sprintf("filter values: got %v, want %v", got, w.expected.After.FilterValues))
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC027-005 %s", strings.Join(bad, "; "))
	}
	return nil
}

// A-SC027-006
func (w *filterWorld) equalsFullRebuild() error {
	pages, _, err := w.updatePages()
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(pages))
	for k := range pages {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var changes []build.Change
	for _, k := range keys {
		changes = append(changes, upsertOf(k, pages[k]))
	}
	_, full, _, err := w.open(nil, changes, build.MemorySink{})
	if err != nil {
		return err
	}
	var bad []string
	all := append(append([]filterRequest{}, w.expected.Requests...), w.expected.After.Requests...)
	for _, r := range all {
		q := requestOf(r, w.expected.Profile)
		q.Facets = true
		a, errA := w.after.Query(context.Background(), q)
		b, errB := full.Query(context.Background(), q)
		if errA != nil || errB != nil {
			bad = append(bad, fmt.Sprintf("%s: %v / %v", r.ID, errA, errB))
			continue
		}
		for i := range a.Results {
			resolved, err := w.after.ResolveReference(context.Background(), a.Results[i].Reference())
			if err != nil {
				return err
			}
			a.Results[i].URL = resolved.URL
		}
		for i := range b.Results {
			resolved, err := full.ResolveReference(context.Background(), b.Results[i].Reference())
			if err != nil {
				return err
			}
			b.Results[i].URL = resolved.URL
		}
		if !reflect.DeepEqual(urlsOf(a.Results), urlsOf(b.Results)) || !reflect.DeepEqual(a.Facets, b.Facets) {
			bad = append(bad, fmt.Sprintf("%s: incremental %v %v, full %v %v", r.ID, urlsOf(a.Results), a.Facets, urlsOf(b.Results), b.Facets))
		}
		for i := range a.Results {
			if i < len(b.Results) && a.Results[i].Score != b.Results[i].Score {
				bad = append(bad, fmt.Sprintf("%s: score of %s %v, full %v", r.ID, a.Results[i].URL, a.Results[i].Score, b.Results[i].Score))
			}
		}
	}
	fa, errA := w.after.FilterValues(context.Background(), w.expected.Profile)
	fb, errB := full.FilterValues(context.Background(), w.expected.Profile)
	if errA != nil || errB != nil || !reflect.DeepEqual(fa, fb) {
		bad = append(bad, fmt.Sprintf("filter values: incremental %v (%v), full %v (%v)", fa, errA, fb, errB))
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC027-006 %s", strings.Join(bad, "; "))
	}
	return nil
}

// A-SC027-007
func (w *filterWorld) conflictFails(code string) error {
	if code != w.expected.Conflict.Code {
		return fmt.Errorf("scenario code %s, fixture code %s", code, w.expected.Conflict.Code)
	}
	var changes []build.Change
	for k, f := range w.expected.Conflict.Upsert {
		e, err := w.extract(k, f)
		if err != nil {
			return err
		}
		changes = append(changes, upsertOf(k, e))
	}
	_, err := build.Prepare(context.Background(), w.plan.Candidate, changes, build.MemorySink{})
	if string(build.CodeOf(err)) != code {
		return fmt.Errorf("A-SC027-007 conflicting sort type gave %v, want %s", err, code)
	}
	return nil
}

// A-SC027-009 / TSURI-009.26
func (w *filterWorld) occurrenceStorage() error {
	var changes []build.Change
	for _, name := range []string{"alpha", "bravo"} {
		e, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body><p>heron heron heron heron heron</p></body></html>`))
		if err != nil {
			return err
		}
		changes = append(changes, upsertOf(name, e))
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), state.New("occurrence-storage", build.Defaults(state.Options{})), changes, sink)
	if err != nil {
		return err
	}
	sink["head.json"] = p.Head
	e, err := search.Open(context.Background(), &search.MapFetcher{Files: sink})
	if err != nil {
		return err
	}
	query := func() ([]search.Result, error) { return e.Search(context.Background(), "heron", "en") }
	check := func(rs []search.Result) error {
		if len(rs) != 2 {
			return fmt.Errorf("A-SC027-009 got %d results", len(rs))
		}
		for i, r := range rs {
			if r.DocID != uint32(i) || r.URL != "" || len(r.Positions) != 5 || cap(r.Positions) != 5 || len(r.Weights) != 5 || cap(r.Weights) != 5 {
				return fmt.Errorf("A-SC027-009 result %d URL %s positions len/cap=%d/%d weights=%d/%d", i, r.URL, len(r.Positions), cap(r.Positions), len(r.Weights), cap(r.Weights))
			}
			for j, p := range r.Positions {
				if p != uint32(j) || r.Weights[j] != 24 {
					return fmt.Errorf("A-SC027-009 occurrence %d/%d", i, j)
				}
			}
		}
		return nil
	}
	first, err := query()
	if err != nil {
		return err
	}
	if err = check(first); err != nil {
		return err
	}
	second, err := query()
	if err != nil {
		return err
	}
	if err = check(first); err != nil {
		return err
	}
	if err = check(second); err != nil {
		return err
	}
	first[0].Positions[0] = 999
	first[0].Weights[0] = 999
	if first[1].Positions[0] != 0 || first[1].Weights[0] != 24 {
		return fmt.Errorf("A-SC027-009 results share storage")
	}
	if err = check(second); err != nil {
		return err
	}
	third, err := query()
	if err != nil {
		return err
	}
	return check(third)
}

func initializeFilterSteps(ctx *godog.ScenarioContext, root string) {
	w := &filterWorld{root: root}
	ctx.Step(`^result occurrence slices are exact-sized and isolated across results and repeated queries$`, w.occurrenceStorage)
	ctx.Step(`^the filter fixture pages in "([^"]*)"$`, w.fixturePages)
	ctx.Step(`^I extract them and build a generation with one filter key per leaf$`, w.buildAll)
	ctx.Step(`^each page's fields equal the reviewed fields in "[^"]*"$`, w.fieldsMatch)
	ctx.Step(`^the reviewed requests return the reviewed URLs in the reviewed order$`, w.requestsMatch)
	ctx.Step(`^the reviewed facet and whole-profile counts are returned$`, w.countsMatch)
	ctx.Step(`^a request filtering on "([^"]*)" "([^"]*)" loads only that filter key's leaf$`, w.onlyNamedLeaf)
	ctx.Step(`^I apply the reviewed update and rebuild incrementally$`, w.applyUpdate)
	ctx.Step(`^the reviewed post-update requests and counts are returned$`, w.afterMatches)
	ctx.Step(`^every reviewed request returns the same results as a full rebuild of the updated pages$`, w.equalsFullRebuild)
	ctx.Step(`^giving a live number sort field a string value fails with "([^"]*)"$`, w.conflictFails)
}
