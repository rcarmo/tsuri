package querydriver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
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

type filterWorld struct {
	root     string
	expected filterExpected
	pages    map[string]analysis.Extraction
	plan     *build.Plan
	tmp      string
	store    *state.Store
	ids      map[string]uint32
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
	return build.Change{Upsert: &build.Document{SourceKey: key, URL: "/" + key + ".html", Title: key, Extraction: e}}
}

func (w *filterWorld) fixturePages(dir string) error {
	b, err := os.ReadFile(filepath.Join(w.root, dir, "expected.json"))
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&w.expected); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("filter fixture trailing input: %v", err)
	}
	if w.expected.Schema != "tsuri-filter-fixtures-v1" || w.expected.Profile != "en" || len(w.expected.Pages) != 5 {
		return fmt.Errorf("unexpected filter fixture contract")
	}
	w.pages = map[string]analysis.Extraction{}
	for _, k := range w.expected.Pages {
		if w.pages[k], err = w.extract(k, k+".html"); err != nil {
			return err
		}
	}
	return nil
}

// filterFiles snapshots a fixture tree; comparisons include bytes, not mtimes.
func filterFiles(root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("non-regular filter fixture file %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(path)
		return err
	})
	return files, err
}

func (w *filterWorld) open(changes []build.Change) (*build.Plan, *search.Engine, error) {
	ctx := context.Background()
	plan, err := build.Prepare(ctx, w.store, build.ChangeSet{Changes: changes}, build.Options{Lineage: "filter-fixture"})
	if err != nil {
		return nil, nil, err
	}
	host, err := publish.NewLocalHost(ctx, w.store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return nil, nil, err
	}
	receipt, publishErr := publish.Publish(ctx, w.store, host, plan, publish.Options{Verify: publish.VerifyCandidate})
	if err = errors.Join(publishErr, host.Close()); err != nil {
		return nil, nil, err
	}
	if receipt == nil || !receipt.Verified || receipt.DryRun {
		return nil, nil, fmt.Errorf("filter publication has no verified receipt")
	}
	if err = w.store.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
		return nil, nil, err
	}
	root, err := w.store.Root(ctx)
	if err != nil {
		return nil, nil, err
	}
	if root == nil || root.Pointer.Manifest != plan.Pointer.Manifest {
		return nil, nil, fmt.Errorf("filter publication was not promoted")
	}
	files, err := filterFiles(w.store.OutputDir())
	if err != nil {
		return nil, nil, err
	}
	if !bytes.Equal(files["head.json"], plan.Head) {
		return nil, nil, fmt.Errorf("hosted filter head differs from prepared head")
	}
	eng, err := search.Open(context.Background(), &fixtureFetcher{files: files})
	return plan, eng, err
}

func (w *filterWorld) buildAll() error {
	base := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(base) {
		return fmt.Errorf("filter fixture requires scoped absolute scratch")
	}
	var err error
	w.tmp, err = os.MkdirTemp(base, "filters-")
	if err != nil {
		return err
	}
	w.store, err = state.Open(filepath.Join(w.tmp, "private"), filepath.Join(w.tmp, "public"))
	if err != nil {
		return err
	}
	keys := append([]string{}, w.expected.Pages...)
	sort.Strings(keys)
	w.ids = map[string]uint32{}
	var changes []build.Change
	for i, key := range keys {
		w.ids[key] = uint32(i)
		changes = append(changes, upsertOf(key, w.pages[key]))
	}
	w.plan, w.engine, err = w.open(changes)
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
		if resp.Total != len(r.Results) {
			bad = append(bad, fmt.Sprintf("%s: total %d, want %d", r.ID, resp.Total, len(r.Results)))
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
	x, err := analysis.ExtractText("heron", "en", 24)
	if err != nil {
		return err
	}
	values := []string{value}
	for i := 0; i < 8192; i++ {
		values = append(values, fmt.Sprintf("padding-%06d", i))
	}
	x.Fields = &analysis.Fields{Filters: map[string][]string{field: values}}
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "filter-locality", Revision: 1}, []index.Document{{ID: 0, URL: "/locality.html", Extraction: x}})
	if err != nil {
		return err
	}
	files, err := filterGenerationFiles(g)
	if err != nil {
		return err
	}
	root := g.Manifest.Profiles[0].Filters
	var leaves []string
	var collect func(format.Root) error
	collect = func(r format.Root) error {
		for _, entry := range r.Entries {
			if r.Level == 1 {
				leaves = append(leaves, entry.Child.Path())
				continue
			}
			obj, err := format.DecodeRecord(files[entry.Child.Path()], entry.Child, format.Context{Profile: w.expected.Profile})
			if err != nil {
				return err
			}
			node, ok := obj.(*format.Node)
			if !ok {
				return fmt.Errorf("A-SC027-004 expected filter node")
			}
			if err = collect(format.Root(*node)); err != nil {
				return err
			}
		}
		return nil
	}
	if err = collect(root); err != nil {
		return err
	}
	if len(leaves) < 3 {
		return fmt.Errorf("A-SC027-004 locality fixture has only %d leaves", len(leaves))
	}
	key := field + "\x00" + value
	var route []string
	for {
		found := false
		for _, entry := range root.Entries {
			if key < entry.Low.Text || key > entry.High.Text {
				continue
			}
			found = true
			route = append(route, entry.Child.Path())
			obj, err := format.DecodeRecord(files[entry.Child.Path()], entry.Child, format.Context{Profile: w.expected.Profile})
			if err != nil {
				return err
			}
			if root.Level == 1 {
				leaf, ok := obj.(*format.FilterLeaf)
				if !ok {
					return fmt.Errorf("A-SC027-004 expected filter leaf")
				}
				present := false
				for _, row := range leaf.Memberships {
					if row.Field == field && row.Value == value {
						present = true
						if row.Count != 1 || row.Body.Chunked || !reflect.DeepEqual(row.Body.Docs, []uint32{0}) {
							return fmt.Errorf("A-SC027-004 target membership %+v", row)
						}
					}
				}
				if !present {
					return fmt.Errorf("A-SC027-004 routed leaf lacks target")
				}
				root = format.Root{}
			} else {
				node, ok := obj.(*format.Node)
				if !ok {
					return fmt.Errorf("A-SC027-004 expected route node")
				}
				root = format.Root(*node)
			}
			break
		}
		if !found {
			return fmt.Errorf("A-SC027-004 missing target route")
		}
		if root.Level == 0 {
			break
		}
	}
	f := &fixtureFetcher{files: files}
	fresh, err := search.OpenWith(context.Background(), f, search.Options{CacheBytes: -1})
	if err != nil {
		return err
	}
	f.calls = nil
	response, err := fresh.Query(context.Background(), search.Request{Profile: w.expected.Profile, Filters: []search.Filter{{Field: field, Any: []string{value}}}})
	if err != nil {
		return err
	}
	if response.Total != 1 || len(response.Results) != 1 || response.Results[0].DocID != 0 {
		return fmt.Errorf("A-SC027-004 wrong membership %+v", response)
	}
	if !reflect.DeepEqual(f.calls, route) {
		return fmt.Errorf("A-SC027-004 fetched %v, want only %v (%d leaves)", f.calls, route, len(leaves))
	}
	return nil
}

func filterGenerationFiles(g index.GenerationResult) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, obj := range g.Objects {
		files[obj.Descriptor.Path()] = obj.Stored
	}
	head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: g.ManifestObject.Descriptor.Path(), Digest: g.ManifestObject.Descriptor.Digest, Size: g.ManifestObject.Descriptor.StoredSize}})
	files["head.json"] = head
	return files, err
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
	plan, eng, err := w.open(changes)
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
	docs := []index.Document{}
	for _, key := range keys {
		id, exists := w.ids[key]
		if !exists {
			return fmt.Errorf("A-SC027-006 missing reviewed stable ID for %s", key)
		}
		docs = append(docs, index.Document{ID: id, URL: "/" + key + ".html", Title: key, Extraction: pages[key]})
	}
	generation, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: w.plan.Manifest.Lineage, Revision: w.plan.Manifest.Revision}, docs)
	if err != nil {
		return err
	}
	gotRoots, err := format.CanonicalCBOR(w.plan.Manifest)
	if err != nil {
		return err
	}
	wantRoots, err := format.CanonicalCBOR(generation.Manifest)
	if err != nil {
		return err
	}
	if !bytes.Equal(gotRoots, wantRoots) {
		return fmt.Errorf("A-SC027-006 incremental profile roots differ from complete build")
	}
	files, err := filterGenerationFiles(generation)
	if err != nil {
		return err
	}
	full, err := search.Open(context.Background(), &fixtureFetcher{files: files})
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
	before, snapshotErr := filterFiles(w.tmp)
	if snapshotErr != nil {
		return snapshotErr
	}
	_, err := build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: changes}, build.Options{Lineage: "filter-fixture"})
	if !errors.Is(err, index.ErrSortTypeConflict) || err.Error() != code {
		return fmt.Errorf("A-SC027-007 conflicting sort type gave %v, want %s", err, code)
	}
	after, snapshotErr := filterFiles(w.tmp)
	if snapshotErr != nil {
		return snapshotErr
	}
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("A-SC027-007 rejected sort conflict changed fixture storage")
	}
	return nil
}

// A-SC027-009 / TSURI-009.26
func (w *filterWorld) occurrenceStorage() error {
	var docs []index.Document
	for i, name := range []string{"alpha", "bravo"} {
		e, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body><p>heron heron heron heron heron</p></body></html>`))
		if err != nil {
			return err
		}
		docs = append(docs, index.Document{ID: uint32(i), URL: "/" + name + ".html", Title: name, Extraction: e})
	}
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "occurrence-storage", Revision: 1}, docs)
	if err != nil {
		return err
	}
	files, err := filterGenerationFiles(g)
	if err != nil {
		return err
	}
	e, err := search.Open(context.Background(), &fixtureFetcher{files: files})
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

// InitialiseFilters registers the root SC-027 callbacks.
func InitialiseFilters(ctx *godog.ScenarioContext, root string) {
	w := &filterWorld{root: root}
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.tmp != "" {
			err := os.RemoveAll(w.tmp)
			w.tmp = ""
			return c, err
		}
		return c, nil
	})
	ctx.Step(`^result occurrence slices are exact-sized and isolated across results and repeated queries$`, w.occurrenceStorage)
	ctx.Step(`^the filter fixture pages in "([^"]*)"$`, w.fixturePages)
	ctx.Step(`^I extract them and publish a verified generation$`, w.buildAll)
	ctx.Step(`^each page's fields equal the reviewed fields in "[^"]*"$`, w.fieldsMatch)
	ctx.Step(`^the reviewed requests return the reviewed URLs in the reviewed order$`, w.requestsMatch)
	ctx.Step(`^the reviewed facet and whole-profile counts are returned$`, w.countsMatch)
	ctx.Step(`^a separate filter fixture with at least three leaves reads only the descriptor route for "([^"]*)" "([^"]*)"$`, w.onlyNamedLeaf)
	ctx.Step(`^I apply the reviewed update and rebuild incrementally$`, w.applyUpdate)
	ctx.Step(`^the reviewed post-update requests and counts are returned$`, w.afterMatches)
	ctx.Step(`^every reviewed request returns the same results as a full rebuild of the updated pages$`, w.equalsFullRebuild)
	ctx.Step(`^giving a live number sort field a string value fails with "([^"]*)"$`, w.conflictFails)
}
