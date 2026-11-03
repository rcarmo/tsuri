package querydriver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

type differentialSequence struct {
	Schema string `json:"schema"`
	Steps  []struct {
		Name   string   `json:"name"`
		Upsert []string `json:"upsert"`
		Remove []string `json:"remove"`
	} `json:"steps"`
	Final []string `json:"final"`
}
type differentialRequest struct {
	ID           string                    `json:"id"`
	Kind         string                    `json:"kind"`
	Profile      string                    `json:"profile"`
	Text         string                    `json:"text"`
	Filters      []search.Filter           `json:"filters"`
	Sort         *search.Sort              `json:"sort"`
	Ordered      bool                      `json:"ordered"`
	Facets       bool                      `json:"facets"`
	Before       []string                  `json:"before"`
	After        []string                  `json:"after"`
	FacetsBefore map[string]map[string]int `json:"facets_before"`
	FacetsAfter  map[string]map[string]int `json:"facets_after"`
}

func (q differentialRequest) request() search.Request {
	profile := q.Profile
	if profile == "" {
		profile = "en"
	}
	return search.Request{Text: q.Text, Profile: profile, Filters: q.Filters, Sort: q.Sort, Facets: q.Facets}
}

type differentialSite struct {
	manifest *format.Manifest
	store    *state.Store
	engine   *search.Engine
	root     *state.Snapshot
	live     map[string]analysis.Extraction
	ids      map[string]uint32
}
type differentialRow struct {
	URL       string
	Positions []uint32
	Locations []search.FieldLocation
	Excerpt   string
	Score     float64
}
type differentialObservation struct {
	Rows   []differentialRow
	Total  int
	Facets map[string]map[string]int
}
type differentialWorld struct {
	root, tmp   string
	seq         differentialSequence
	queries     []differentialRequest
	metadata    []string
	incr, full  *differentialSite
	left, right map[string]differentialObservation
}

func strictDifferential(path string, out any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(out); err != nil {
		return err
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("differential trailing JSON: %v", err)
	}
	return nil
}
func (w *differentialWorld) differentialSequence() error {
	dir := filepath.Join(w.root, "testdata", "fixtures", "differential")
	if err := strictDifferential(filepath.Join(dir, "sequence.json"), &w.seq); err != nil {
		return err
	}
	var qs struct {
		Schema   string                `json:"schema"`
		Requests []differentialRequest `json:"requests"`
	}
	if err := strictDifferential(filepath.Join(dir, "queries.json"), &qs); err != nil {
		return err
	}
	if w.seq.Schema != "tsuri-differential-fixtures-v1" || len(w.seq.Steps) != 5 || len(w.seq.Final) != 3 || qs.Schema != "tsuri-differential-queries-v1" || len(qs.Requests) != 13 {
		return fmt.Errorf("differential fixture cardinality/schema")
	}
	for i, q := range qs.Requests {
		if q.ID != fmt.Sprintf("Q%02d", i+1) {
			return fmt.Errorf("differential request ID %s", q.ID)
		}
	}
	w.queries = qs.Requests
	meta := map[string]bool{}
	for _, file := range w.seq.Final {
		_, e, err := w.fixture(file)
		if err != nil {
			return err
		}
		if e.Fields != nil {
			for key := range e.Fields.Meta {
				if key != "title" {
					meta[key] = true
				}
			}
		}
	}
	for key := range meta {
		w.metadata = append(w.metadata, key)
	}
	sort.Strings(w.metadata)
	base := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(base) {
		return fmt.Errorf("differential requires scoped absolute scratch")
	}
	var err error
	w.tmp, err = os.MkdirTemp(base, "differential-")
	return err
}
func (w *differentialWorld) fixture(file string) (string, analysis.Extraction, error) {
	if filepath.Base(file) != file || !strings.HasSuffix(file, ".html") {
		return "", analysis.Extraction{}, fmt.Errorf("invalid differential fixture name")
	}
	key := strings.SplitN(strings.TrimSuffix(file, ".html"), "-", 2)[0]
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "differential", file))
	if err != nil {
		return "", analysis.Extraction{}, err
	}
	e, err := analysis.ExtractHTML(key, b)
	return key, e, err
}
func (w *differentialWorld) newSite(name string) (*differentialSite, error) {
	if !filepath.IsAbs(w.tmp) {
		return nil, fmt.Errorf("differential scratch not initialised")
	}
	dir := filepath.Join(w.tmp, name)
	store, err := state.Open(filepath.Join(dir, "private"), filepath.Join(dir, "public"))
	return &differentialSite{store: store, live: map[string]analysis.Extraction{}}, err
}
func (w *differentialWorld) apply(site *differentialSite, files, removals []string, complete bool) error {
	ctx := context.Background()
	live := map[string]analysis.Extraction{}
	if !complete {
		for k, v := range site.live {
			live[k] = v
		}
	}
	var changes []build.Change
	for _, file := range files {
		key, e, err := w.fixture(file)
		if err != nil {
			return err
		}
		live[key] = e
		changes = append(changes, build.Change{Upsert: &build.Document{SourceKey: key, URL: "/" + key + ".html", Title: key, Extraction: e}})
	}
	for _, key := range removals {
		delete(live, key)
		changes = append(changes, build.Change{Remove: key})
	}
	metadata := slices.Clone(w.metadata)
	plan, err := build.Prepare(ctx, site.store, build.ChangeSet{Changes: changes, Complete: complete}, build.Options{Lineage: "differential-" + filepath.Base(filepath.Dir(site.store.OutputDir())), Config: state.Config{Metadata: metadata}})
	if err != nil {
		return err
	}
	host, err := publish.NewLocalHost(ctx, site.store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return err
	}
	receipt, pubErr := publish.Publish(ctx, site.store, host, plan, publish.Options{Verify: publish.VerifyCandidate})
	if err = errors.Join(pubErr, host.Close()); err != nil {
		return err
	}
	if receipt == nil || !receipt.Verified || receipt.DryRun {
		return fmt.Errorf("differential publication has no verified receipt")
	}
	if err = site.store.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
		return err
	}
	site.root, err = site.store.Root(ctx)
	if err != nil {
		return err
	}
	if site.root == nil || site.root.Pointer.Manifest != plan.Pointer.Manifest {
		return fmt.Errorf("differential private root was not promoted")
	}
	objects, err := filterFiles(site.store.OutputDir())
	if err != nil {
		return err
	}
	if !bytes.Equal(objects["head.json"], plan.Head) {
		return fmt.Errorf("differential hosted head differs")
	}
	fetch := &fixtureFetcher{files: objects}
	if _, err = search.Verify(ctx, fetch); err != nil {
		return err
	}
	site.engine, err = search.Open(ctx, fetch)
	if err != nil {
		return err
	}
	manifestRecord, err := format.DecodeRecord(objects[site.root.Pointer.Manifest.Path()], site.root.Pointer.Manifest, format.Context{})
	if err != nil {
		return err
	}
	site.manifest = manifestRecord.(*format.Manifest)
	if site.engine.Generation() != site.root.Pointer.Manifest.Digest {
		return fmt.Errorf("differential engine generation differs from committed root")
	}
	site.live = live
	keys := make([]string, 0, len(live))
	for key := range live {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	site.ids = map[string]uint32{}
	collection := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	for _, key := range keys {
		item, present, err := tree.Lookup(ctx, site.store.Fetch, collection, site.root.Pointer.Keys.Native(), format.TextKey(key))
		if err != nil {
			return err
		}
		if !present {
			return fmt.Errorf("live key %s missing from durable root", key)
		}
		value, err := collection.Value(item)
		if err != nil {
			return err
		}
		site.ids[key] = value.(format.KeyRow).DocID
	}
	return nil
}
func (w *differentialWorld) applyIncrementally() error {
	var err error
	w.incr, err = w.newSite("incremental")
	if err != nil {
		return err
	}
	for _, step := range w.seq.Steps {
		if err = w.apply(w.incr, step.Upsert, step.Remove, false); err != nil {
			return fmt.Errorf("differential step %s: %w", step.Name, err)
		}
	}
	return nil
}
func (w *differentialWorld) buildFromScratch() error {
	var err error
	w.full, err = w.newSite("full")
	if err != nil {
		return err
	}
	return w.apply(w.full, w.seq.Final, nil, true)
}
func observeDifferential(e *search.Engine, q differentialRequest) (differentialObservation, error) {
	ctx := context.Background()
	var out differentialObservation
	response, err := e.Query(ctx, q.request())
	if err != nil {
		return out, err
	}
	out.Total = response.Total
	out.Facets = response.Facets
	for _, r := range response.Results {
		resolved, fragment, err := e.Data(ctx, r.Reference())
		if err != nil {
			return out, err
		}
		if fragment == nil {
			return out, fmt.Errorf("missing differential body fragment")
		}
		excerpt := search.MakeExcerpt(fragment, r.Positions, search.DefaultWindow)
		b, err := json.Marshal(excerpt)
		if err != nil {
			return out, err
		}
		out.Rows = append(out.Rows, differentialRow{URL: resolved.URL, Positions: slices.Clone(r.Positions), Locations: r.Reference().Locations, Excerpt: string(b), Score: r.Score})
	}
	if !q.Ordered && q.Sort == nil {
		sort.Slice(out.Rows, func(i, j int) bool { return out.Rows[i].URL < out.Rows[j].URL })
	}
	return out, nil
}
func (w *differentialWorld) observations() error {
	w.left = map[string]differentialObservation{}
	w.right = map[string]differentialObservation{}
	for _, q := range w.queries {
		for _, side := range []struct {
			site *differentialSite
			out  map[string]differentialObservation
		}{{w.incr, w.left}, {w.full, w.right}} {
			o, err := observeDifferential(side.site.engine, q)
			if err != nil {
				return fmt.Errorf("%s: %w", q.ID, err)
			}
			side.out[q.ID] = o
		}
	}
	return nil
}
func differentialURLs(o differentialObservation) []string {
	out := []string{}
	for _, row := range o.Rows {
		out = append(out, row.URL)
	}
	return out
}
func (w *differentialWorld) compare(id string, fn func(differentialRequest, differentialObservation, differentialObservation) error) error {
	positives := 0
	for _, q := range w.queries {
		positives += len(q.After)
		a, okA := w.left[q.ID]
		b, okB := w.right[q.ID]
		if !okA || !okB {
			return fmt.Errorf("%s missing observation for %s", id, q.ID)
		}
		for _, o := range []differentialObservation{a, b} {
			want := slices.Clone(q.After)
			if !q.Ordered && q.Sort == nil {
				sort.Strings(want)
			}
			got := differentialURLs(o)
			if o.Total != len(q.After) || !slices.Equal(got, want) {
				return fmt.Errorf("%s %s independent URLs/total: %v/%d, want %v/%d", id, q.ID, got, o.Total, want, len(q.After))
			}
			if q.Facets && !reflect.DeepEqual(o.Facets, q.FacetsAfter) && (len(o.Facets) != 0 || len(q.FacetsAfter) != 0) {
				return fmt.Errorf("%s %s independent facet counts", id, q.ID)
			}
		}
		if err := fn(q, a, b); err != nil {
			return fmt.Errorf("%s %s: %w", id, q.ID, err)
		}
	}
	if len(w.queries) != 13 || positives == 0 {
		return fmt.Errorf("%s incomplete independent positive query set", id)
	}
	return nil
}
func (w *differentialWorld) resultsAgree() error {
	if err := w.observations(); err != nil {
		return fmt.Errorf("A-SC011-001 %w", err)
	}
	return w.resultsCompared()
}
func (w *differentialWorld) resultsCompared() error {
	return w.compare("A-SC011-001", func(_ differentialRequest, a, b differentialObservation) error {
		if len(a.Rows) != len(b.Rows) || !reflect.DeepEqual(a.Facets, b.Facets) {
			return fmt.Errorf("result/facet cardinality")
		}
		for i, x := range a.Rows {
			y := b.Rows[i]
			if x.URL != y.URL || !slices.Equal(x.Positions, y.Positions) || !reflect.DeepEqual(x.Locations, y.Locations) || x.Excerpt != y.Excerpt {
				return fmt.Errorf("canonical locations/excerpts differ for %s", x.URL)
			}
		}
		return nil
	})
}
func (w *differentialWorld) scoresAgree() error {
	positive := 0
	err := w.compare("A-SC011-002", func(q differentialRequest, a, b differentialObservation) error {
		for i, row := range a.Rows {
			x, y := row.Score, b.Rows[i].Score
			if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) || x < 0 || y < 0 {
				return fmt.Errorf("non-finite/negative score")
			}
			if q.Text != "" {
				if x <= 0 || y <= 0 {
					return fmt.Errorf("non-positive text score")
				}
				positive++
			}
			if math.Abs(x-y) > 1e-9*math.Max(math.Abs(x), math.Abs(y)) {
				return fmt.Errorf("score mismatch for %s", row.URL)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if positive == 0 {
		return fmt.Errorf("A-SC011-002 no positive scores compared")
	}
	return nil
}
func (w *differentialWorld) statisticsLive() error {
	wantDocuments := map[string]uint32{}
	wantWords := map[string]map[string]uint64{}
	wantFieldDocs := map[string]map[string]uint32{}
	for _, file := range w.seq.Final {
		key, e, err := w.fixture(file)
		if err != nil {
			return err
		}
		profile := analysis.ProfileFor(e.Language).Name
		analysed, err := index.AnalyseDocument(context.Background(), profile, w.full.root.Pointer.Config.Metadata, index.Document{URL: "/" + key + ".html", Title: key, Extraction: e})
		if err != nil {
			return err
		}
		wantDocuments[profile]++
		if wantWords[profile] == nil {
			wantWords[profile] = map[string]uint64{}
			wantFieldDocs[profile] = map[string]uint32{}
		}
		for _, field := range analysed.Fields {
			wantWords[profile][field.Name] += uint64(field.Analysis.WordCount)
			if field.Analysis.WordCount > 0 {
				wantFieldDocs[profile][field.Name]++
			}
		}
	}
	for _, site := range []*differentialSite{w.incr, w.full} {
		if len(site.ids) != len(w.seq.Final) {
			return fmt.Errorf("A-SC011-003 live key count")
		}
		gotDocs := map[string]uint32{}
		gotWords := map[string]map[string]uint64{}
		gotFieldDocs := map[string]map[string]uint32{}
		for _, profile := range site.manifest.Profiles {
			gotDocs[profile.Name] = profile.Documents
			gotWords[profile.Name] = map[string]uint64{}
			gotFieldDocs[profile.Name] = map[string]uint32{}
			for _, field := range profile.Fields {
				gotWords[profile.Name][field.Name] = field.TotalWords
				if field.Documents > 0 {
					gotFieldDocs[profile.Name][field.Name] = field.Documents
				}
			}
		}
		if !reflect.DeepEqual(wantDocuments, gotDocs) || !reflect.DeepEqual(wantWords, gotWords) || !reflect.DeepEqual(wantFieldDocs, gotFieldDocs) {
			return fmt.Errorf("A-SC011-003 profile statistics %v/%v, want %v/%v", gotDocs, gotWords, wantDocuments, wantWords)
		}
	}
	return nil
}
func (w *differentialWorld) registriesDiffer() error {
	if reflect.DeepEqual(w.incr.ids, w.full.ids) || w.incr.root.Pointer.Manifest == w.full.root.Pointer.Manifest || w.incr.root.Pointer.IDs.Next <= w.full.root.Pointer.IDs.Next {
		return fmt.Errorf("A-SC011-004 independent durable IDs do not differ")
	}
	ctx := context.Background()
	collection := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	_, present, err := tree.Lookup(ctx, w.incr.store.Fetch, collection, w.incr.root.Pointer.Keys.Native(), format.TextKey("p3"))
	if err != nil {
		return err
	}
	if present {
		return fmt.Errorf("A-SC011-004 removed p3 remains live")
	}
	found := false
	for _, row := range w.incr.root.Pointer.IDs.Quarantine {
		if row.Key == "p3" {
			if row.ID != 2 || row.Revision == 0 {
				return fmt.Errorf("A-SC011-004 wrong quarantined p3 identity")
			}
			found = true
			for _, id := range w.incr.ids {
				if id == row.ID {
					return fmt.Errorf("A-SC011-004 quarantined ID reused")
				}
			}
		}
	}
	if !found {
		return fmt.Errorf("A-SC011-004 removed p3 is not quarantined")
	}
	return nil
}

func InitialiseDifferential(ctx *godog.ScenarioContext, root string) {
	w := &differentialWorld{root: root}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		*w = differentialWorld{root: root}
		return c, nil
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.tmp != "" {
			return c, os.RemoveAll(w.tmp)
		}
		return c, nil
	})
	ctx.Step(`^a fixture sequence with insertion, replacement, removal, language change and new metadata fields$`, w.differentialSequence)
	ctx.Step(`^I publish the sequence incrementally with verified commits and durable ID roots$`, w.applyIncrementally)
	ctx.Step(`^I build the final live corpus from scratch under the same semantic profile$`, w.buildFromScratch)
	ctx.Step(`^canonical result URLs, ordering, filter counts, phrase matches and excerpts agree for every fixture query$`, w.resultsAgree)
	ctx.Step(`^scores agree within the specified numerical tolerance$`, w.scoresAgree)
	ctx.Step(`^all corpus statistics describe only the final live documents$`, w.statisticsLive)
	ctx.Step(`^the independent live ID assignments differ and removed p3 remains quarantined$`, w.registriesDiffer)
}
