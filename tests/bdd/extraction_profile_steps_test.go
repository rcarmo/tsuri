//go:build bdd

package bdd

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"github.com/cucumber/godog"
)

// SC-002 uses the existing handwritten extraction vector and independently
// listed body/heading/attribute terms; it does not regenerate expected output.
func initializeExtractionProfileSteps(ctx *godog.ScenarioContext, w *extractionWorld) {
	ctx.Step(`^an HTML fixture with adjacent inline text, entities, image alt text and headings$`, func() error {
		if err := w.readHTML(filepath.Join("testdata", "fixtures", "extraction", "inline-ignore.html")); err != nil {
			return err
		}
		return w.readExpected(filepath.Join("testdata", "fixtures", "extraction", "inline-ignore.expected.json"))
	})
	ctx.Step(`^the fixture contains ignored, script and style subtrees$`, func() error {
		for _, marker := range []string{"data-pagefind-ignore", "<script>", "<style>"} {
			if !strings.Contains(string(w.html), marker) {
				return fmt.Errorf("A-SC002-001 fixture lacks %s", marker)
			}
		}
		return nil
	})
	ctx.Step(`^I analyse it under the pinned extraction profile$`, w.extract)
	ctx.Step(`^the display text, terms, weights and anchors equal the reviewed fixture$`, func() error {
		if !reflect.DeepEqual(w.actual, w.expected) {
			return mismatch("A-SC002-001 extraction", w.expected, w.actual)
		}
		keys := []string{"main", "head", "alpha", "inlin", "text", "tail", "chart", "caption", "heavi", "word"}
		want := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 10, Terms: []analysis.Term{}}
		for i, key := range keys {
			token := w.expected.Tokens[i]
			surface := []string{"main", "heading", "alpha", "inline", "text", "tail", "chart", "caption", "heavy", "word"}[i]
			want.Terms = append(want.Terms, analysis.Term{Key: key, Surface: surface, Position: uint32(i), Weight: token.Weight, Origin: token.Origin, Kind: analysis.KindWord})
		}
		got := analysis.AnalyseDocument(w.actual)
		if !reflect.DeepEqual(got, want) {
			return mismatch("A-SC002-002 terms/weights", want, got)
		}
		return nil
	})
}
