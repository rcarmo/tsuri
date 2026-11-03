//go:build bdd

package clidriver

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"
)

func TestCLIScenarios(t *testing.T) {
	root := filepath.Join("..", "..")
	selected := 0
	suite := godog.TestSuite{
		Name: "cli",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			Initialise(ctx, root)
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
				selected++
				return c, nil
			})
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{filepath.Join(root, "specs", "features", "tsuri-acceptance.feature")},
			Tags:     "@SC-014,@SC-019,@SC-020",
			Strict:   true,
			TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("CLI acceptance scenarios failed")
	}
	if selected != 3 {
		t.Fatalf("selected %d CLI scenarios, want 3", selected)
	}
}
