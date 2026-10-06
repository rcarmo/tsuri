//go:build bdd

package bdd

import (
	"context"
	"fmt"
	"reflect"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

type compactWorld struct {
	engine  *search.Engine
	fetch   *search.MapFetcher
	results []search.Result
	refs    []search.ResultReference
}

func (w *compactWorld) fixture() error {
	var changes []build.Change
	for _, name := range []string{"alpha", "bravo", "charlie"} {
		ext, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body data-tsuri-filter="tag:marsh"><p>heron river heron</p></body></html>`))
		if err != nil {
			return err
		}
		changes = append(changes, upsertOf(name, ext))
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), state.New("compact-contract", state.Options{DocsPerLeaf: 1, Fanout: 2}), changes, sink)
	if err != nil {
		return err
	}
	sink["head.json"] = p.Head
	w.fetch = &search.MapFetcher{Files: sink}
	w.engine, err = search.Open(context.Background(), w.fetch)
	w.fetch.Requests = nil
	return err
}
func (w *compactWorld) query() error {
	var err error
	w.results, err = w.engine.Search(context.Background(), "heron", "en")
	return err
}
func (w *compactWorld) initial() error {
	if len(w.results) != 3 {
		return fmt.Errorf("A-SC030-001 results %d", len(w.results))
	}
	lang, _ := w.engine.Manifest().Language("en")
	for _, p := range w.fetch.Requests {
		if p == lang.QueryValues.Path() || p == lang.FragmentRefs.Path() {
			return fmt.Errorf("A-SC030-001 eager page root %s", p)
		}
	}
	for _, r := range w.results {
		if r.URL != "" || r.Score <= 0 || !reflect.DeepEqual(r.Positions, []uint32{0, 2}) || !reflect.DeepEqual(r.Weights, []float64{24, 24}) || cap(r.Positions) != 2 || cap(r.Weights) != 2 {
			return fmt.Errorf("A-SC030-001 result %+v", r)
		}
		w.refs = append(w.refs, r.Reference())
	}
	w.results[0].Positions[0] = 99
	w.results[0].Weights[0] = 99
	if w.results[1].Positions[0] != 0 || w.refs[0].Positions[0] != 0 || w.refs[0].Weights[0] != 24 {
		return fmt.Errorf("A-SC030-001 shared result/reference storage")
	}
	return nil
}
func (w *compactWorld) ties() error {
	for i, r := range w.results {
		if r.DocID != uint32(i) || r.Score != w.results[0].Score {
			return fmt.Errorf("A-SC030-002 tie %+v", w.results)
		}
	}
	return nil
}
func (w *compactWorld) data() error {
	w.fetch.Requests = nil
	r, f, err := w.engine.Data(context.Background(), w.refs[0])
	if err != nil {
		return err
	}
	if r.URL != "/alpha.html" || f.URL != r.URL || r.DocID != 0 || !reflect.DeepEqual(r.Positions, []uint32{0, 2}) {
		return fmt.Errorf("A-SC030-003 lazy data %+v %+v", r, f)
	}
	fragmentReads := 0
	for _, p := range w.fetch.Requests {
		if len(p) >= 10 && p[:10] == "fragments/" {
			fragmentReads++
		}
	}
	if fragmentReads != 1 {
		return fmt.Errorf("A-SC030-003 fragments %d", fragmentReads)
	}
	return nil
}
func (w *compactWorld) page() error {
	resp, err := w.engine.Query(context.Background(), search.Request{Text: "heron", Profile: "en", Page: &search.Page{Offset: 1, Limit: 1}})
	if err != nil {
		return err
	}
	if resp.Total != 3 || len(resp.Results) != 1 || resp.Results[0].DocID != 1 || !reflect.DeepEqual(resp.Results[0].Positions, []uint32{0, 2}) || cap(resp.Results[0].Positions) != 2 {
		return fmt.Errorf("A-SC030-004 page %+v", resp)
	}
	empty, err := w.engine.Query(context.Background(), search.Request{Text: "heron", Profile: "en", Page: &search.Page{Offset: 10, Limit: 1}})
	if err != nil {
		return err
	}
	if empty.Total != 3 || empty.Results != nil {
		return fmt.Errorf("A-SC030-004 past-end %+v", empty)
	}
	return nil
}

func (w *compactWorld) filterStats() error {
	lang, _ := w.engine.Manifest().Language("en")
	w.fetch.Requests = nil
	resp, err := w.engine.Query(context.Background(), search.Request{Profile: "en", Filters: []search.Filter{{Field: "tag", All: []string{"marsh"}}}, Page: &search.Page{Limit: 1}, Facets: true})
	if err != nil {
		return err
	}
	if resp.Total != 3 || len(resp.Results) != 1 || resp.Results[0].URL != "" {
		return fmt.Errorf("A-SC030-005 filter page %+v", resp)
	}
	stats := false
	for _, path := range w.fetch.Requests {
		if path == lang.QueryValues.Path() || path == lang.FragmentRefs.Path() {
			return fmt.Errorf("A-SC030-005 eager display root %s", path)
		}
		if path == lang.QueryStats.Path() {
			stats = true
		}
	}
	if !stats {
		return fmt.Errorf("A-SC030-005 query-only stats not loaded")
	}
	return nil
}

func initializeCompactSteps(ctx *godog.ScenarioContext) {
	w := &compactWorld{}
	ctx.Step(`^a compact query fixture with three identical matching pages$`, w.fixture)
	ctx.Step(`^I query every matching page without a display lookup$`, w.query)
	ctx.Step(`^initial results contain document IDs scores and owned matching locations but no URLs$`, w.initial)
	ctx.Step(`^equal scores are ordered by document ID ascending$`, w.ties)
	ctx.Step(`^an explicit engine page returns only selected matching locations while retaining the exact total$`, w.page)
	ctx.Step(`^a filter-only engine page loads query-only stats without page values$`, w.filterStats)
	ctx.Step(`^requesting one result resolves only its page data with the original generation reference$`, w.data)
}
