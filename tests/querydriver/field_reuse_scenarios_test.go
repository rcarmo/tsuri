//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// This runner executes the direct posting reuse step only, not full SC-029.
func TestFieldReuseScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(raw), "    And canonical field term edits")
	end := strings.Index(string(raw), "    And durable field preparation")
	if start < 0 || end <= start {
		t.Fatal("SC029 posting reuse boundaries missing")
	}
	lines := strings.Split(strings.TrimSpace(string(raw[start:end])), "\n")
	if len(lines) != 1 {
		t.Fatalf("reuse slice has %d lines want1", len(lines))
	}
	step := "    Then " + strings.TrimPrefix(strings.TrimSpace(lines[0]), "And ")
	feature := "Feature: Field posting reuse\n  @SC029-reuse-slice\n  Scenario: SC-029 canonical posting reuse slice\n" + step + "\n"
	selected := 0
	suite := godog.TestSuite{Name: "field-reuse-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFieldReuse(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-reuse-slice.feature", Contents: []byte(feature)}}}}
	if suite.Run() != 0 {
		t.Fatal("SC029 posting reuse slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios want1", selected)
	}
}
