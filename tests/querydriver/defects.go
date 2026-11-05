package querydriver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"github.com/cucumber/godog"
)

var defectGoldens = map[string]string{
	"unsupported format major": "major-3", "incorrect digest": "digest-before-gzip",
	"truncated encoded object": "gzip-truncated", "integer overflow": "integer-overflow",
	"invalid text span": "invalid-span", "duplicate document ID": "duplicate-doc-id",
	"excessive decoded size": "decoded-long",
}

type defectCase struct {
	Name       string            `json:"name"`
	File       string            `json:"file"`
	Descriptor format.Descriptor `json:"descriptor"`
	Code       format.Code       `json:"code"`
}
type defectFetcher struct {
	files    map[string][]byte
	requests []string
}

func (f *defectFetcher) Fetch(c context.Context, p string, limit int64) ([]byte, error) {
	if e := c.Err(); e != nil {
		return nil, e
	}
	f.requests = append(f.requests, p)
	b, ok := f.files[p]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("bounded fixture read exceeded")
	}
	return bytes.Clone(b), nil
}
func (f *defectFetcher) count(path string) int {
	n := 0
	for _, p := range f.requests {
		if p == path {
			n++
		}
	}
	return n
}

type defectRun struct {
	fetcher     *defectFetcher
	engine      *search.Engine
	observation defectObservation
}
type defectWorld struct {
	root   string
	defect defectCase
	files  map[string][]byte
	runs   []*defectRun
}

func (w *defectWorld) cases() (map[string]defectCase, error) {
	raw, e := os.ReadFile(filepath.Join(w.root, "testdata/fixtures/format/cases.json"))
	if e != nil {
		return nil, e
	}
	var doc struct {
		Cases []defectCase `json:"cases"`
	}
	if e = json.Unmarshal(raw, &doc); e != nil {
		return nil, e
	}
	out := map[string]defectCase{}
	for _, c := range doc.Cases {
		out[c.Name] = c
	}
	return out, nil
}
func (w *defectWorld) golden(c defectCase) ([]byte, error) {
	return os.ReadFile(filepath.Join(w.root, "testdata/fixtures/format", c.File))
}

// generation embeds unchanged independent golden bytes via normal values/member
// descriptors. The rest of the public generation comes from the canonical builder.
func (w *defectWorld) generation(cases map[string]defectCase, defect *defectCase) (map[string][]byte, error) {
	c := context.Background()
	memberCase := w.defect.Descriptor.Kind == format.KindMemberChunk
	var ids = []uint32{3, 7}
	if memberCase {
		ids = make([]uint32, 4096)
		for i := range ids {
			ids[i] = uint32(i)
		}
	}
	var docs []index.Document
	for _, id := range ids {
		body, title, url := "Gone fishing 🐟 today", "Fish 🐟", "/fish/"
		if id == 3 {
			url = "/other/"
		} else if id != 7 {
			body = "Padding"
			title = "Padding"
			url = fmt.Sprintf("/padding/%d/", id)
		}
		ex, e := analysis.ExtractHTML(fmt.Sprint(id), []byte(`<html lang="pt"><body><p>`+body+`</p></body></html>`))
		if e != nil {
			return nil, e
		}
		ex.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"fish", "water"}}}
		docs = append(docs, index.Document{ID: id, URL: url, Title: title, Extraction: ex})
	}
	gen, e := index.BuildGeneration(c, index.GenerationOptions{Lineage: "defect-fixture", Revision: 1}, docs)
	if e != nil {
		return nil, e
	}
	files := map[string][]byte{}
	for _, obj := range gen.Objects {
		files[obj.Descriptor.Path()] = bytes.Clone(obj.Stored)
	}
	encode := func(rec format.Record) (format.Descriptor, error) {
		b, d, e := format.Encode(rec)
		if e == nil {
			files[d.Path()] = b
		}
		return d, e
	}
	profile := &gen.Manifest.Profiles[0]
	if profile.Name != "pt" || len(profile.Filters.Entries) != 1 {
		return nil, fmt.Errorf("defect fixture profile/filter shape differs")
	}
	if !memberCase {
		// The fragment golden has hand-authored spans and a stable holder identity.
		good := cases["fragment"]
		raw, e := w.golden(good)
		if e != nil {
			return nil, e
		}
		rec, e := format.DecodeRecord(raw, good.Descriptor, format.Context{})
		if e != nil {
			return nil, e
		}
		frag3 := *rec.(*format.Fragment)
		frag3.DocID = 3
		frag3.URL = "/other/"
		d3, e := encode(frag3)
		if e != nil {
			return nil, e
		}
		d7 := good.Descriptor
		files[d7.Path()] = raw
		if defect != nil && defect.Descriptor.Kind == format.KindFragment {
			d7 = defect.Descriptor
			files[d7.Path()], e = w.golden(*defect)
			if e != nil {
				return nil, e
			}
		}
		if len(profile.Values.Entries) != 1 {
			return nil, fmt.Errorf("defect fixture shape differs")
		}
		valuesEntry := &profile.Values.Entries[0]
		values, e := format.DecodeRecord(files[valuesEntry.Child.Path()], valuesEntry.Child, format.Context{})
		if e != nil {
			return nil, e
		}
		v := values.(*format.ValuesLeaf)
		if len(v.Rows) != 2 {
			return nil, fmt.Errorf("defect values fixture differs")
		}
		v.Rows[0].Fragment = d3
		v.Rows[1].Fragment = d7
		profile.Pages = []format.Page{
			{ID: 3, Digest: d3.Digest, StoredSize: d3.StoredSize, DecodedSize: d3.DecodedSize},
			{ID: 7, Digest: d7.Digest, StoredSize: d7.StoredSize, DecodedSize: d7.DecodedSize},
		}
		valuesEntry.Child, e = encode(*v)
		if e != nil {
			return nil, e
		}
	} else {
		// The builder, not a fixture override, must choose a chunked membership.
		filterEntry := &profile.Filters.Entries[0]
		record, e := format.DecodeRecord(files[filterEntry.Child.Path()], filterEntry.Child, format.Context{})
		if e != nil {
			return nil, e
		}
		filters := record.(*format.FilterLeaf)
		found := false
		for i := range filters.Memberships {
			m := &filters.Memberships[i]
			if m.Field != "tag" || m.Value != "fish" {
				continue
			}
			found = true
			if m.Count != 4096 || !m.Body.Chunked || m.Body.Root.Level != 1 || len(m.Body.Root.Entries) == 0 || m.Body.Root.Entries[0].Child.Kind != format.KindMemberChunk {
				return nil, fmt.Errorf("A-SC005-001 canonical fixture did not emit a member chunk")
			}
			if defect != nil {
				m.Body.Root.Entries[0].Child = defect.Descriptor
				files[defect.Descriptor.Path()], e = w.golden(*defect)
				if e != nil {
					return nil, e
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("defect membership fixture missing")
		}
		if defect != nil {
			filterEntry.Child, e = encode(*filters)
			if e != nil {
				return nil, e
			}
		}
	}
	manifest, e := encode(gen.Manifest)
	if e != nil {
		return nil, e
	}
	files["head.json"], e = format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: manifest.Path(), Digest: manifest.Digest, Size: manifest.StoredSize}})
	return files, e
}
func (w *defectWorld) execute(run *defectRun) {
	o := defectObservation{descriptor: w.defect.Descriptor, expected: w.defect.Code}
	c := context.Background()
	o.response, o.err = run.engine.Query(c, search.Request{Text: "Gone", Profile: "pt", Filters: []search.Filter{{Field: "tag", All: []string{"fish"}}}})
	if o.err != nil {
		o.stage = "query"
	} else {
		for _, hit := range o.response.Results {
			resolved, fragment, e := run.engine.Data(c, hit.Reference())
			o.data = append(o.data, resolved)
			o.fragments = append(o.fragments, fragment)
			o.dataErrors = append(o.dataErrors, e)
			if e != nil && o.err == nil {
				o.err = e
				o.stage = "data"
			}
		}
	}
	o.pending = run.engine.CacheStats()
	run.observation = o
}
func (w *defectWorld) given(name string) error {
	golden, ok := defectGoldens[name]
	if !ok {
		return fmt.Errorf("unknown defect %q", name)
	}
	cases, e := w.cases()
	if e != nil {
		return e
	}
	w.defect, ok = cases[golden]
	if !ok || w.defect.Code == "" {
		return fmt.Errorf("missing defective golden %s", golden)
	}
	valid, e := w.generation(cases, nil)
	if e != nil {
		return e
	}
	w.runs = nil
	for _, budget := range []int64{0, -1} {
		run := &defectRun{fetcher: &defectFetcher{files: valid}}
		run.engine, e = search.OpenWith(context.Background(), run.fetcher, search.Options{CacheBytes: budget})
		if e != nil {
			return e
		}
		w.execute(run)
		o := run.observation
		if o.err != nil || o.response.Total != 2 || len(o.data) != 2 || len(o.fragments) != 2 || o.data[0].DocID != 3 || o.data[1].DocID != 7 || o.fragments[0] == nil || o.fragments[1] == nil || o.fragments[0].DocID != 3 || o.fragments[1].DocID != 7 {
			return fmt.Errorf("A-SC005-001 valid golden control budget%d: response=%+v data=%+v error=%v", budget, o.response, o.data, o.err)
		}
	}
	w.files, e = w.generation(cases, &w.defect)
	return e
}
func (w *defectWorld) load() error {
	w.runs = nil
	for _, budget := range []int64{0, -1} {
		f := &defectFetcher{files: w.files}
		engine, e := search.OpenWith(context.Background(), f, search.Options{CacheBytes: budget})
		if e != nil {
			return e
		}
		run := &defectRun{fetcher: f, engine: engine}
		w.execute(run)
		w.runs = append(w.runs, run)
	}
	return nil
}
func (w *defectWorld) typedFailure() error {
	if len(w.runs) != 2 {
		return fmt.Errorf("A-SC005-001 missing cache-mode observations")
	}
	for _, run := range w.runs {
		if e := checkDefectFailure(run.observation); e != nil {
			return e
		}
	}
	return nil
}
func (w *defectWorld) noPartialResult() error {
	if len(w.runs) != 2 {
		return fmt.Errorf("A-SC005-002 missing cache-mode observations")
	}
	for _, run := range w.runs {
		if e := checkDefectPartial(run.observation); e != nil {
			return e
		}
	}
	return nil
}
func (w *defectWorld) notRetained() error {
	if len(w.runs) != 2 {
		return fmt.Errorf("A-SC005-003 missing cache-mode observations")
	}
	for _, run := range w.runs {
		before := run.fetcher.count(w.defect.Descriptor.Path())
		if before != 1 {
			return fmt.Errorf("A-SC005-003 first request fetched defective path%d times", before)
		}
		w.execute(run)
		o := run.observation
		o.before = before
		o.after = run.fetcher.count(w.defect.Descriptor.Path())
		if e := checkDefectRetry(o); e != nil {
			return e
		}
		if e := checkDefectPartial(o); e != nil {
			return e
		}
	}
	return nil
}
func InitialiseDefects(ctx *godog.ScenarioContext, root string) {
	w := &defectWorld{root: root}
	ctx.Step(`^a valid manifest whose next required object has "([^"]+)"$`, w.given)
	ctx.Step(`^I load and decode that object with the default cache and with retention disabled$`, w.load)
	ctx.Step(`^the query returns the fixture's typed validation failure at its declared descriptor path$`, w.typedFailure)
	ctx.Step(`^no partial result is presented as a complete successful search$`, w.noPartialResult)
	ctx.Step(`^repeating on the same engines fetches the failed object again without pending cache admission$`, w.notRetained)
}
