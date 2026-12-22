//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFieldGatesScenario executes only the two actual Make gate predicates.
func TestFieldGatesScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	const path = "../../specs/features/searchable-text.feature"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "    And the active fuzz gate observes")
	end := strings.Index(text, "    And canonical two-field single-clause ranking")
	if start < 0 || end <= start {
		t.Fatal("SC029 gate slice absent")
	}
	lines := strings.Split(strings.TrimSpace(text[start:end]), "\n")
	if len(lines) != 2 {
		t.Fatalf("gate slice steps%d;want2", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "And "))
	}
	slice := []byte("Feature: SC-029 execution gates\n  @SC-029 @native @fields\n  Scenario: Declared execution gates\n" + strings.Join(lines, "\n") + "\n")
	selected := 0
	suite := godog.TestSuite{Name: "sc029-gates-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		InitialiseFieldGates(ctx)
	}, Options: &godog.Options{Format: "pretty", Output: os.Stdout, Strict: true, FeatureContents: []godog.Feature{{Name: "SC029-gates-slice.feature", Contents: slice}}, TestingT: t}}
	if code := suite.Run(); code != 0 {
		t.Fatalf("gate slice status%d", code)
	}
	if selected != 1 {
		t.Fatalf("gate slice scenarios%d;want1", selected)
	}
}
