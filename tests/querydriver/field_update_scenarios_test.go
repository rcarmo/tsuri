//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// This runner executes four incremental field steps only, not full SC-029.
func TestFieldUpdateScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(raw), "    And an English edit")
	end := strings.Index(string(raw), "    And canonical field term edits")
	if start < 0 || end <= start {
		t.Fatal("SC029 update boundaries missing")
	}
	lines := strings.Split(strings.TrimSpace(string(raw[start:end])), "\n")
	if len(lines) != 4 {
		t.Fatalf("update slice has %d lines want4", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimPrefix(strings.TrimSpace(lines[i]), "And ")
	}
	feature := "Feature: Field updates\n  @SC029-update-slice\n  Scenario: SC-029 durable field update locality slice\n" + strings.Join(lines, "\n") + "\n"
	selected := 0
	suite := godog.TestSuite{Name: "field-update-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFieldUpdate(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-update-slice.feature", Contents: []byte(feature)}}}}
	if suite.Run() != 0 {
		t.Fatal("SC029 update slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios want1", selected)
	}
}
