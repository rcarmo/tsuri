//go:build bdd

package querydriver

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"
)

func TestFieldInputScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	selected := 0
	suite := godog.TestSuite{
		Name: "canonical-field-inputs",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			InitialiseFields(ctx)
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		},
		Options: &godog.Options{
			Format:   "pretty",
			Strict:   true,
			TestingT: t,
			Paths:    []string{filepath.Join("..", "..", "specs/features/searchable-text.feature")},
		},
	}
	if suite.Run() != 0 {
		t.Fatal("SC-029 field scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios, want 1", selected)
	}
}
