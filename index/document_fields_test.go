package index

import (
	"encoding/json"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestDocumentFieldDerivation(t *testing.T) {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body><p>heron marsh</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	e.Fields = &analysis.Fields{Meta: map[string]string{"title": "Metadata heron", "description": "heron <tag>", "secret": "hidden"}}
	doc := Document{ID: 8, Title: "Consumer gull", Extraction: e}
	before, _ := json.Marshal(doc)
	got, err := AnalyseDocumentFields(doc, []string{"description", "absent"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 8 || len(got.Fields) != 3 {
		t.Fatalf("A-SC029-005 fields: %+v", got)
	}
	names := []string{"body", "meta:description", "title"}
	words := []uint32{2, 2, 2}
	heronPositions := []uint32{0, 0, 1}
	weights := []uint8{24, 24, 48}
	for i, f := range got.Fields {
		if f.Name != names[i] || f.Analysis.WordCount != words[i] || f.Analysis.Profile != "en" {
			t.Fatalf("A-SC029-005 field: %+v", f)
		}
		found := false
		for _, term := range f.Analysis.Terms {
			if term.Surface == "heron" {
				found = true
				if term.Position != heronPositions[i] || term.Weight != weights[i] {
					t.Fatalf("A-SC029-005 term: %+v", term)
				}
			}
		}
		if !found {
			t.Fatalf("A-SC029-005 missing heron: %+v", f)
		}
	}
	if term := got.Fields[1].Analysis.Terms[1]; term.Surface != "tag" {
		t.Fatalf("literal markup: %+v", term)
	}
	after, _ := json.Marshal(doc)
	if string(after) != string(before) {
		t.Fatal("mutated document")
	}
	got.Fields[0].Analysis.Terms[0].Surface = "changed"
	again, err := AnalyseDocumentFields(doc, []string{"absent", "description"})
	if err != nil || again.Fields[0].Analysis.Terms[0].Surface != "heron" {
		t.Fatalf("ownership: %+v %v", again, err)
	}
	doc.Extraction.Fields.Meta["title"] = ""
	fallback, err := AnalyseDocumentFields(doc, nil)
	if err != nil || len(fallback.Fields) != 2 || fallback.Fields[1].Analysis.Terms[0].Surface != "consumer" {
		t.Fatalf("title fallback: %+v %v", fallback, err)
	}
	doc.Title = ""
	empty, err := AnalyseDocumentFields(doc, nil)
	if err != nil || empty.Fields[1].Analysis.WordCount != 0 {
		t.Fatalf("empty title: %+v %v", empty, err)
	}
}

func TestDocumentFieldDerivationInvalid(t *testing.T) {
	for _, mode := range []string{"empty", "duplicate", "reserved", "nul", "utf8-name", "utf8-value", "utf8-title"} {
		t.Run(mode, func(t *testing.T) {
			e, _ := analysis.ExtractHTML("a", []byte(`<html lang="pt"><body>garça</body></html>`))
			e.Fields = &analysis.Fields{Meta: map[string]string{"description": "valid"}}
			doc := Document{ID: ^uint32(0), Title: "Valid", Extraction: e}
			selected := []string{"description"}
			switch mode {
			case "empty":
				selected = []string{""}
			case "duplicate":
				selected = []string{"description", "description"}
			case "reserved":
				selected = []string{"title"}
			case "nul":
				selected = []string{"bad\x00name"}
			case "utf8-name":
				selected = []string{string([]byte{255})}
			case "utf8-value":
				e.Fields.Meta["description"] = string([]byte{255})
			case "utf8-title":
				doc.Title = string([]byte{255})
			}
			got, err := AnalyseDocumentFields(doc, selected)
			if err == nil || !reflect.DeepEqual(got, FieldDocument{}) {
				t.Fatalf("A-SC029-006 partial/accepted fields: %+v %v", got, err)
			}
		})
	}
}
