package index

import (
	"context"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

func TestEffectiveTitleInputs(t *testing.T) {
	for _, override := range []string{"override red", ""} {
		doc := profileFixture(t)[0]
		doc.Title = "supplied blue"
		doc.Extraction.Fields.Meta["title"] = override
		result, err := AnalyseDocument(context.Background(), "en", []string{"genre"}, doc)
		if err != nil {
			t.Fatal(err)
		}
		want := doc.Title
		if override != "" {
			want = override
		}
		raw, err := format.DecodeRecord(result.Fragment.Stored, result.Fragment.Descriptor, format.Context{})
		if err != nil {
			t.Fatal(err)
		}
		if raw.(*format.Fragment).Title != want {
			t.Fatalf("fragment title=%q want=%q", raw.(*format.Fragment).Title, want)
		}
		found := false
		for _, field := range result.Fields {
			if field.Name == "title" {
				found = true
				if field.Analysis.WordCount != 2 || len(field.Analysis.Terms) < 2 || field.Analysis.Terms[0].Surface != strings.Fields(want)[0] {
					t.Fatalf("effective title=%+v", field.Analysis)
				}
				for _, term := range field.Analysis.Terms {
					if term.Weight != 48 {
						t.Fatalf("title weight=%d want48", term.Weight)
					}
				}
			}
		}
		if !found || doc.Title != "supplied blue" || doc.Extraction.Fields.Meta["title"] != override {
			t.Fatal("missing title or mutated input")
		}
	}
	doc := profileFixture(t)[0]
	if _, err := AnalyseDocument(context.Background(), "en", []string{"title"}, doc); err == nil {
		t.Fatal("reserved metadata title accepted")
	}
	doc.Extraction.Fields.Meta["title"] = string([]byte{255})
	if _, err := AnalyseDocument(context.Background(), "en", nil, doc); err == nil {
		t.Fatal("invalid effective title accepted")
	}
}
func TestEffectiveTitleScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "effective-fields", ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a document with supplied and metadata titles$`, func() error { return nil })
		s.Step(`^field analyses and its fragment are derived$`, func() error { return nil })
		s.Step(`^the effective title has weight 48 and overrides the supplied title$`, func() error { TestEffectiveTitleInputs(t); return nil })
		s.Step(`^empty title overrides fall back while reserved metadata selection fails$`, func() error { TestEffectiveTitleInputs(t); return nil })
	}, Options: &godog.Options{Format: "progress", Paths: []string{"specs/field_inputs.feature"}, Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("effective title scenarios failed")
	}
}
