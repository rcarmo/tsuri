package querydriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/tree"
	"reflect"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"github.com/cucumber/godog"
)

type plainFieldWorld struct {
	inputs     []string
	got        []analysis.Extraction
	terms      []analysis.Analysis
	doc        index.Document
	derived    index.DocumentAnalysis
	generation index.GenerationResult
	files      map[string][]byte
}

func (w *plainFieldWorld) fixtures() error {
	w.inputs = []string{" \t<b>Herons</b>\u00a0🙂\u200b\ufeff & ", "heron"}
	return nil
}

func (w *plainFieldWorld) analyse() error {
	for _, input := range w.inputs {
		e, a, err := analysis.AnalyseText(input, "en", 48)
		if err != nil {
			return err
		}
		w.got = append(w.got, e)
		w.terms = append(w.terms, a)
	}
	return nil
}

func (w *plainFieldWorld) local() error {
	want := [][]analysis.Token{
		{{Text: "<b>Herons</b>", Start: 0, End: 13, Position: 0, Weight: 48, Origin: "body"}, {Text: "🙂", Start: 14, End: 18, Position: 1, Weight: 48, Origin: "body"}},
		{{Text: "heron", Start: 0, End: 5, Position: 0, Weight: 48, Origin: "body"}},
	}
	terms := [][]analysis.Term{
		{{Key: "bheronsb", Surface: "bheronsb", Position: 0, Weight: 48, Origin: "body", Kind: analysis.KindWord}, {Key: "heron", Surface: "herons", Position: 0, Weight: 48, Origin: "body", Kind: analysis.KindCompound}, {Key: "🙂", Surface: "🙂", Position: 1, Weight: 48, Origin: "body", Kind: analysis.KindEmoji}},
		{{Key: "heron", Surface: "heron", Position: 0, Weight: 48, Origin: "body", Kind: analysis.KindWord}},
	}
	if len(w.got) != 2 || len(w.terms) != 2 {
		return fmt.Errorf("A-SC029-001 field count %d", len(w.got))
	}
	for i, e := range w.got {
		display := []string{"<b>Herons</b> 🙂 &", "heron"}[i]
		if e.Profile != "tsuri-text-v1" || w.terms[i].Version != analysis.AnalyserVersion || w.terms[i].Profile != "en" || e.DisplayText != display || !reflect.DeepEqual(e.Tokens, want[i]) || !reflect.DeepEqual(w.terms[i].Terms, terms[i]) || w.terms[i].WordCount != uint32(len(want[i])) {
			return fmt.Errorf("A-SC029-001 field%d extraction%+v terms%+v", i, e, w.terms[i])
		}
	}
	return nil
}

func (w *plainFieldWorld) boundaries() error {
	for _, input := range []string{"", " \t\n", " & -- ! "} {
		e, a, err := analysis.AnalyseText(input, "pt", 0)
		if err != nil || len(e.Tokens) != 0 || len(a.Terms) != 0 || a.WordCount != 0 {
			return fmt.Errorf("A-SC029-002 empty field %+v/%+v %v", e, a, err)
		}
	}
	e, a, err := analysis.AnalyseText(string([]byte{0xff}), "en", 48)
	if err != analysis.ErrInvalidText || !reflect.DeepEqual(e, analysis.Extraction{}) || !reflect.DeepEqual(a, analysis.Analysis{}) {
		return fmt.Errorf("A-SC029-002 malformed output %+v/%+v %v", e, a, err)
	}
	return nil
}

func (w *plainFieldWorld) fieldPostings() error {
	body := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 4, Terms: []analysis.Term{{Key: "heron", Surface: "heron", Position: 3, Weight: 24, Origin: "body", Kind: analysis.KindWord}}}
	title := body
	title.WordCount = 1
	title.Terms = []analysis.Term{{Key: "heron", Surface: "heron", Position: 0, Weight: 48, Origin: "body", Kind: analysis.KindWord}}
	for i, a := range []analysis.Analysis{body, title} {
		words, position, weight, name := uint32(4), uint32(3), uint8(24), "body"
		if i == 1 {
			words, position, weight, name = 1, 0, 48, "title"
		}
		result, err := index.BuildTerms(context.Background(), "en", name, []index.FieldDocument{{ID: ^uint32(0), Analysis: a}})
		if err != nil {
			return err
		}
		rows, err := fieldRows(result.Root, result.Objects, format.Context{Analyser: format.Analyser, Profile: "en", Field: name}, 0)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return fmt.Errorf("A-SC029-003 term count %d", len(rows))
		}
		term := rows[0].(format.Term)
		want := format.Posting{DocDelta: ^uint32(0), WordCount: words, Surfaces: []string{"heron"}, Runs: []format.Run{{Weight: weight, Flags: format.OriginBody | format.KindWord, Surface: 0, Positions: []uint32{position}}}}
		if term.Key != "heron" || term.DF != 1 || term.Body.Chunked || !reflect.DeepEqual(term.Body.Postings, []format.Posting{want}) {
			return fmt.Errorf("A-SC029-003 local posting %+v", term)
		}
	}
	return nil
}

func (w *plainFieldWorld) invalidFields() error {
	a := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en"}
	for _, name := range []string{"", "bad\u0000name", string([]byte{255})} {
		out, err := index.BuildTerms(context.Background(), "en", name, nil)
		var failure *format.Error
		if !errors.As(err, &failure) || failure.Code != format.CodeInvalid || !reflect.DeepEqual(out, tree.Result{}) {
			return fmt.Errorf("A-SC029-004 invalid context %q: %v", name, err)
		}
	}
	out, err := index.BuildTerms(context.Background(), "en", "title", []index.FieldDocument{{ID: 8, Analysis: a}, {ID: 8, Analysis: a}})
	var failure *format.Error
	if !errors.As(err, &failure) || failure.Code != format.CodeDuplicate || !reflect.DeepEqual(out, tree.Result{}) {
		return fmt.Errorf("A-SC029-004 duplicate document ID: %v", err)
	}
	return nil
}

func InitialiseFields(ctx *godog.ScenarioContext) {
	w := &plainFieldWorld{}
	ctx.Step(`^independently reviewed plain-text fields with Unicode and HTML-like text$`, w.fixtures)
	ctx.Step(`^I analyse each field separately under the existing language profiles$`, w.analyse)
	ctx.Step(`^each field has the handwritten display text, local positions, spans and terms$`, w.local)
	ctx.Step(`^empty or punctuation-only fields have no terms and malformed UTF-8 has no partial output$`, w.boundaries)
	ctx.Step(`^field postings keep shared keys in separate positions and posting-local word counts$`, w.fieldPostings)
	ctx.Step(`^duplicate or invalid field identities fail without partial postings$`, w.invalidFields)
	ctx.Step(`^I derive document fields with selected description metadata$`, w.derive)
	ctx.Step(`^body, metadata title and selected metadata have independent weighted positions$`, w.derivedLocal)
	ctx.Step(`^absent or unselected metadata creates no searchable field$`, w.absent)
	ctx.Step(`^invalid selections and malformed selected text fail without partial fields$`, w.invalidSelections)
	ctx.Step(`^the manifest preserves field isolation in a shared terms root and rejects invalid field membership$`, w.manifest)
	ctx.Step(`^the field-aware reader admits the canonical field generation and rejects an unsupported major$`, w.reader)
	ctx.Step(`^field tree emission preserves local postings and URL-free sparse statistics$`, w.emission)
}

// fieldRows uses the shared contextual reader to expand absolute IDs. Expected
// positions, lengths and field indices are handwritten literals.
func fieldRows(root format.Root, objects []tree.Object, c format.Context, fields uint32) ([]any, error) {
	files := map[string]tree.Object{}
	for _, o := range objects {
		files[o.Descriptor.Path()] = o
	}
	fetch := tree.Fetch(func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		o, ok := files[d.Path()]
		if !ok || o.Descriptor != d {
			return nil, fmt.Errorf("field closure missing descriptor %s", d.Path())
		}
		return slices.Clone(o.Stored), nil
	})
	rows := []any{}
	if root.Role == format.RoleTerms {
		c.Field = ""
	}
	collection := tree.Collection{Role: root.Role, Context: c, FieldCount: fields}
	err := tree.Walk(context.Background(), fetch, collection, root, nil, func(item tree.Item) (bool, error) {
		value, err := collection.Value(item)
		if err != nil {
			return false, err
		}
		rows = append(rows, value)
		return true, nil
	})
	return rows, err
}

// fieldTerms returns the rows of one field in a profile's shared terms tree.
func fieldTerms(p format.Profile, objects []tree.Object, field string) ([]format.Term, error) {
	rows, err := fieldRows(p.Terms, objects, format.Context{Analyser: format.Analyser, Profile: p.Name}, 0)
	if err != nil {
		return nil, err
	}
	terms := []format.Term{}
	for _, row := range rows {
		if term := row.(format.Term); term.Field == field {
			terms = append(terms, term)
		}
	}
	return terms, nil
}

func (w *plainFieldWorld) derive() error {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	if err != nil {
		return err
	}
	e.Fields = &analysis.Fields{Meta: map[string]string{"title": "Metadata heron", "description": "heron <tag>", "secret": "hidden"}}
	w.doc = index.Document{ID: 8, URL: "/a", Title: "Consumer gull", Extraction: e}
	w.derived, err = index.AnalyseDocument(context.Background(), "en", []string{"absent", "description"}, w.doc)
	return err
}
func (w *plainFieldWorld) derivedLocal() error { return checkDerivedFields(w.derived.Fields) }
func (w *plainFieldWorld) absent() error {
	for _, f := range w.derived.Fields {
		if f.Name == "meta:secret" || f.Name == "meta:absent" {
			return fmt.Errorf("A-SC029-005 unexpected field %s", f.Name)
		}
	}
	return checkDerivedFields(w.derived.Fields)
}
func (w *plainFieldWorld) invalidSelections() error {
	for _, selection := range [][]string{{""}, {"title"}, {"description", "description"}, {"bad\x00name"}, {string([]byte{255})}, {"description", "absent"}} {
		got, err := index.AnalyseDocument(context.Background(), "en", selection, w.doc)
		if err == nil || !reflect.DeepEqual(got, index.DocumentAnalysis{}) {
			return fmt.Errorf("A-SC029-006 selection %q: %+v %v", selection, got, err)
		}
	}
	for _, name := range []string{"title", "description"} {
		doc := w.doc
		doc.Extraction.Fields = &analysis.Fields{Meta: map[string]string{name: string([]byte{255})}}
		got, err := index.AnalyseDocument(context.Background(), "en", []string{"description"}, doc)
		if err == nil || !reflect.DeepEqual(got, index.DocumentAnalysis{}) {
			return fmt.Errorf("A-SC029-006 malformed %s: %+v %v", name, got, err)
		}
	}
	return nil
}
func (w *plainFieldWorld) manifest() error {
	// A second document omits description: its statistics row must be sparse.
	e, err := analysis.ExtractHTML("b", []byte(`<html lang="en"><body>reed birds</body></html>`))
	if err != nil {
		return err
	}
	w.generation, err = index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "field-contract", Revision: 1, Metadata: []string{"absent", "description"}}, []index.Document{w.doc, {ID: 9, URL: "/b", Title: "heron title", Extraction: e}})
	if err != nil {
		return err
	}
	d := w.generation.ManifestObject.Descriptor
	m, err := format.DecodeManifest(format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}, w.generation.ManifestObject.Stored)
	if err != nil {
		return fmt.Errorf("A-SC029-007 manifest roundtrip: %v", err)
	}
	stored, descriptor, err := format.Encode(*m)
	if err != nil || descriptor != d || !slices.Equal(stored, w.generation.ManifestObject.Stored) {
		return fmt.Errorf("A-SC029-007 manifest bytes changed: %v", err)
	}
	if len(m.Profiles) != 1 {
		return fmt.Errorf("A-SC029-007 profiles %+v", m.Profiles)
	}
	p := m.Profiles[0]
	if p.Name != "en" || p.Documents != 2 || len(p.Fields) != 4 {
		return fmt.Errorf("A-SC029-007 profile %+v", p)
	}
	if p.Terms.Role != format.RoleTerms {
		return fmt.Errorf("A-SC029-007 terms root %+v", p.Terms)
	}
	for i, want := range []struct {
		name  string
		docs  uint32
		words uint64
	}{{"body", 2, 4}, {"title", 2, 4}, {"meta:absent", 0, 0}, {"meta:description", 1, 2}} {
		f := p.Fields[i]
		if f.Name != want.name || f.Documents != want.docs || f.TotalWords != want.words {
			return fmt.Errorf("A-SC029-007 field %+v", f)
		}
		terms, err := fieldTerms(p, w.generation.Objects, f.Name)
		if err != nil {
			return err
		}
		if (want.docs != 0) != (len(terms) != 0) {
			return fmt.Errorf("A-SC029-007 field %s has %d terms", f.Name, len(terms))
		}
	}
	for _, mode := range []string{"duplicate", "body-count", "metadata-count", "stats-role", "name", "stats-width"} {
		bad, err := format.DecodeManifest(format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}, w.generation.ManifestObject.Stored)
		if err != nil {
			return err
		}
		p := &bad.Profiles[0]
		switch mode {
		case "duplicate":
			p.Fields[3].Name = "body"
		case "body-count":
			p.Fields[0].Documents = 1
		case "metadata-count":
			p.Fields[3].Documents = 3
		case "stats-role":
			p.Stats.Role = format.RoleValues
		case "name":
			p.Fields[3].Name = "invalid"
		case "stats-width":
			p.Stats.Entries[0].Aggregate = p.Stats.Entries[0].Aggregate[:2]
		}
		err = bad.Validate()
		var failure *format.Error
		if !errors.As(err, &failure) {
			return fmt.Errorf("A-SC029-008 admitted/untyped %s: %v", mode, err)
		}
	}
	w.files = map[string][]byte{}
	for _, o := range w.generation.Objects {
		w.files[o.Descriptor.Path()] = slices.Clone(o.Stored)
	}
	w.files["head.json"], err = format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	return err
}
func (w *plainFieldWorld) reader() error {
	ctx := context.Background()
	e, err := search.Open(ctx, &defectFetcher{files: w.files})
	if err != nil || e == nil {
		return fmt.Errorf("A-SC029-009 canonical reader: %v", err)
	}
	paths, err := search.Verify(ctx, &defectFetcher{files: w.files})
	expected := make([]string, 0, len(w.files))
	for path := range w.files {
		expected = append(expected, path)
	}
	slices.Sort(expected)
	if err != nil || !slices.Equal(paths, expected) {
		return fmt.Errorf("A-SC029-009 full closure: %v", err)
	}
	// Forge only the supported-major discriminator, retaining the exact manifest.
	var head map[string]any
	if err := json.Unmarshal(w.files["head.json"], &head); err != nil {
		return err
	}
	head["format_major"] = float64(format.Major + 1)
	bad := map[string][]byte{}
	for path, b := range w.files {
		bad[path] = slices.Clone(b)
	}
	bad["head.json"], err = json.Marshal(head)
	if err != nil {
		return err
	}
	f := &defectFetcher{files: bad}
	engine, err := search.Open(ctx, f)
	var failure *search.Error
	if !errors.As(err, &failure) || failure.Code != format.CodeUnsupportedMajor || failure.Path != "head.json" || engine != nil || len(f.requests) != 1 || f.requests[0] != "head.json" {
		return fmt.Errorf("A-SC029-009 unsupported major admitted/fetched dependencies: %v", err)
	}
	return nil
}
func (w *plainFieldWorld) emission() error {
	p := w.generation.Manifest.Profiles[0]
	for _, field := range p.Fields {
		rows, err := fieldTerms(p, w.generation.Objects, field.Name)
		if err != nil {
			return err
		}
		count := 0
		for _, term := range rows {
			if term.Key != "heron" {
				continue
			}
			if term.Body.Chunked {
				return fmt.Errorf("A-SC029-010 unexpected chunked tiny fixture")
			}
			var id uint32
			for _, posting := range term.Body.Postings {
				id += posting.DocDelta
				if id != 8 {
					continue
				}
				count++
				position, weight := uint32(0), uint8(24)
				if field.Name == "title" {
					position, weight = 1, 48
				}
				want := format.Posting{DocDelta: 8, WordCount: 2, Surfaces: []string{"heron"}, Runs: []format.Run{{Weight: weight, Flags: format.OriginBody | format.KindWord, Surface: 0, Positions: []uint32{position}}}}
				if !reflect.DeepEqual(posting, want) {
					return fmt.Errorf("A-SC029-010 local occurrence %s %+v", field.Name, posting)
				}
			}
		}
		want := 1
		if field.Name == "meta:absent" {
			want = 0
		}
		if count != want {
			return fmt.Errorf("A-SC029-010 %s occurrence count %d want %d", field.Name, count, want)
		}
	}
	rows, err := fieldRows(p.Stats, w.generation.Objects, format.Context{Profile: "en"}, uint32(len(p.Fields)))
	if err != nil {
		return err
	}
	want := []any{format.StatRow{DocDelta: 8, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 2}, {Field: 3, Words: 2}}}, format.StatRow{DocDelta: 9, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 2}}}}
	if !reflect.DeepEqual(rows, want) {
		return fmt.Errorf("A-SC029-010 sparse URL-free statistics %+v", rows)
	}
	return nil
}
