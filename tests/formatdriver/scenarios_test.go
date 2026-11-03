//go:build bdd

package formatdriver

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"
)

func TestCodecScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{Name: "codec", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		Initialise(ctx, filepath.Join("..", ".."))
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "format.feature")}, Tags: "@SC-025", Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("codec scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d codec scenarios, want one", selected)
	}
}
