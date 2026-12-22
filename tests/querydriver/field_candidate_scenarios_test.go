//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFieldCandidateScenario executes the five private candidate steps only.
func TestFieldCandidateScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	const path = "../../specs/features/searchable-text.feature"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	var lines []string
	for _, prefix := range []string{"canonical two-field candidate ranking", "canonical single-field candidate ranking", "canonical multi-clause candidate ranking", "canonical multi-clause single-field candidate ranking", "canonical candidate handoff and selection"} {
		var matched []string
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "    And "+prefix) {
				matched = append(matched, line)
			}
		}
		if len(matched) != 1 {
			t.Fatalf("candidate step %q matches%d;want1", prefix, len(matched))
		}
		lines = append(lines, matched[0])
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "And "))
	}
	slice := []byte("Feature: SC-029 canonical candidate slice\n  @SC-029 @native @fields\n  Scenario: Canonical candidate bounds\n" + strings.Join(lines, "\n") + "\n")
	selected := 0
	suite := godog.TestSuite{Name: "sc029-candidate-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		InitialiseFieldStorage(ctx)
	}, Options: &godog.Options{Format: "pretty", Output: os.Stdout, Strict: true, FeatureContents: []godog.Feature{{Name: "SC029-candidate-slice.feature", Contents: slice}}, TestingT: t}}
	if code := suite.Run(); code != 0 {
		t.Fatalf("candidate slice status%d", code)
	}
	if selected != 1 {
		t.Fatalf("candidate slice scenarios%d;want1", selected)
	}
}
