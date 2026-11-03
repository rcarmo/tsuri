//go:build bdd

package querydriver

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"
)

func TestCompactQueryScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{
		Name: "compact-query",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			Initialise(ctx)
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "query.feature")},
			Tags: "@SC-030", Strict: true, TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("compact-query scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d compact-query scenarios, want one", selected)
	}
}
