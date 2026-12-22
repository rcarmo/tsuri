package querydriver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"github.com/cucumber/godog"
)

type indexWorld struct {
	root, tmp, lineage string
	revision           uint64
	docs               []index.Document
	output             *index.Output
	generation         index.GenerationResult
	firstDir           string
	observation        indexObservation
	localFiles         map[string][]byte
	localManifest      format.Manifest
	fetcher            *defectFetcher
	engine             *search.Engine
}

func indexJSON(path string, into any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(into); e != nil {
		return e
	}
	if e = d.Decode(&struct{}{}); e != io.EOF {
		return fmt.Errorf("trailing fixture JSON: %v", e)
	}
	return nil
}
func indexFiles(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	e := filepath.WalkDir(dir, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("nonregular fixture output")
		}
		rel, e := filepath.Rel(dir, path)
		if e != nil {
			return e
		}
		files[filepath.ToSlash(rel)], e = os.ReadFile(path)
		return e
	})
	return files, e
}
func (w *indexWorld) corpus(path string) error {
	if path != "testdata/fixtures/index/corpus.json" {
		return fmt.Errorf("unexpected index corpus %s", path)
	}
	var fixture struct {
		Lineage   string `json:"lineage"`
		Revision  uint64 `json:"revision"`
		Documents []struct {
			ID    uint32 `json:"id"`
			URL   string `json:"url"`
			Title string `json:"title"`
			File  string `json:"file"`
		} `json:"documents"`
	}
	if e := indexJSON(filepath.Join(w.root, path), &fixture); e != nil {
		return e
	}
	if len(fixture.Documents) != 5 || fixture.Lineage != "fixture" || fixture.Revision != 1 {
		return fmt.Errorf("unexpected reviewed index corpus")
	}
	w.lineage, w.revision = fixture.Lineage, fixture.Revision
	w.docs = nil
	for _, d := range fixture.Documents {
		raw, e := os.ReadFile(filepath.Join(w.root, filepath.Dir(path), d.File))
		if e != nil {
			return e
		}
		ex, e := analysis.ExtractHTML(d.URL, raw)
		if e != nil {
			return e
		}
		w.docs = append(w.docs, index.Document{ID: d.ID, URL: d.URL, Title: d.Title, Extraction: ex})
	}
	return nil
}
func (w *indexWorld) buildTwice() error {
	c := context.Background()
	base := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(base) {
		return fmt.Errorf("absolute TSURI_SCRATCH_DIR required")
	}
	var e error
	w.tmp, e = os.MkdirTemp(base, "index-fixture-")
	if e != nil {
		return e
	}
	w.firstDir = filepath.Join(w.tmp, "first")
	options := index.GenerationOptions{Lineage: w.lineage, Revision: w.revision}
	w.generation, e = index.BuildGeneration(c, options, w.docs)
	if e != nil {
		return e
	}
	w.output, e = index.NewOutput(c, w.generation, nil, nil)
	if e != nil {
		return e
	}
	if e = w.output.Write(c, w.firstDir); e != nil {
		return e
	}
	reversed := slices.Clone(w.docs)
	slices.Reverse(reversed)
	other, e := index.BuildGeneration(c, options, reversed)
	if e != nil {
		return e
	}
	output, e := index.NewOutput(c, other, nil, nil)
	if e != nil {
		return e
	}
	second := filepath.Join(w.tmp, "second")
	if e = output.Write(c, second); e != nil {
		return e
	}
	w.observation.first, e = indexFiles(w.firstDir)
	if e != nil {
		return e
	}
	w.observation.second, e = indexFiles(second)
	return e
}
func (w *indexWorld) identical() error { return checkIndexIdentical(w.observation) }

// indexClosure is an independent stored-descriptor walker. It deliberately does
// not use index.PublicReferences or search's traversal helpers.
func indexClosure(files map[string][]byte, manifest format.Descriptor) ([]string, int, error) {
	h, e := format.DecodeHead(files["head.json"])
	if e != nil {
		return nil, 0, e
	}
	if h.Manifest.Path != manifest.Path() || h.Manifest.Digest != manifest.Digest || h.Manifest.Size != manifest.StoredSize {
		return nil, 0, fmt.Errorf("closure head does not bind manifest")
	}
	queue := []format.Descriptor{manifest}
	seen := map[string]format.Descriptor{}
	leaves := 0
	add := func(root format.Root) {
		for _, entry := range root.Entries {
			queue = append(queue, entry.Child)
		}
	}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if prior, ok := seen[d.Path()]; ok {
			if prior != d {
				return nil, 0, fmt.Errorf("conflicting closure descriptor")
			}
			continue
		}
		seen[d.Path()] = d
		b, ok := files[d.Path()]
		if !ok {
			return nil, 0, fmt.Errorf("closure object missing: %s", d.Path())
		}
		record, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return nil, 0, e
		}
		switch r := record.(type) {
		case *format.Manifest:
			for _, p := range r.Profiles {
				queue = append(queue, p.Index)
			}
		case *format.ProfileIndex:
			add(r.Filters)
			add(r.Terms)
			add(r.Pages)
			for _, s := range r.Sorts {
				add(s.Root)
			}
		case *format.PageLeaf:
			for _, page := range r.Pages {
				queue = append(queue, page.Fragment())
			}
		case *format.Node:
			add(format.Root(*r))
		case *format.TermLeaf:
			leaves++
			for _, term := range r.Terms {
				if term.Body.Chunked {
					add(term.Body.Root)
				}
			}
		case *format.FilterLeaf:
			for _, m := range r.Memberships {
				if m.Body.Chunked {
					add(m.Body.Root)
				}
			}
		}
	}
	paths := []string{"head.json"}
	for path := range seen {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths, leaves, nil
}
func (w *indexWorld) reachable() error {
	var e error
	w.observation.expected, _, e = indexClosure(w.observation.first, w.generation.ManifestObject.Descriptor)
	if e != nil {
		return fmt.Errorf("A-SC026-002 independent closure: %w", e)
	}
	w.observation.written = nil
	for path := range w.observation.first {
		w.observation.written = append(w.observation.written, path)
	}
	w.observation.verified, e = search.Verify(context.Background(), &defectFetcher{files: w.observation.first})
	if e != nil {
		return fmt.Errorf("A-SC026-002 deep verification: %w", e)
	}
	head := filepath.Join(w.firstDir, "head.json")
	before, e := os.Stat(head)
	if e != nil {
		return e
	}
	if e = w.output.Write(context.Background(), w.firstDir); e != nil {
		return e
	}
	after, e := os.Stat(head)
	if e != nil {
		return e
	}
	w.observation.headUnchanged = os.SameFile(before, after) && before.ModTime().Equal(after.ModTime())
	w.observation.again, e = indexFiles(w.firstDir)
	if e != nil {
		return e
	}
	return checkIndexClosure(w.observation)
}
func (w *indexWorld) reviewedQueries(path string) error {
	if path != "testdata/fixtures/index/expected.json" {
		return fmt.Errorf("unexpected reviewed vector")
	}
	var fixture struct {
		Ranking string        `json:"ranking"`
		Queries []indexVector `json:"queries"`
	}
	if e := indexJSON(filepath.Join(w.root, path), &fixture); e != nil {
		return e
	}
	if fixture.Ranking != format.Ranking {
		return fmt.Errorf("A-SC026-003 ranking identity differs")
	}
	f := &defectFetcher{files: w.observation.first}
	engine, e := search.Open(context.Background(), f)
	if e != nil {
		return e
	}
	w.observation.queries = nil
	for _, q := range fixture.Queries {
		response, e := engine.Query(context.Background(), search.Request{Text: q.Query, Profile: q.Profile})
		o := indexQueryObservation{want: q, total: response.Total, err: e}
		for _, hit := range response.Results {
			resolved, e := engine.ResolveReference(context.Background(), hit.Reference())
			if e != nil {
				return e
			}
			o.actual = append(o.actual, indexHit{URL: resolved.URL, Score: hit.Score, Positions: slices.Clone(hit.Positions)})
		}
		w.observation.queries = append(w.observation.queries, o)
	}
	return checkIndexQueries(w.observation)
}

// indexRoute follows containing inclusive ranges directly from stored nodes.
func indexRoute(files map[string][]byte, root format.Root, key format.Key) ([]string, format.Record, error) {
	entries := root.Entries
	paths := []string{}
	for level := uint8(0); level < format.MaxLevels; level++ {
		var d format.Descriptor
		for _, entry := range entries {
			if format.Compare(key, entry.Low) >= 0 && format.Compare(key, entry.High) <= 0 {
				d = entry.Child
				break
			}
		}
		if d.Digest == "" {
			return nil, nil, fmt.Errorf("no independent fixture route")
		}
		paths = append(paths, d.Path())
		record, e := format.DecodeRecord(files[d.Path()], d, format.Context{})
		if e != nil {
			return nil, nil, e
		}
		if node, ok := record.(*format.Node); ok {
			entries = node.Entries
			continue
		}
		return paths, record, nil
	}
	return nil, nil, fmt.Errorf("independent route depth exceeded")
}
func (w *indexWorld) locality() error {
	var padding strings.Builder
	for i := 0; i < 8192; i++ {
		padding.WriteString(" kingzz")
		n := i
		for j := 0; j < 4; j++ {
			padding.WriteByte(byte('a' + n%26))
			n /= 26
		}
		padding.WriteByte('q')
	}
	var docs []index.Document
	for i, body := range []string{"boats", padding.String()} {
		ex, e := analysis.ExtractHTML(fmt.Sprint(i), []byte(`<html lang="en"><body><p>`+body+`</p></body></html>`))
		if e != nil {
			return e
		}
		url := "/boats/"
		if i == 1 {
			url = "/padding/"
		}
		docs = append(docs, index.Document{ID: uint32(i), URL: url, Extraction: ex})
	}
	gen, e := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "route-fixture", Revision: 1}, docs)
	if e != nil {
		return e
	}
	w.localManifest = gen.Manifest
	w.localFiles = map[string][]byte{}
	for _, obj := range gen.Objects {
		w.localFiles[obj.Descriptor.Path()] = bytes.Clone(obj.Stored)
	}
	d := gen.ManifestObject.Descriptor
	w.localFiles["head.json"], e = format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	if e != nil {
		return e
	}
	_, w.observation.termsLeaves, e = indexClosure(w.localFiles, d)
	if e != nil {
		return e
	}
	pref := gen.Manifest.Profiles[0]
	pi := gen.ProfileIndexes["en"]
	termRoute, _, e := indexRoute(w.localFiles, pi.Terms, format.TermKey("boat", 0))
	if e != nil {
		return e
	}
	w.observation.route = append([]string{pref.Index.Path()}, termRoute...)
	w.fetcher = &defectFetcher{files: w.localFiles}
	now := time.Date(2026, 11, 3, 20, 0, 0, 0, time.UTC)
	w.engine, e = search.OpenWith(context.Background(), w.fetcher, search.Options{CacheBytes: -1, Now: func() time.Time { return now }})
	if e != nil {
		return e
	}
	w.fetcher.requests = nil
	w.observation.response, w.observation.err = w.engine.Query(context.Background(), search.Request{Text: "boats", Profile: "en"})
	w.observation.requests = slices.Clone(w.fetcher.requests)
	return checkIndexQueryRoute(w.observation)
}
func (w *indexWorld) dataFetchesFragment() error {
	if len(w.observation.response.Results) != 1 {
		return fmt.Errorf("A-SC026-005 locality query has no unique result")
	}
	pref := w.localManifest.Profiles[0]
	piRec, e := format.DecodeRecord(w.localFiles[pref.Index.Path()], pref.Index, format.Context{Profile: pref.Name})
	if e != nil {
		return e
	}
	pageRoute, record, e := indexRoute(w.localFiles, piRec.(*format.ProfileIndex).Pages, format.IDKey(0))
	if e != nil {
		return e
	}
	var fragment format.Descriptor
	var id uint32
	for _, row := range record.(*format.PageLeaf).Pages {
		id += row.DocDelta
		if id == 0 {
			fragment = row.Fragment()
			break
		}
	}
	if fragment.Digest == "" {
		return fmt.Errorf("missing independently routed holder")
	}
	w.observation.route = append(append([]string{pref.Index.Path()}, pageRoute...), fragment.Path())
	w.fetcher.requests = nil
	w.observation.data, w.observation.fragment, w.observation.err = w.engine.Data(context.Background(), w.observation.response.Results[0].Reference())
	w.observation.requests = slices.Clone(w.fetcher.requests)
	return checkIndexDataRoute(w.observation)
}
func InitialiseIndex(ctx *godog.ScenarioContext, root string) {
	w := &indexWorld{root: root}
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.tmp != "" {
			return c, os.RemoveAll(w.tmp)
		}
		return c, nil
	})
	ctx.Step(`^the index fixture corpus "([^"]+)"$`, w.corpus)
	ctx.Step(`^I build it twice with canonical chunking and reversed document input order$`, w.buildTwice)
	ctx.Step(`^both builds have identical files and head$`, w.identical)
	ctx.Step(`^every file reachable from the head exists with its declared digest and no other file is written$`, w.reachable)
	ctx.Step(`^the reviewed queries in "([^"]+)" return the reviewed URLs, positions and scores$`, w.reviewedQueries)
	ctx.Step(`^a cold locality query reads exactly its descriptor-routed terms without statistics, values or fragments$`, w.locality)
	ctx.Step(`^requesting the first result's data reads exactly its values route and fragment$`, w.dataFetchesFragment)
}
