//go:build bdd

package bdd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"github.com/cucumber/godog"
)

type extractionWorld struct {
	root     string
	html     []byte
	expected analysis.Extraction
	actual   analysis.Extraction
}

func (w *extractionWorld) readHTML(path string) error {
	b, err := os.ReadFile(filepath.Join(w.root, path))
	w.html = b
	return err
}

func (w *extractionWorld) readExpected(path string) error {
	b, err := os.ReadFile(filepath.Join(w.root, path))
	if err != nil {
		return err
	}
	return decodeStrict(b, &w.expected)
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (w *extractionWorld) extract() error {
	var err error
	w.actual, err = analysis.ExtractHTML(w.expected.SourceKey, w.html)
	return err
}

func (w *extractionWorld) equalsExpected() error {
	if !reflect.DeepEqual(w.actual, w.expected) {
		got, _ := json.MarshalIndent(w.actual, "", "  ")
		want, _ := json.MarshalIndent(w.expected, "", "  ")
		return fmt.Errorf("A-SC023-001 extraction mismatch\nwant:\n%s\ngot:\n%s", want, got)
	}
	return nil
}

func (w *extractionWorld) excludesHiddenText() error {
	for _, banned := range []string{"script", "secret", "hidden", "ignored", "local", "color", "red", "window", "title", "menu", "link", "diagram", "label"} {
		if strings.Contains(strings.ToLower(w.actual.DisplayText), banned) {
			return fmt.Errorf("A-SC023-002 display text contains excluded text %q", banned)
		}
		for _, token := range w.actual.Tokens {
			if strings.Contains(strings.ToLower(token.Text), banned) {
				return fmt.Errorf("A-SC023-002 token contains excluded text %q", banned)
			}
		}
	}
	return nil
}

// selected counts scenarios the runner initialises; a run that selects
// none fails.
var selected int

func initializeScenario(ctx *godog.ScenarioContext) {
	selected++
	w := &extractionWorld{root: filepath.Join("..", "..")}
	ctx.Step(`^the HTML fixture "([^"]+)"$`, w.readHTML)
	ctx.Step(`^the reviewed extraction vector "([^"]+)"$`, w.readExpected)
	ctx.Step(`^I extract it with the Tsuri HTML extractor$`, w.extract)
	ctx.Step(`^the extraction record equals the reviewed vector$`, w.equalsExpected)
	ctx.Step(`^ignored, script and style text contributes no searchable occurrence$`, w.excludesHiddenText)
	initializeExtractionProfileSteps(ctx, w)
	initializeAnalysisSteps(ctx, w)
	initializeFormatSteps(ctx, w.root)
	initializeSearchSteps(ctx, w.root)
	initializePublishSteps(ctx, w.root)
	initializeQuerySteps(ctx, w.root)
	initializeFilterSteps(ctx, w.root)
	initializeCompactSteps(ctx)
	initializeDeletionSteps(ctx, w.root)
	initializeCLISteps(ctx, w.root)
	initializeBrowserSteps(ctx, w.root)
	initializeHotBrowserSteps(ctx)
	initializePlainFieldSteps(ctx)
	initializeDocumentFieldSteps(ctx)
	initializePrivateRecordSteps(ctx)
	initializeStandaloneSteps(ctx, w.root)
	initializeBenchSteps(ctx, w.root)
	initializeReleaseSteps(ctx)
}

func TestFeatures(t *testing.T) {
	tags := os.Getenv("TSURI_BDD_TAGS")
	if tags == "" {
		tags = "~@consumer-external"
	}
	suite := godog.TestSuite{
		Name:                "tsuri",
		ScenarioInitializer: initializeScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{filepath.Join("..", "..", "specs", "features")},
			Tags:     tags,
			Strict:   true,
			TestingT: t,
		},
	}
	defer stopBrowser()
	if suite.Run() != 0 {
		t.Fatal("BDD scenarios failed")
	}
	if selected == 0 {
		t.Fatalf("tags %q select no scenario", tags)
	}
}
