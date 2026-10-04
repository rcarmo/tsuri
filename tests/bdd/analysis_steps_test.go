//go:build bdd

package bdd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"gitea.local/rcarmo/tsuri/analysis"
	"github.com/cucumber/godog"
)

type reviewedSpan struct {
	Text  string `json:"text"`
	Start uint32 `json:"start"`
	End   uint32 `json:"end"`
}

type reviewedQuery struct {
	Query    string               `json:"query"`
	Expected []analysis.QueryWord `json:"expected"`
	Matches  [][]uint32           `json:"matches"`
}

type analysisVector struct {
	Language    string            `json:"language"`
	DisplayText string            `json:"display_text"`
	Tokens      []reviewedSpan    `json:"tokens"`
	Analysis    analysis.Analysis `json:"analysis"`
	Queries     []reviewedQuery   `json:"queries"`
}

type analysisWorld struct {
	source     *extractionWorld
	expected   analysisVector
	extraction analysis.Extraction
	actual     analysis.Analysis
}

func (w *analysisWorld) readExpected(path string) error {
	b, err := os.ReadFile(filepath.Join(w.source.root, path))
	if err != nil {
		return err
	}
	return decodeStrict(b, &w.expected)
}

func (w *analysisWorld) analyse() error {
	var err error
	w.extraction, err = analysis.ExtractHTML("fixture", w.source.html)
	if err != nil {
		return err
	}
	if w.extraction.Language != w.expected.Language {
		return fmt.Errorf("A-SC024-001 language = %q, want %q", w.extraction.Language, w.expected.Language)
	}
	w.actual = analysis.AnalyseDocument(w.extraction)
	return nil
}

func (w *analysisWorld) spansEqual() error {
	got := make([]reviewedSpan, len(w.extraction.Tokens))
	for i, tok := range w.extraction.Tokens {
		got[i] = reviewedSpan{Text: tok.Text, Start: tok.Start, End: tok.End}
	}
	if w.extraction.DisplayText != w.expected.DisplayText || !reflect.DeepEqual(got, w.expected.Tokens) {
		return mismatch("A-SC024-001 display text or token spans", struct {
			DisplayText string         `json:"display_text"`
			Tokens      []reviewedSpan `json:"tokens"`
		}{w.expected.DisplayText, w.expected.Tokens}, struct {
			DisplayText string         `json:"display_text"`
			Tokens      []reviewedSpan `json:"tokens"`
		}{w.extraction.DisplayText, got})
	}
	return nil
}

func (w *analysisWorld) analysisEqual() error {
	if !reflect.DeepEqual(w.actual, w.expected.Analysis) {
		return mismatch("A-SC024-002 analysis record", w.expected.Analysis, w.actual)
	}
	return nil
}

func (w *analysisWorld) queriesEqual() error {
	if len(w.expected.Queries) == 0 {
		return fmt.Errorf("A-SC024-003 vector has no reviewed queries")
	}
	for _, q := range w.expected.Queries {
		got := analysis.AnalyseQuery(q.Query, w.expected.Language)
		if !reflect.DeepEqual(got, q.Expected) {
			return mismatch(fmt.Sprintf("A-SC024-003 query %q", q.Query), q.Expected, got)
		}
	}
	return nil
}

// matchesEqual applies the TSURI-003.10 match rule: a query word matches a
// position when one of its word or emoji keys equals the key of any
// document term at that position.
func (w *analysisWorld) matchesEqual() error {
	for _, q := range w.expected.Queries {
		got := [][]uint32{}
		for _, word := range analysis.AnalyseQuery(q.Query, w.expected.Language) {
			keys := map[string]bool{}
			for _, t := range word.Terms {
				if t.Kind != analysis.KindCompound {
					keys[t.Key] = true
				}
			}
			positions := []uint32{}
			for _, t := range w.actual.Terms {
				if keys[t.Key] && (len(positions) == 0 || positions[len(positions)-1] != t.Position) {
					positions = append(positions, t.Position)
				}
			}
			got = append(got, positions)
		}
		if !reflect.DeepEqual(got, q.Matches) {
			return mismatch(fmt.Sprintf("A-SC024-004 query %q matches", q.Query), q.Matches, got)
		}
	}
	return nil
}

func mismatch(what string, want, got any) error {
	w, _ := json.MarshalIndent(want, "", "  ")
	g, _ := json.MarshalIndent(got, "", "  ")
	return fmt.Errorf("%s mismatch\nwant:\n%s\ngot:\n%s", what, w, g)
}

func initializeAnalysisSteps(ctx *godog.ScenarioContext, source *extractionWorld) {
	w := &analysisWorld{source: source}
	ctx.Step(`^the reviewed analysis vector "([^"]+)"$`, w.readExpected)
	ctx.Step(`^I extract and analyse it with the Tsuri analyser$`, w.analyse)
	ctx.Step(`^the display text and token spans equal the reviewed vector$`, w.spansEqual)
	ctx.Step(`^the analysis record equals the reviewed vector$`, w.analysisEqual)
	ctx.Step(`^each reviewed query analyses to its reviewed terms$`, w.queriesEqual)
	ctx.Step(`^each reviewed query word matches its reviewed document positions$`, w.matchesEqual)
}
