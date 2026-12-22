//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// This runner executes the two durable reuse steps, not full SC-029.
func TestFieldPrepareReuseScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(raw), "    And durable field preparation")
	end := strings.Index(string(raw), "    And independently read private snapshots")
	if start < 0 || end <= start {
		t.Fatal("SC029 durable reuse boundaries missing")
	}
	lines := strings.Split(strings.TrimSpace(string(raw[start:end])), "\n")
	if len(lines) != 2 {
		t.Fatalf("durable reuse slice has %d lines want2", len(lines))
	}
	lines[0] = "    Then " + strings.TrimPrefix(strings.TrimSpace(lines[0]), "And ")
	feature := "Feature: Durable field reuse\n  @SC029-prepare-reuse-slice\n  Scenario: SC-029 durable posting and lexical reuse slice\n" + strings.Join(lines, "\n") + "\n"
	selected := 0
	suite := godog.TestSuite{Name: "field-prepare-reuse-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFieldPrepareReuse(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-prepare-reuse-slice.feature", Contents: []byte(feature)}}}}
	if suite.Run() != 0 {
		t.Fatal("SC029 durable reuse slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios want1", selected)
	}
}
