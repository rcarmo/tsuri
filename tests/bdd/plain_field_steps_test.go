//go:build bdd

package bdd

import (
	"fmt"
	"reflect"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"github.com/cucumber/godog"
)

type plainFieldWorld struct {
	inputs []string
	got    []analysis.Extraction
	terms  []analysis.Analysis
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
	if len(w.got) != 2 {
		return fmt.Errorf("A-SC029-001 field count %d", len(w.got))
	}
	for i, e := range w.got {
		display := []string{"<b>Herons</b> 🙂 &", "heron"}[i]
		if e.Profile != "tsuri-text-v1" || e.DisplayText != display || !reflect.DeepEqual(e.Tokens, want[i]) || !reflect.DeepEqual(w.terms[i].Terms, terms[i]) || w.terms[i].WordCount != uint32(len(want[i])) {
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
	got, err := index.PostingsByField([]index.FieldDocument{{ID: ^uint32(0), Fields: []index.FieldAnalysis{{Name: "title", Analysis: title}, {Name: "body", Analysis: body}}}})
	if err != nil {
		return err
	}
	if len(got) != 2 {
		return fmt.Errorf("A-SC029-003 merged field identities")
	}
	for i, field := range got {
		words, position, name := uint32(4), uint32(3), "body"
		if i == 1 {
			words, position, name = 1, 0, "title"
		}
		if field.Name != name || len(field.Lengths) != 1 || field.Lengths[0] != (index.FieldLength{ID: ^uint32(0), Words: words}) || len(field.Terms) != 1 {
			return fmt.Errorf("A-SC029-003 field%+v", field)
		}
		occ := field.Terms[0].Occurrences()
		if len(occ) != 1 || occ[0].DocID != ^uint32(0) || occ[0].Position != position {
			return fmt.Errorf("A-SC029-003 local positions%v", occ)
		}
	}
	return nil
}

func (w *plainFieldWorld) invalidFields() error {
	for _, name := range []string{"title", "url", "meta:"} {
		a := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en"}
		out, err := index.PostingsByField([]index.FieldDocument{{ID: 8, Fields: []index.FieldAnalysis{{Name: "title", Analysis: a}, {Name: name, Analysis: a}}}})
		if err == nil || out != nil {
			return fmt.Errorf("A-SC029-004 admitted duplicate/invalid %q", name)
		}
	}
	return nil
}

func initializePlainFieldSteps(ctx *godog.ScenarioContext) {
	w := &plainFieldWorld{}
	ctx.Step(`^independently reviewed plain-text fields with Unicode and HTML-like text$`, w.fixtures)
	ctx.Step(`^I analyse each field separately under the existing language profiles$`, w.analyse)
	ctx.Step(`^each field has the handwritten display text, local positions, spans and terms$`, w.local)
	ctx.Step(`^empty or punctuation-only fields have no terms and malformed UTF-8 has no partial output$`, w.boundaries)
	ctx.Step(`^field postings keep shared keys in separate positions and local length tables$`, w.fieldPostings)
	ctx.Step(`^duplicate or invalid field identities fail without partial postings$`, w.invalidFields)
}
