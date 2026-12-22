//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFieldRankScenario executes the three canonical ranking steps only.
func TestFieldRankScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	const path = "../../specs/features/searchable-text.feature"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "    And canonical two-field single-clause ranking")
	end := strings.Index(text, "    And lazy title display extraction")
	if start < 0 || end <= start {
		t.Fatal("SC029 canonical ranking slice absent")
	}
	lines := strings.Split(strings.TrimSpace(text[start:end]), "\n")
	if len(lines) != 3 {
		t.Fatalf("ranking slice steps%d;want3", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "And "))
	}
	slice := []byte("Feature: SC-029 canonical ranking slice\n  @SC-029 @native @fields\n  Scenario: Canonical ranking bounds\n" + strings.Join(lines, "\n") + "\n")
	selected := 0
	suite := godog.TestSuite{Name: "sc029-rank-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		InitialiseFieldStorage(ctx)
	}, Options: &godog.Options{Format: "pretty", Output: os.Stdout, Strict: true, FeatureContents: []godog.Feature{{Name: "SC029-rank-slice.feature", Contents: slice}}, TestingT: t}}
	if code := suite.Run(); code != 0 {
		t.Fatalf("ranking slice status%d", code)
	}
	if selected != 1 {
		t.Fatalf("ranking slice scenarios%d;want1", selected)
	}
}
