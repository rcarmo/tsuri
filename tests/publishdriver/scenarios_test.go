//go:build bdd

package publishdriver

import (
	"context"
	"github.com/cucumber/godog"
	"path/filepath"
	"testing"
)

func TestIncrementalNoOpScenarios(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{Name: "canonical-publication", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		Initialise(ctx, filepath.Join("..", ".."))
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, Tags: "@SC-007,@SC-008", Paths: []string{filepath.Join("..", "..", "specs/features/tsuri-acceptance.feature")}}}
	if suite.Run() != 0 {
		t.Fatal("incremental/no-op scenarios failed")
	}
	if selected != 2 {
		t.Fatalf("selected %d scenarios, want two", selected)
	}
}
