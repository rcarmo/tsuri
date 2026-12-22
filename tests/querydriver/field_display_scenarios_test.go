//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFieldDisplayScenario executes the two lazy-display/dependency steps only.
func TestFieldDisplayScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	const path = "../../specs/features/searchable-text.feature"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "    And lazy title display extraction")
	end := strings.Index(text, "    And canonical two-field candidate ranking")
	if start < 0 || end <= start {
		t.Fatal("SC029 canonical storage slice absent")
	}
	lines := strings.Split(strings.TrimSpace(text[start:end]), "\n")
	if len(lines) != 2 {
		t.Fatalf("storage slice steps%d;want2", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "And "))
	}
	slice := []byte("Feature: SC-029 canonical posting storage slice\n  @SC-029 @native @fields\n  Scenario: Canonical storage bounds\n" + strings.Join(lines, "\n") + "\n")
	selected := 0
	suite := godog.TestSuite{Name: "sc029-display-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		InitialiseFieldStorage(ctx)
	}, Options: &godog.Options{Format: "pretty", Output: os.Stdout, Strict: true, FeatureContents: []godog.Feature{{Name: "SC029-display-slice.feature", Contents: slice}}, TestingT: t}}
	if code := suite.Run(); code != 0 {
		t.Fatalf("storage slice status%d", code)
	}
	if selected != 1 {
		t.Fatalf("storage slice scenarios%d;want1", selected)
	}
}
