//go:build bdd

package bdd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

type compactWorld struct {
	engine     *search.Engine
	fetch      *search.MapFetcher
	results    []search.Result
	refs       []search.ResultReference
	generation string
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
	w.generation = p.Manifest.Digest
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
	if len(w.refs) != 3 || w.refs[0].DocID != 0 || w.refs[0].Generation != w.generation {
		return fmt.Errorf("A-SC030-003 missing original-generation reference")
	}
	lang, ok := w.engine.Manifest().Language("en")
	if !ok || lang.QueryValues == nil || lang.FragmentRefs == nil {
		return fmt.Errorf("A-SC030-003 missing page-data roots")
	}
	var expected []string
	selectedLeaf := func(root format.Descriptor) (format.Record, error) {
		for depth := 0; depth <= 32; depth++ {
			expected = append(expected, root.Path())
			record, err := format.DecodeRecord(root, w.fetch.Files[root.Path()])
			if err != nil {
				return nil, err
			}
			dir, ok := record.(*format.Directory)
			if !ok {
				return record, nil
			}
			found := 0
			for _, entry := range dir.Entries {
				if entry.Low <= "0000000000" && "0000000000" <= entry.High {
					root = entry.Descriptor()
					found++
				}
			}
			if found != 1 {
				return nil, fmt.Errorf("A-SC030-003 selected %d branches", found)
			}
		}
		return nil, fmt.Errorf("A-SC030-003 route depth exceeded")
	}
	values, err := selectedLeaf(*lang.QueryValues)
	if err != nil {
		return err
	}
	q, ok := values.(*format.QueryValues)
	if !ok || len(q.Docs) != 1 || q.Docs[0] != 0 || len(q.URLs) != 1 || q.URLs[0] != "/alpha.html" {
		return fmt.Errorf("A-SC030-003 selected query values: %+v", values)
	}
	refs, err := selectedLeaf(*lang.FragmentRefs)
	if err != nil {
		return err
	}
	fr, ok := refs.(*format.FragmentRefs)
	if !ok || len(fr.Docs) != 1 || fr.Docs[0] != 0 || len(fr.Digests) != 1 || len(fr.StoredSizes) != 1 || len(fr.DecodedSizes) != 1 {
		return fmt.Errorf("A-SC030-003 selected fragment references: %+v", refs)
	}
	fragment := format.Descriptor{Kind: format.KindFragment, Digest: fr.Digests[0], StoredSize: fr.StoredSizes[0], DecodedSize: fr.DecodedSizes[0]}
	expected = append(expected, fragment.Path())
	w.fetch.Requests = nil
	r, f, err := w.engine.Data(context.Background(), w.refs[0])
	if err != nil {
		return err
	}
	if r.URL != "/alpha.html" || f.URL != r.URL || r.DocID != 0 || r.Reference().Generation != w.generation || !reflect.DeepEqual(r.Positions, []uint32{0, 2}) || !slices.Equal(w.fetch.Requests, expected) {
		return fmt.Errorf("A-SC030-003 lazy data %+v %+v; requests %v want %v", r, f, w.fetch.Requests, expected)
	}
	// Publish a distinct generation with the same document closure.
	next := *w.engine.Manifest()
	next.Revision++
	manifest, err := format.EncodeJSON(next)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(manifest)
	head, err := format.DecodeHead(w.fetch.Files["head.json"])
	if err != nil {
		return err
	}
	head.Manifest = format.FileRef{Digest: hex.EncodeToString(digest[:]), Size: uint32(len(manifest))}
	head.Manifest.Path = format.ManifestPath(head.Manifest.Digest)
	w.fetch.Files[head.Manifest.Path] = manifest
	w.fetch.Files["head.json"], err = format.EncodeJSON(head)
	if err != nil {
		return err
	}
	stillPinned, _, err := w.engine.Data(context.Background(), w.refs[0])
	if err != nil || stillPinned.Reference().Generation != w.generation {
		return fmt.Errorf("A-SC030-003 original engine lost generation: %v", err)
	}
	fresh, err := search.Open(context.Background(), w.fetch)
	if err != nil {
		return err
	}
	w.fetch.Requests = nil
	_, _, err = fresh.Data(context.Background(), w.refs[0])
	if search.CodeOf(err) != search.CodeStaleResult || len(w.fetch.Requests) != 0 {
		return fmt.Errorf("A-SC030-003 stale reference: %v, requests %v", err, w.fetch.Requests)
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
