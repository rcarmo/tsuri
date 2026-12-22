//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// This runner executes the two delivery steps only, not full SC-029.
func TestFieldDeliveryScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(raw), "    And candidate field pages")
	end := strings.Index(string(raw), "    And an English edit")
	if start < 0 || end <= start {
		t.Fatal("SC029 delivery boundaries missing")
	}
	lines := strings.Split(strings.TrimSpace(string(raw[start:end])), "\n")
	if len(lines) != 2 {
		t.Fatalf("delivery slice has %d lines want2", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimPrefix(strings.TrimSpace(lines[i]), "And ")
	}
	feature := "Feature: Field delivery\n  @SC029-delivery-slice\n  Scenario: SC-029 field paging and publication slice\n" + strings.Join(lines, "\n") + "\n"
	selected := 0
	suite := godog.TestSuite{Name: "field-delivery-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFieldDelivery(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-delivery-slice.feature", Contents: []byte(feature)}}}}
	if suite.Run() != 0 {
		t.Fatal("SC029 delivery slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios want1", selected)
	}
}
