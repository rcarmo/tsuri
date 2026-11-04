//go:build bdd

package bdd

import (
	"gitea.local/rcarmo/tsuri/tests/clidriver"
	"gitea.local/rcarmo/tsuri/tests/formatdriver"
	"gitea.local/rcarmo/tsuri/tests/layoutdriver"
	"gitea.local/rcarmo/tsuri/tests/publishdriver"
	"gitea.local/rcarmo/tsuri/tests/querydriver"
	"gitea.local/rcarmo/tsuri/tests/releasedriver"
	"gitea.local/rcarmo/tsuri/tests/retentiondriver"
	"github.com/cucumber/godog"
	"os"
	"path/filepath"
	"testing"
)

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
	formatdriver.Initialise(ctx, w.root)
	layoutdriver.Initialise(ctx, w.root)
	querydriver.InitialiseDefects(ctx, w.root)
	querydriver.InitialiseIndex(ctx, w.root)
	publishdriver.InitialiseProtocol(ctx, w.root)
	publishdriver.Initialise(ctx, w.root)
	querydriver.InitialiseSurface(ctx, w.root)
	querydriver.InitialiseFilters(ctx, w.root)
	querydriver.Initialise(ctx)
	querydriver.InitialiseDeletion(ctx, w.root)
	querydriver.InitialiseDifferential(ctx, w.root)
	querydriver.InitialiseRetention(ctx, w.root)
	retentiondriver.Initialise(ctx)
	clidriver.Initialise(ctx, w.root)
	initializeBrowserSteps(ctx, w.root)
	initializeHotBrowserSteps(ctx)
	querydriver.InitialiseFields(ctx)
	querydriver.InitialiseFieldCheckpoint(ctx)
	querydriver.InitialiseFieldDelivery(ctx)
	querydriver.InitialiseFieldUpdate(ctx)
	querydriver.InitialiseFieldReuse(ctx)
	querydriver.InitialiseFieldPrepareReuse(ctx)
	querydriver.InitialiseFieldSnapshot(ctx)
	querydriver.InitialiseFieldStorage(ctx)
	querydriver.InitialiseFieldGates(ctx)
	initializeStandaloneSteps(ctx, w.root)
	initializeBenchSteps(ctx, w.root)
	releasedriver.Initialise(ctx)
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
