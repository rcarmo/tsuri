//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFieldMatcherScenario executes the four canonical matcher steps only.
func TestFieldMatcherScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	const path = "../../specs/features/searchable-text.feature"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "    And canonical first-block word-count recording")
	end := strings.Index(text, "    And canonical multi-clause candidate ranking")
	if start < 0 || end <= start {
		t.Fatal("SC029 canonical matcher slice absent")
	}
	lines := strings.Split(strings.TrimSpace(text[start:end]), "\n")
	if len(lines) != 4 {
		t.Fatalf("matcher slice steps%d;want4", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "And "))
	}
	slice := []byte("Feature: SC-029 canonical matcher slice\n  @SC-029 @native @fields\n  Scenario: Canonical matcher bounds\n" + strings.Join(lines, "\n") + "\n")
	selected := 0
	suite := godog.TestSuite{Name: "sc029-matcher-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		InitialiseFieldStorage(ctx)
	}, Options: &godog.Options{Format: "pretty", Output: os.Stdout, Strict: true, FeatureContents: []godog.Feature{{Name: "SC029-matcher-slice.feature", Contents: slice}}, TestingT: t}}
	if code := suite.Run(); code != 0 {
		t.Fatalf("matcher slice status%d", code)
	}
	if selected != 1 {
		t.Fatalf("matcher slice scenarios%d;want1", selected)
	}
}
