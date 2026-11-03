//go:build bdd

package querydriver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"github.com/cucumber/godog"
)

type fixtureFetcher struct {
	files map[string][]byte
	calls []string
}

func (f *fixtureFetcher) Fetch(_ context.Context, path string, limit int64) ([]byte, error) {
	f.calls = append(f.calls, path)
	b, ok := f.files[path]
	if !ok {
		return nil, fmt.Errorf("missing fixture object %s", path)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("fixture object %s exceeds fetch limit", path)
	}
	return append([]byte(nil), b...), nil
}

type compactWorld struct {
	files     map[string][]byte
	f         *fixtureFetcher
	e         *search.Engine
	manifest  format.Manifest
	results   []search.Result
	r         *search.Result
	pagePaths map[string]bool
}

// numericLeaf follows stored descriptors independently of the search engine.
func (w *compactWorld) numericLeaf(root format.Root, id uint32) ([]string, format.Record, error) {
	profile := w.manifest.Profiles[0]
	var paths []string
	for {
		var selected *format.Descriptor
		for _, entry := range root.Entries {
			if entry.Low.ID <= id && id <= entry.High.ID {
				d := entry.Child
				selected = &d
				break
			}
		}
		if selected == nil {
			return nil, nil, fmt.Errorf("fixture has no numeric route for %d", id)
		}
		paths = append(paths, selected.Path())
		r, err := format.DecodeRecord(w.files[selected.Path()], *selected, format.Context{Profile: profile.Name})
		if err != nil {
			return nil, nil, err
		}
		if node, ok := r.(*format.Node); ok {
			root = format.Root(*node)
			continue
		}
		return paths, r, nil
	}
}

func (w *compactWorld) valuesRoute(id uint32) ([]string, format.ValueRow, error) {
	paths, record, err := w.numericLeaf(w.manifest.Profiles[0].Values, id)
	if err != nil {
		return nil, format.ValueRow{}, err
	}
	leaf, ok := record.(*format.ValuesLeaf)
	if !ok {
		return nil, format.ValueRow{}, fmt.Errorf("unexpected values record %T", record)
	}
	var current uint32
	for _, row := range leaf.Rows {
		current += row.DocDelta
		if current == id {
			return paths, row, nil
		}
	}
	return nil, format.ValueRow{}, fmt.Errorf("values leaf lacks %d", id)
}

func (w *compactWorld) build() error {
	var docs []index.Document
	for i, name := range []string{"alpha", "beta", "gamma"} {
		x, err := analysis.ExtractText("heron bird heron", "en", 24)
		if err != nil {
			return err
		}
		x.Fields = &analysis.Fields{Filters: map[string][]string{"kind": {"note"}}}
		docs = append(docs, index.Document{ID: uint32(i), URL: "/" + name + ".html", Title: name, Extraction: x})
	}
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "compact", Revision: 1}, docs)
	if err != nil {
		return err
	}
	w.manifest = g.Manifest
	if len(w.manifest.Profiles) != 1 {
		return fmt.Errorf("compact fixture has %d profiles", len(w.manifest.Profiles))
	}
	w.files = map[string][]byte{}
	for _, obj := range g.Objects {
		w.files[obj.Descriptor.Path()] = obj.Stored
	}
	head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: g.ManifestObject.Descriptor.Path(), Digest: g.ManifestObject.Descriptor.Digest, Size: g.ManifestObject.Descriptor.StoredSize}})
	if err != nil {
		return err
	}
	w.files["head.json"] = head
	w.pagePaths = map[string]bool{}
	for _, doc := range docs {
		paths, row, err := w.valuesRoute(doc.ID)
		if err != nil {
			return err
		}
		if row.URL != doc.URL {
			return fmt.Errorf("wrong reviewed URL for %d: %s", doc.ID, row.URL)
		}
		for _, path := range paths {
			w.pagePaths[path] = true
		}
		w.pagePaths[row.Fragment.Path()] = true
	}
	w.f = &fixtureFetcher{files: w.files}
	w.e, err = search.OpenWith(context.Background(), w.f, search.Options{CacheBytes: -1})
	w.f.calls = nil
	return err
}

func (w *compactWorld) query() error {
	r, err := w.e.Query(context.Background(), search.Request{Text: "heron", Profile: w.manifest.Profiles[0].Name})
	if err != nil {
		return err
	}
	w.results = r.Results
	if r.Total != 3 || len(r.Results) != 3 {
		return fmt.Errorf("A-SC030-001 total=%d results=%d", r.Total, len(r.Results))
	}
	w.r = &r.Results[0]
	return nil
}

func (w *compactWorld) noPageFetches(id string) error {
	for _, path := range w.f.calls {
		if w.pagePaths[path] {
			return fmt.Errorf("%s eagerly fetched page object %s", id, path)
		}
	}
	return nil
}

func (w *compactWorld) compactAndOwned() error {
	if err := w.noPageFetches("A-SC030-001"); err != nil {
		return err
	}
	for _, r := range w.results {
		if r.URL != "" || !reflect.DeepEqual(r.Positions, []uint32{0, 2}) || !reflect.DeepEqual(r.Weights, []float64{24, 24}) || r.Reference().WordCount != 3 {
			return fmt.Errorf("A-SC030-001 compact result: %+v", r)
		}
		if cap(r.Positions) != len(r.Positions) || cap(r.Weights) != len(r.Weights) {
			return errors.New("A-SC030-001 result slices have spare capacity")
		}
		ref := r.Reference()
		if len(ref.Locations) != 1 || ref.Locations[0].Field != "body" || !reflect.DeepEqual(ref.Locations[0].Positions, []uint32{0, 2}) || !reflect.DeepEqual(ref.Locations[0].Weights, []float64{24, 24}) {
			return fmt.Errorf("A-SC030-001 field-local locations: %+v", ref)
		}
		if cap(ref.Positions) != len(ref.Positions) || cap(ref.Weights) != len(ref.Weights) || cap(ref.Locations) != len(ref.Locations) || cap(ref.Locations[0].Positions) != len(ref.Locations[0].Positions) || cap(ref.Locations[0].Weights) != len(ref.Locations[0].Weights) {
			return errors.New("A-SC030-001 reference slices have spare capacity")
		}
		ref.Positions[0], ref.Weights[0] = 99, 99
		ref.Locations[0].Positions[0], ref.Locations[0].Weights[0] = 99, 99
		fresh := r.BorrowedReference()
		if r.Positions[0] != 0 || r.Weights[0] != 24 || fresh.Locations[0].Positions[0] != 0 || fresh.Locations[0].Weights[0] != 24 {
			return errors.New("A-SC030-001 owned reference aliases a result")
		}
	}
	owned := w.r.Reference()
	w.r.Positions[0], w.r.Weights[0] = 99, 99
	if owned.Positions[0] != 0 || owned.Weights[0] != 24 || owned.Locations[0].Positions[0] != 0 || owned.Locations[0].Weights[0] != 24 {
		return errors.New("A-SC030-001 result mutation altered an owned reference")
	}
	w.r.Positions[0], w.r.Weights[0] = 0, 24
	w.f.calls = nil
	return nil
}

func (w *compactWorld) ties() error {
	for i, r := range w.results {
		if r.DocID != uint32(i) || r.Score != w.results[0].Score {
			return fmt.Errorf("A-SC030-002 tie order at %d: ID %d score %v", i, r.DocID, r.Score)
		}
	}
	return nil
}

func (w *compactWorld) membershipOnly() error {
	w.f.calls = nil
	page, err := w.e.Query(context.Background(), search.Request{Profile: w.manifest.Profiles[0].Name, Filters: []search.Filter{{Field: "kind", Any: []string{"note"}}}, Page: &search.Page{Limit: 1}})
	if err != nil {
		return err
	}
	if len(page.Results) != 1 || page.Total != 3 || page.Results[0].DocID != 0 || page.Results[0].URL != "" || len(page.Results[0].Locations) != 0 || len(page.Results[0].Positions) != 0 || len(page.Results[0].Weights) != 0 {
		return fmt.Errorf("A-SC030-005 wrong filtered page: %+v", page)
	}
	root := w.manifest.Profiles[0].Filters
	if root.Level != 1 || len(root.Entries) != 1 {
		return errors.New("A-SC030-005 reviewed membership fixture is not a single leaf")
	}
	if !reflect.DeepEqual(w.f.calls, []string{root.Entries[0].Child.Path()}) {
		return fmt.Errorf("A-SC030-005 expected only membership reads, got %v", w.f.calls)
	}
	return nil
}

func (w *compactWorld) dataOwnedByRequester() error {
	ctx := context.Background()
	w.f.calls = nil
	result, fragment, err := w.e.Data(ctx, w.r.Reference())
	if err != nil {
		return err
	}
	if result.URL != "/alpha.html" || result.Reference().WordCount != 3 || w.r.URL != "" || fragment == nil || fragment.Text != "heron bird heron" || len(fragment.Spans) != 3 {
		return fmt.Errorf("A-SC030-003 requested page data: %+v, fragment %+v", result, fragment)
	}
	paths, value, err := w.valuesRoute(w.r.DocID)
	if err != nil {
		return err
	}
	statsPaths, _, err := w.numericLeaf(w.manifest.Profiles[0].Stats, w.r.DocID)
	if err != nil {
		return err
	}
	paths = append(paths, statsPaths...)
	paths = append(paths, value.Fragment.Path())
	got := append([]string(nil), w.f.calls...)
	sort.Strings(paths)
	sort.Strings(got)
	if !reflect.DeepEqual(got, paths) {
		return fmt.Errorf("A-SC030-003 got reads %v, expected exact route %v", got, paths)
	}
	result.Locations[0].Positions[0], result.Locations[0].Weights[0] = 99, 99
	fragment.Text, fragment.Spans[0].Start = "caller mutation", 99
	if w.r.Positions[0] != 0 || w.r.Locations[0].Positions[0] != 0 || w.r.Locations[0].Weights[0] != 24 {
		return errors.New("A-SC030-003 resolved locations alias a compact result")
	}
	again, display, err := w.e.Data(ctx, w.r.Reference())
	if err != nil {
		return err
	}
	if again.URL != "/alpha.html" || len(again.Locations) != 1 || !reflect.DeepEqual(again.Locations[0].Positions, []uint32{0, 2}) || !reflect.DeepEqual(again.Locations[0].Weights, []float64{24, 24}) || display == nil || display.Text != "heron bird heron" || len(display.Spans) != 3 || display.Spans[0].Start != 0 {
		return errors.New("A-SC030-003 caller mutation leaked into a later data request")
	}
	bad := w.r.Reference()
	bad.DocID = 99
	if _, err := w.e.ResolveReference(ctx, bad); search.CodeOf(err) != format.CodeInvalid {
		return fmt.Errorf("A-SC030-003 out-of-route reference: %v", err)
	}
	bad = w.r.Reference()
	bad.WordCount++
	if _, err := w.e.ResolveReference(ctx, bad); search.CodeOf(err) != format.CodeInvalid {
		return fmt.Errorf("A-SC030-003 fabricated word count: %v", err)
	}
	next := w.manifest
	next.Revision = 2
	stored, descriptor, err := format.Encode(&next)
	if err != nil {
		return err
	}
	w.files[descriptor.Path()] = stored
	w.files["head.json"], err = format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: descriptor.Path(), Digest: descriptor.Digest, Size: descriptor.StoredSize}})
	if err != nil {
		return err
	}
	other, err := search.OpenWith(ctx, w.f, search.Options{CacheBytes: -1})
	if err != nil {
		return err
	}
	if _, err = other.ResolveReference(ctx, w.r.Reference()); search.CodeOf(err) != search.CodeInconsistent {
		return fmt.Errorf("A-SC030-003 reference survived generation replacement: %v", err)
	}
	return nil
}

func (w *compactWorld) explicitPage() error {
	w.f.calls = nil
	page, err := w.e.Query(context.Background(), search.Request{Text: "heron", Profile: w.manifest.Profiles[0].Name, Page: &search.Page{Offset: 1, Limit: 1}})
	if err != nil {
		return err
	}
	if len(page.Results) != 1 || page.Total != 3 || page.Results[0].DocID != 1 || !reflect.DeepEqual(page.Results[0].Positions, []uint32{0, 2}) || page.Results[0].Reference().WordCount != 3 {
		return fmt.Errorf("A-SC030-004 wrong selected page: %+v", page)
	}
	return w.noPageFetches("A-SC030-004")
}

// Initialise registers the canonical compact-query acceptance scenario.
func Initialise(ctx *godog.ScenarioContext) {
	var w compactWorld
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { w = compactWorld{}; return c, nil })
	ctx.Step(`^a compact query fixture with three identical matching pages$`, w.build)
	ctx.Step(`^I query every matching page without a display lookup$`, w.query)
	ctx.Step(`^initial results contain document IDs scores and owned body and field-local matching locations but no URLs$`, w.compactAndOwned)
	ctx.Step(`^equal scores are ordered by document ID ascending$`, w.ties)
	ctx.Step(`^a filter-only engine page reads membership without stats values or fragments$`, w.membershipOnly)
	ctx.Step(`^requesting one result fetches only its stats and values routes and fragment with the original generation reference$`, w.dataOwnedByRequester)
	ctx.Step(`^an explicit engine page returns only selected matching locations while retaining the exact total$`, w.explicitPage)
}
